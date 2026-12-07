//go:build !windows

package main

import "fmt"

func platformMain() bool { return false }

func platformCommand(cmd string, _ []string) bool {
	fmt.Println(`install/uninstall/status are only built in on Windows. On Linux or macOS:

  1. Add this line to /etc/hosts:
       127.0.0.1 ` + skinHost + `
  2. Run the proxy as root (port 80):
       sudo legacy-skin-proxy run
     or keep it running with a systemd unit / launchd job.`)
	return cmd == "status"
}

func menu() { usage() }
