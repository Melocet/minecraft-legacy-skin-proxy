// legacy-skin-proxy brings skins and capes back to Minecraft 1.7.5 and older.
//
// Those versions download skins from http://skins.minecraft.net, a host that
// Mojang shut down. This program answers on that host instead: the hosts file
// points skins.minecraft.net at 127.0.0.1, and a small background service
// fetches each skin from Mojang's current API and converts it to the old
// 64x32 format. No mods, works with any launcher.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"image/png"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"time"
)

const (
	version    = "1.0.0"
	skinHost   = "skins.minecraft.net"
	listenAddr = "127.0.0.1:80"
)

func main() {
	if platformMain() {
		return
	}

	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	args := os.Args[min(2, len(os.Args)):]

	switch cmd {
	case "run":
		fs := flag.NewFlagSet("run", flag.ExitOnError)
		addr := fs.String("addr", listenAddr, "address to listen on")
		fs.Parse(args)
		stop := make(chan struct{})
		go func() {
			c := make(chan os.Signal, 1)
			signal.Notify(c, os.Interrupt)
			<-c
			close(stop)
		}()
		if err := serve(*addr, stop); err != nil {
			log.Fatal(err)
		}
	case "test":
		name := "Notch"
		if len(args) > 0 {
			name = args[0]
		}
		if !runTest(name) {
			os.Exit(1)
		}
	case "install", "uninstall", "status":
		if !platformCommand(cmd, args) {
			os.Exit(1)
		}
	case "", "menu":
		menu()
	case "version", "-v", "--version":
		fmt.Println("legacy-skin-proxy", version)
	case "help", "-h", "--help", "/?":
		usage()
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Print(`legacy-skin-proxy ` + version + ` - skins for Minecraft 1.7.5 and older

Usage:
  legacy-skin-proxy                 interactive menu
  legacy-skin-proxy install         install the background service (admin)
  legacy-skin-proxy uninstall       remove everything (admin)
  legacy-skin-proxy status          show what is installed
  legacy-skin-proxy test [name]     check that a skin comes through
  legacy-skin-proxy run [-addr a]   run in this window instead of as a service
`)
}

// runTest asks for a skin the same way an old client does, through the
// hosts file, and reports what came back.
func runTest(name string) bool {
	ips, err := net.LookupHost(skinHost)
	if err != nil || len(ips) == 0 {
		fmt.Printf("  [X] %s does not resolve. The hosts entry is missing.\n", skinHost)
		return false
	}
	if ips[0] != "127.0.0.1" {
		fmt.Printf("  [X] %s points to %s, not to this PC.\n", skinHost, ips[0])
		return false
	}
	fmt.Printf("  [OK] %s -> 127.0.0.1\n", skinHost)

	c := &http.Client{Timeout: 20 * time.Second}
	resp, err := c.Get("http://" + skinHost + "/MinecraftSkins/" + name + ".png")
	if err != nil {
		fmt.Printf("  [X] The service does not answer: %v\n", err)
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		fmt.Printf("  [OK] The service answers, but %q has no premium skin (default skin will show).\n", name)
		return true
	}
	if resp.StatusCode != http.StatusOK {
		fmt.Printf("  [X] The service answered HTTP %d\n", resp.StatusCode)
		return false
	}
	var buf bytes.Buffer
	buf.ReadFrom(resp.Body)
	cfg, err := png.DecodeConfig(bytes.NewReader(buf.Bytes()))
	if err != nil {
		fmt.Printf("  [X] The answer is not a PNG: %v\n", err)
		return false
	}
	fmt.Printf("  [OK] Skin of %s received: %dx%d PNG, %d bytes\n", name, cfg.Width, cfg.Height, buf.Len())
	return true
}
