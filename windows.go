//go:build windows

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	serviceName = "LegacySkinProxy"
	displayName = "Legacy Minecraft Skin Proxy"
	description = "Serves skins and capes to Minecraft 1.7.5 and older (skins.minecraft.net, and optionally s3.amazonaws.com, -> 127.0.0.1)."
	hostsMarker = "# legacy-skin-proxy"
)

var (
	installDir = filepath.Join(os.Getenv("ProgramFiles"), "LegacySkinProxy")
	installExe = filepath.Join(installDir, "legacy-skin-proxy.exe")
	dataDir    = filepath.Join(os.Getenv("ProgramData"), "LegacySkinProxy")
	hostsPath  = filepath.Join(os.Getenv("SystemRoot"), `System32\drivers\etc\hosts`)
)

func hostsLineFor(host string) string { return "127.0.0.1 " + host + " " + hostsMarker }

// platformMain runs the service when Windows starts us as one.
func platformMain() bool {
	windows.SetConsoleOutputCP(65001)
	isSvc, err := svc.IsWindowsService()
	if err != nil || !isSvc {
		return false
	}
	os.MkdirAll(dataDir, 0o755)
	logPath := filepath.Join(dataDir, "proxy.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > 1<<20 {
		os.Rename(logPath, logPath+".old")
	}
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		log.SetOutput(f)
	}
	if err := svc.Run(serviceName, service{}); err != nil {
		log.Printf("service failed: %v", err)
	}
	return true
}

type service struct{}

func (service) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	// The HTTPS passthrough is needed exactly when our hosts line sends
	// s3.amazonaws.com here; without it, HTTPS to S3 would fail on this PC.
	tlsAddr := ""
	if ourHosts()[s3Host] {
		tlsAddr = tlsListenAddr
	}
	stop := make(chan struct{})
	errc := make(chan error, 1)
	go func() {
		// Retry for a while in case something holds the port during boot.
		var err error
		for i := 0; i < 30; i++ {
			if err = serve(listenAddr, tlsAddr, stop); err == nil {
				break
			}
			select {
			case <-stop:
				errc <- nil
				return
			case <-time.After(2 * time.Second):
			}
		}
		errc <- err
	}()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				close(stop)
				return false, 0
			}
		case err := <-errc:
			log.Printf("server stopped: %v", err)
			return true, 1
		}
	}
}

func platformCommand(cmd string, args []string) bool {
	pause := slices.Contains(args, "--pause")
	s3 := slices.Contains(args, "--s3")
	defer func() {
		if pause {
			fmt.Print("\nPress Enter to close...")
			bufio.NewReader(os.Stdin).ReadString('\n')
		}
	}()
	switch cmd {
	case "install":
		params := "install"
		if s3 {
			params += " --s3"
		}
		return elevated(params) && install(s3)
	case "uninstall":
		return elevated(cmd) && uninstall()
	default:
		printStatus()
		return true
	}
}

// elevated reports whether we run as admin. If not, it starts an elevated
// copy of this program with params and returns false.
func elevated(params string) bool {
	if windows.GetCurrentProcessToken().IsElevated() {
		return true
	}
	fmt.Println("Administrator rights are needed, asking Windows...")
	if err := relaunchElevated(params + " --pause"); err != nil {
		fmt.Println("  [X] Could not get administrator rights:", err)
		fmt.Println("      Right-click the exe and choose Run as administrator.")
	} else {
		fmt.Println("  A new window opened, continue there.")
	}
	return false
}

// relaunchElevated starts this program again with administrator rights.
func relaunchElevated(params string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, _ := syscall.UTF16PtrFromString("runas")
	file, _ := syscall.UTF16PtrFromString(exe)
	p, _ := syscall.UTF16PtrFromString(params)
	return windows.ShellExecute(0, verb, file, p, nil, windows.SW_SHOWNORMAL)
}

// install sets everything up. With s3 it also covers Beta to 1.2.5 by sending
// s3.amazonaws.com here; without it, an earlier s3 entry is removed.
func install(s3 bool) bool {
	fmt.Println("Installing legacy-skin-proxy", version)
	hosts := []string{skinHost}
	if s3 {
		hosts = append(hosts, s3Host)
		fmt.Println("  Covering Beta to 1.7.5 (" + s3Host + " included)")
	} else {
		fmt.Println("  Covering 1.3 to 1.7.5")
	}

	m, err := mgr.Connect()
	if err != nil {
		fmt.Println("  [X] Cannot open the service manager:", err)
		return false
	}
	defer m.Disconnect()

	// Stop an older copy first, so its exe can be replaced and the ports are free.
	if s, err := m.OpenService(serviceName); err == nil {
		stopService(s)
		s.Close()
	}

	if err := portFree(listenAddr); err != nil {
		fmt.Println("  [X] Port 80 on 127.0.0.1 is used by another program:", err)
		fmt.Println("      Close that program (IIS, XAMPP, Skype...) and try again.")
		return false
	}
	if s3 {
		if err := portFree(tlsListenAddr); err != nil {
			fmt.Println("  [X] Port 443 on 127.0.0.1 is used by another program:", err)
			fmt.Println("      Close that program, or install without 1.2.5-and-older support.")
			return false
		}
	}

	if err := copySelf(); err != nil {
		fmt.Println("  [X] Cannot copy the program to", installDir+":", err)
		return false
	}
	fmt.Println("  [OK] Program copied to", installExe)

	if err := setHostsEntries(hosts); err != nil {
		fmt.Println("  [X] Cannot edit the hosts file:", err)
		fmt.Println("      Your antivirus may block it. Allow it, or add these lines by hand:")
		for _, h := range hosts {
			fmt.Println("      " + hostsLineFor(h))
		}
		return false
	}
	for _, h := range hosts {
		fmt.Println("  [OK] hosts:", hostsLineFor(h))
	}
	exec.Command("ipconfig", "/flushdns").Run()

	s, err := m.OpenService(serviceName)
	if err == nil {
		cfg, _ := s.Config()
		cfg.BinaryPathName = `"` + installExe + `"`
		cfg.StartType = mgr.StartAutomatic
		cfg.DisplayName, cfg.Description = displayName, description
		err = s.UpdateConfig(cfg)
	} else {
		s, err = m.CreateService(serviceName, installExe, mgr.Config{
			DisplayName: displayName,
			Description: description,
			StartType:   mgr.StartAutomatic,
		})
	}
	if err != nil {
		fmt.Println("  [X] Cannot create the service:", err)
		return false
	}
	defer s.Close()
	s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
	}, 24*60*60)
	if err := s.Start(); err != nil {
		fmt.Println("  [X] The service does not start:", err)
		return false
	}
	fmt.Println("  [OK] Service", serviceName, "started, it starts with Windows from now on")

	time.Sleep(time.Second)
	fmt.Println("\nTest:")
	runTest("Notch")
	fmt.Println("\nDone. Restart Minecraft if it is open.")
	return true
}

func uninstall() bool {
	fmt.Println("Removing legacy-skin-proxy")
	ok := true

	if m, err := mgr.Connect(); err == nil {
		if s, err := m.OpenService(serviceName); err == nil {
			stopService(s)
			if err := s.Delete(); err != nil {
				fmt.Println("  [X] Cannot delete the service:", err)
				ok = false
			} else {
				fmt.Println("  [OK] Service removed")
			}
			s.Close()
		} else {
			fmt.Println("  [OK] Service was not installed")
		}
		m.Disconnect()
	}

	if removed, err := removeHostsEntries(); err != nil {
		fmt.Println("  [X] Cannot edit the hosts file:", err)
		ok = false
	} else if removed {
		fmt.Println("  [OK] hosts entries removed")
		exec.Command("ipconfig", "/flushdns").Run()
	}

	os.RemoveAll(dataDir)
	self, _ := os.Executable()
	if strings.EqualFold(filepath.Dir(self), installDir) {
		// We cannot delete the exe we are running from; let cmd do it after we exit.
		c := exec.Command("cmd", "/c", "ping -n 3 127.0.0.1 >nul & rmdir /s /q \""+installDir+"\"")
		c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		c.Start()
	} else if err := os.RemoveAll(installDir); err != nil {
		fmt.Println("  [X] Cannot delete", installDir+":", err)
		ok = false
	}
	if ok {
		fmt.Println("  [OK] Files removed\n\nDone.")
	}
	return ok
}

func stopService(s *mgr.Service) {
	st, err := s.Query()
	if err != nil || st.State == svc.Stopped {
		return
	}
	s.Control(svc.Stop)
	for i := 0; i < 50; i++ {
		if st, err := s.Query(); err != nil || st.State == svc.Stopped {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func portFree(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return ln.Close()
}

func copySelf() error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if strings.EqualFold(self, installExe) {
		return nil
	}
	if err := os.MkdirAll(installDir, 0o755); err != nil {
		return err
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := installExe + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, installExe)
}

// hostsLines returns the hosts file split into lines and the line ending it uses.
func hostsLines() ([]string, string, error) {
	b, err := os.ReadFile(hostsPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	text := string(b)
	nl := "\r\n"
	if !strings.Contains(text, "\r\n") && strings.Contains(text, "\n") {
		nl = "\n"
	}
	text = strings.TrimRight(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if text == "" {
		return nil, nl, nil
	}
	return strings.Split(text, "\n"), nl, nil
}

func writeHosts(lines []string, nl string) error {
	os.Chmod(hostsPath, 0o666) // clear read-only, some tools set it
	return os.WriteFile(hostsPath, []byte(strings.Join(lines, nl)+nl), 0o644)
}

// mappedHost returns which of hosts a hosts-file line maps, or "".
func mappedHost(line string, hosts []string) string {
	if i := strings.Index(line, "#"); i >= 0 {
		line = line[:i]
	}
	f := strings.Fields(line)
	for _, name := range f[min(1, len(f)):] {
		for _, h := range hosts {
			if strings.EqualFold(name, h) {
				return h
			}
		}
	}
	return ""
}

// ourHosts returns the hosts that our own hosts lines send to this PC.
func ourHosts() map[string]bool {
	got := map[string]bool{}
	lines, _, _ := hostsLines()
	for _, l := range lines {
		if strings.Contains(l, hostsMarker) {
			if h := mappedHost(l, []string{skinHost, s3Host}); h != "" {
				got[h] = true
			}
		}
	}
	return got
}

// setHostsEntries makes our lines in the hosts file exactly one per host.
func setHostsEntries(hosts []string) error {
	lines, nl, err := hostsLines()
	if err != nil {
		return err
	}
	var kept []string
	for _, l := range lines {
		if strings.Contains(l, hostsMarker) {
			continue // ours, rewritten below
		}
		if h := mappedHost(l, hosts); h != "" {
			return fmt.Errorf("the hosts file already maps %s: %q", h, l)
		}
		kept = append(kept, l)
	}
	for _, h := range hosts {
		kept = append(kept, hostsLineFor(h))
	}
	return writeHosts(kept, nl)
}

func removeHostsEntries() (bool, error) {
	lines, nl, err := hostsLines()
	if err != nil {
		return false, err
	}
	var kept []string
	for _, l := range lines {
		if !strings.Contains(l, hostsMarker) {
			kept = append(kept, l)
		}
	}
	if len(kept) == len(lines) {
		return false, nil
	}
	return true, writeHosts(kept, nl)
}

func printStatus() {
	fmt.Println("legacy-skin-proxy", version)
	fmt.Println("  Service:    ", serviceState())

	ours := ourHosts()
	hosts := "missing"
	switch {
	case ours[skinHost] && ours[s3Host]:
		hosts = "OK, Beta to 1.7.5"
	case ours[skinHost]:
		hosts = "OK, 1.3 to 1.7.5"
	}
	if lines, _, err := hostsLines(); err == nil {
		for _, l := range lines {
			if !strings.Contains(l, hostsMarker) && mappedHost(l, []string{skinHost}) != "" {
				hosts = "another program maps " + skinHost + ": " + l
			}
		}
	}
	fmt.Println("  hosts entry:", hosts)
}

// serviceState asks for the service state with read-only rights, so it also
// works without administrator rights (mgr.Connect asks for full access).
func serviceState() string {
	scm, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return "unknown: " + err.Error()
	}
	defer windows.CloseServiceHandle(scm)
	name, _ := syscall.UTF16PtrFromString(serviceName)
	s, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_STATUS)
	if err != nil {
		return "not installed"
	}
	defer windows.CloseServiceHandle(s)
	var st windows.SERVICE_STATUS
	if err := windows.QueryServiceStatus(s, &st); err != nil {
		return "unknown: " + err.Error()
	}
	switch st.CurrentState {
	case windows.SERVICE_RUNNING:
		return "running"
	case windows.SERVICE_STOPPED:
		return "installed but stopped"
	default:
		return "starting or stopping"
	}
}

func menu() {
	// Double-clicked without admin rights: reopen the menu as admin right away,
	// so there is only one window and Install/Uninstall work in it.
	if !windows.GetCurrentProcessToken().IsElevated() {
		if err := relaunchElevated("menu"); err == nil {
			return
		}
		fmt.Println("No administrator rights, so only Test works here.")
		fmt.Println("To install, right-click the exe and choose Run as administrator.")
	}
	in := bufio.NewReader(os.Stdin)
	for {
		fmt.Println()
		printStatus()
		fmt.Print(`
  1) Install for 1.3 to 1.7.5
  2) Install for Beta to 1.7.5 (also routes s3.amazonaws.com through this PC)
  3) Uninstall
  4) Test a skin
  5) Exit

Choice: `)
		choice, err := in.ReadString('\n')
		if err != nil {
			return
		}
		switch strings.TrimSpace(choice) {
		case "1":
			if elevated("install") {
				install(false)
			}
		case "2":
			if elevated("install --s3") {
				install(true)
			}
		case "3":
			if elevated("uninstall") {
				uninstall()
			}
		case "4":
			fmt.Print("Minecraft username [Notch]: ")
			name, _ := in.ReadString('\n')
			if name = strings.TrimSpace(name); name == "" {
				name = "Notch"
			}
			runTest(name)
		case "5", "q", "":
			return
		}
		fmt.Print("\nEnter...")
		in.ReadString('\n')
	}
}
