package main

import (
	"fmt"
	"net"
	"os"
	"strings"
	"syscall"
	"time"
)

// servedByXvfb asks the kernel which process listens on a local display.
func servedByXvfb(display string) bool {
	number, local := strings.CutPrefix(display, ":")
	if !local {
		return false // TCP has no peer credentials
	}
	number, _, _ = strings.Cut(number, ".")
	path := "/tmp/.X11-unix/X" + number
	for _, address := range []string{"@" + path, path} {
		conn, err := net.DialTimeout("unix", address, time.Second)
		if err != nil {
			continue
		}
		defer conn.Close()
		raw, err := conn.(*net.UnixConn).SyscallConn()
		if err != nil {
			return false
		}
		var peer *syscall.Ucred
		if err := raw.Control(func(fd uintptr) {
			peer, _ = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		}); err != nil || peer == nil {
			return false
		}
		// The PID is 0 for a server outside this PID namespace (WSLg).
		comm, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", peer.Pid))
		return err == nil && strings.TrimSpace(string(comm)) == "Xvfb"
	}
	return false
}
