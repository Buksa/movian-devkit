//go:build unix

package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const legacyFixtureEnv = "MDEV_TEST_LEGACY_SIGNAL_MODE"

func TestLegacySignalShim(t *testing.T) {
	mode := os.Getenv(legacyFixtureEnv)
	if mode == "" {
		return
	}
	args := os.Args[len(os.Args)-2:]
	interrupts := make(chan os.Signal, 1)
	if mode == "cleanup" {
		signal.Notify(interrupts, os.Interrupt)
	} else {
		signal.Reset(os.Interrupt)
	}
	if err := os.WriteFile(args[0], []byte("ready"), 0600); err != nil {
		t.Fatal(err)
	}
	// Keep a live timer so the runtime cannot terminate the unhandled
	// fixture as deadlocked before its parent sends the signal.
	select {
	case <-interrupts:
	case <-time.After(12 * time.Second):
		t.Fatal("test interrupt did not arrive")
	}
	time.Sleep(300 * time.Millisecond)
	if err := os.WriteFile(args[1], []byte("cleaned"), 0600); err != nil {
		t.Fatal(err)
	}
	os.Exit(23)
}

func TestLegacyTerminalInterrupt(t *testing.T) {
	binary := buildTestMdev(t)
	shim, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode string
		code int
	}{
		{"cleanup", 23},
		{"unhandled", 130},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			dir := t.TempDir()
			ready := filepath.Join(dir, "ready")
			marker := filepath.Join(dir, "cleaned")
			config := configFile(t, target{Runtime: "movian6", LegacyExecutable: shim})
			cmd := exec.Command(binary, "legacy", "--config", config, "--target", "tv",
				"--", "-test.run=^TestLegacySignalShim$", "--", ready, marker)
			cmd.Env = append(os.Environ(), legacyFixtureEnv+"="+tc.mode)
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			cmd.WaitDelay = 2 * time.Second
			var out bytes.Buffer
			cmd.Stdout, cmd.Stderr = &out, &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			pgid := cmd.Process.Pid
			waiting := true
			t.Cleanup(func() {
				if waiting {
					_ = syscall.Kill(-pgid, syscall.SIGKILL)
					<-done
				}
			})

			deadline := time.After(8 * time.Second)
			poll := time.NewTicker(10 * time.Millisecond)
			defer poll.Stop()
		readyLoop:
			for {
				if _, err := os.Stat(ready); err == nil {
					break readyLoop
				}
				select {
				case err := <-done:
					waiting = false
					t.Fatalf("wrapper exited before child was ready: %v, %s", err, out.String())
				case <-deadline:
					t.Fatal("legacy child did not become ready")
				case <-poll.C:
				}
			}
			// Simulate terminal Ctrl-C, which signals the whole foreground
			// process group, not just the wrapper PID.
			if err := syscall.Kill(-pgid, syscall.SIGINT); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				waiting = false
				var exit *exec.ExitError
				if !errors.As(err, &exit) || exit.ExitCode() != tc.code || out.Len() != 0 {
					t.Fatalf("want quiet exit %d, got %v; output=%q", tc.code, err, out.String())
				}
			case <-deadline:
				t.Fatal("wrapper did not exit after terminal interrupt")
			}
			if tc.mode == "cleanup" {
				if data, err := os.ReadFile(marker); err != nil || string(data) != "cleaned" {
					t.Fatalf("cleanup marker: %q (%v)", data, err)
				}
			}
		})
	}
}

func TestLegacyRejectsSymlinkToItself(t *testing.T) {
	binary := buildTestMdev(t)
	link := filepath.Join(t.TempDir(), "mdev-link")
	if err := os.Symlink(binary, link); err != nil {
		t.Fatal(err)
	}
	f := configFile(t, target{Runtime: "movian6", LegacyExecutable: link})
	cmd := exec.Command(binary, "legacy", "--config", f, "--target", "tv", "--", "--version")
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 ||
		!bytes.Contains(output, []byte("legacy_executable points to this mdev")) {
		t.Fatalf("want self-delegation error; got %v %q", err, output)
	}
}
