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
	version       = "1.1.0"
	skinHost      = "skins.minecraft.net"
	listenAddr    = "127.0.0.1:80"
	tlsListenAddr = "127.0.0.1:443"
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
		s3 := fs.Bool("s3", false, "also pass HTTPS for "+s3Host+" through (needed when it is in the hosts file)")
		tlsAddr := fs.String("tls-addr", tlsListenAddr, "address for the HTTPS passthrough, with -s3")
		fs.Parse(args)
		if !*s3 {
			*tlsAddr = ""
		}
		stop := make(chan struct{})
		go func() {
			c := make(chan os.Signal, 1)
			signal.Notify(c, os.Interrupt)
			<-c
			close(stop)
		}()
		if err := serve(*addr, *tlsAddr, stop); err != nil {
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
  legacy-skin-proxy install         install the background service for 1.3 to 1.7.5 (admin)
  legacy-skin-proxy install --s3    also cover Beta to 1.2.5 (routes s3.amazonaws.com through this PC)
  legacy-skin-proxy uninstall       remove everything (admin)
  legacy-skin-proxy status          show what is installed
  legacy-skin-proxy test [name]     check that a skin comes through
  legacy-skin-proxy run [-s3]       run in this window instead of as a service
`)
}

// runTest asks for a skin the same way old clients do, through the hosts
// file, and reports what came back. It checks s3.amazonaws.com too when the
// hosts file sends it here.
func runTest(name string) bool {
	ok := testHost(skinHost, name)
	if ips, err := net.LookupHost(s3Host); err == nil && len(ips) > 0 && ips[0] == "127.0.0.1" {
		ok = testHost(s3Host, name) && ok
		ok = testS3Passthrough() && ok
	}
	return ok
}

// testS3Passthrough checks that other HTTPS traffic for s3.amazonaws.com still
// reaches Amazon with a valid certificate.
func testS3Passthrough() bool {
	c := &http.Client{Timeout: 20 * time.Second}
	resp, err := c.Get("https://" + s3Host + "/")
	if err != nil {
		fmt.Printf("  [X] HTTPS to %s does not get through: %v\n", s3Host, err)
		return false
	}
	resp.Body.Close()
	fmt.Printf("  [OK] Other HTTPS traffic for %s still reaches Amazon (HTTP %d, valid certificate)\n", s3Host, resp.StatusCode)
	return true
}

func testHost(host, name string) bool {
	ips, err := net.LookupHost(host)
	if err != nil || len(ips) == 0 {
		fmt.Printf("  [X] %s does not resolve. The hosts entry is missing.\n", host)
		return false
	}
	if ips[0] != "127.0.0.1" {
		fmt.Printf("  [X] %s points to %s, not to this PC.\n", host, ips[0])
		return false
	}
	fmt.Printf("  [OK] %s -> 127.0.0.1\n", host)

	c := &http.Client{Timeout: 20 * time.Second}
	resp, err := c.Get("http://" + host + "/MinecraftSkins/" + name + ".png")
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
