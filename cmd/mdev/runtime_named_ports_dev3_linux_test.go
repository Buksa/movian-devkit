package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Exercise the tcp6 table without ever binding a non-loopback address. Go's
// high-level Listen normally converts IPv4-mapped IPv6 addresses to AF_INET.
func runtimePortsMappedListener(t *testing.T) net.Listener {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET6, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if errors.Is(err, syscall.EAFNOSUPPORT) {
		t.Skipf("IPv6 loopback sockets unavailable: %v", err)
	}
	if err != nil {
		t.Fatal(err)
	}
	file := os.NewFile(uintptr(fd), "mapped-loopback")
	defer file.Close()
	if err := syscall.SetsockoptInt(fd, syscall.IPPROTO_IPV6, syscall.IPV6_V6ONLY, 0); err != nil {
		t.Fatal(err)
	}
	a := &syscall.SockaddrInet6{Addr: [16]byte{10: 255, 11: 255, 12: 127, 15: 1}}
	if err := syscall.Bind(fd, a); err != nil {
		if errors.Is(err, syscall.EADDRNOTAVAIL) {
			t.Skipf("IPv4-mapped loopback unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if err := syscall.Listen(fd, 16); err != nil {
		t.Fatal(err)
	}
	l, err := net.FileListener(file)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestNamedSessionOwnedHTTPPortTCP6AndSeveralListeners(t *testing.T) {
	// An owned TCP listener that responds but is not Movian must be skipped.
	wrong := httptest.NewServer(http.NotFoundHandler())
	defer wrong.Close()
	release := filepath.Join(t.TempDir(), "release")
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	foreign := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNamedPortFixtureProcess$")
	foreign.Env = append(os.Environ(), "MDEV_PORT_FIXTURE_RELEASE="+release)
	if err := foreign.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = foreign.Wait() })
	foreignPort := waitForNamedPortFile(t, release+".port")
	if !runtimeTryPort(ctx, foreignPort) {
		t.Fatal("foreign test fixture should look like Movian over HTTP")
	}
	if got := runtimeOwnedHTTPPort(ctx, os.Getpid()); got != 0 {
		t.Fatalf("a non-Movian or foreign listener was selected: %d", got)
	}

	server := httptest.NewUnstartedServer(http.HandlerFunc(fixture))
	server.Listener.Close()
	server.Listener = runtimePortsMappedListener(t)
	server.Start()
	defer server.Close()
	want := server.Listener.Addr().(*net.TCPAddr).Port
	if got := runtimeOwnedHTTPPort(ctx, os.Getpid()); got != want {
		t.Fatalf("owned IPv4-mapped tcp6 listener: got %d want %d", got, want)
	}
}

func waitForNamedPortFile(t *testing.T, path string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(path)
		if err == nil {
			if port, err := strconv.Atoi(string(b)); err == nil && port > 0 {
				return port
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("fixture did not publish port: %s", path)
	return 0
}

func TestNamedSessionLateHTTPPortCLI(t *testing.T) {
	mdev := buildTestMdev(t)
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("HOME", root)
	release := filepath.Join(root, "release")
	t.Setenv("MDEV_PORT_FIXTURE_RELEASE", release)
	t.Setenv("MDEV_PORT_FIXTURE_TESTBIN", os.Args[0])
	shim := filepath.Join(root, "movian-fixture")
	if err := os.WriteFile(shim, []byte("#!/bin/sh\nexec \"$MDEV_PORT_FIXTURE_TESTBIN\" -test.run='^TestNamedPortFixtureProcess$'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, mdev, args...).Output()
	}
	t.Cleanup(func() { _, _ = run("stop", "--name", "late") })
	out, err := run("run", "--name", "late", "--binary", shim, "--ready-timeout", "600ms")
	var state runtimeNamedState
	if err != nil || json.Unmarshal(out, &state) != nil || !state.Started || state.Port != 0 {
		t.Fatalf("startup must return before HTTP is available: %q %v", out, err)
	}
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	want := waitForNamedPortFile(t, release+".port")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		out, err = run("session", "--name", "late")
		if err != nil || json.Unmarshal(out, &state) != nil || !state.LeaseHeld {
			t.Fatalf("lookup failed while waiting for late port: %q %v", out, err)
		}
		if state.Port == want {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if state.Port != want {
		t.Fatalf("lookup did not refresh late port: got %d want %d", state.Port, want)
	}
	if out, err := run("stop", "--name", "late"); err != nil || !strings.Contains(string(out), `"stopped":true`) {
		t.Fatalf("stop: %q %v", out, err)
	}
}

// Invoked only in a subprocess via the focused -test.run patterns above.
func TestNamedPortFixtureProcess(t *testing.T) {
	release := os.Getenv("MDEV_PORT_FIXTURE_RELEASE")
	if release == "" {
		return
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)
	deadline := time.NewTimer(25 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(release); err == nil {
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("did not receive release")
		case <-signals:
			return
		case <-tick.C:
		}
	}
	s := httptest.NewServer(http.HandlerFunc(fixture))
	defer s.Close()
	port := s.Listener.Addr().(*net.TCPAddr).Port
	if err := os.WriteFile(release+".port", []byte(fmt.Sprint(port)), 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case <-deadline.C:
		t.Fatal("did not receive shutdown")
	case <-signals:
	}
}
