//go:build unix

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The fixture starts with no listener log. Its controller can publish the
// port or make it exit even if the actual supervisor is killed by a test.
func lifecycleFixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("MDEV_FIXTURE_DIR", dir)
	fixture := filepath.Join(dir, "movian-fixture")
	script := `#!/bin/sh
d="$MDEV_FIXTURE_DIR"
trap 'echo clean >"$d/clean"; exit 0' INT
echo "$$" >"$d/started"
i=0
while [ "$i" -lt 600 ] && [ ! -f "$d/exit" ]; do
  if [ -f "$d/publish" ] && [ ! -f "$d/published" ]; then
    echo 'http-server: Listening on port 42317'
    touch "$d/published"
  fi
  i=$((i+1))
  sleep 0.025
done
`
	if err := os.WriteFile(fixture, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.WriteFile(filepath.Join(dir, "exit"), nil, 0600) })
	return fixture, dir
}

func namedFixtureMarker(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func waitNamedFixture(t *testing.T, what string, check func() bool) {
	t.Helper()
	end := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(end) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func waitNamedFile(t *testing.T, path string) {
	t.Helper()
	waitNamedFixture(t, path, func() bool { _, err := os.Stat(path); return err == nil })
}

func execNamedFixture(t *testing.T, mdev string, args ...string) ([]byte, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, mdev, args...).CombinedOutput()
}

func TestNamedCallerDiesBeforeReceipt(t *testing.T) {
	mdev := buildTestMdev(t)
	fixture, dir := lifecycleFixture(t)
	t.Cleanup(func() { _, _ = execNamedFixture(t, mdev, "stop", "--name", "stranded") })
	proc := exec.Command(mdev, "run", "--name", "stranded", "--binary", fixture, "--ready-timeout", "2s")
	var output bytes.Buffer
	proc.Stdout, proc.Stderr = &output, &output
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if proc.ProcessState == nil {
			_ = proc.Process.Kill()
			_ = proc.Wait()
		}
	})
	waitNamedFile(t, filepath.Join(dir, "started"))
	if err := proc.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := proc.Wait(); err == nil {
		t.Fatal("caller had already exited")
	}
	namedFixtureMarker(t, filepath.Join(dir, "publish"))
	root, err := runtimeNamedDir("stranded", false)
	if err != nil {
		t.Fatal(err)
	}
	waitNamedFile(t, filepath.Join(root, "session.json"))
	reply, err := execNamedFixture(t, mdev, "stop", "--name", "stranded")
	if err != nil || !strings.Contains(string(reply), `"stopped":true`) {
		t.Fatalf("cannot stop after caller death: %s %v", reply, err)
	}
	waitNamedFile(t, filepath.Join(dir, "clean"))
}

func TestNamedSupervisorDeathKeepsOwnedChildLease(t *testing.T) {
	mdev := buildTestMdev(t)
	fixture, dir := lifecycleFixture(t)
	namedFixtureMarker(t, filepath.Join(dir, "publish"))
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	proc := exec.Command(mdev, "run", "--named-owner", "--name", "lost-owner", "--binary", fixture, "--ready-timeout", "500ms")
	proc.ExtraFiles = []*os.File{w}
	if err = proc.Start(); err != nil {
		w.Close()
		t.Fatal(err)
	}
	w.Close()
	t.Cleanup(func() {
		if proc.ProcessState == nil {
			_ = proc.Process.Kill()
			_ = proc.Wait()
		}
	})
	_ = r.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(r).ReadBytes('\n')
	var state runtimeNamedState
	if err != nil || json.Unmarshal(line, &state) != nil || !state.Started {
		t.Fatalf("supervisor did not publish: %s %v", line, err)
	}
	if err = proc.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = proc.Wait()
	t.Run("recovery", func(t *testing.T) {
		pidFile, err := os.ReadFile(filepath.Join(dir, "started"))
		if err != nil {
			t.Fatal(err)
		}
		wantPID, err := strconv.Atoi(strings.TrimSpace(string(pidFile)))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := execNamedFixture(t, mdev, "session", "--name", "lost-owner")
		var lookup runtimeNamedState
		if err != nil || json.Unmarshal(raw, &lookup) != nil || lookup.PID != wantPID || state.PID != wantPID || !lookup.LeaseHeld {
			t.Errorf("receipt and lookup did not report direct child PID %d: %s %v", wantPID, raw, err)
		}
		// Stop cannot recover by signaling the PID in session.json; it
		// must return an error and explain how to identify the child.
		raw, err = execNamedFixture(t, mdev, "stop", "--name", "lost-owner")
		got := string(raw)
		if err == nil || !strings.Contains(got, "session lease is still held") ||
			!strings.Contains(got, "loopback port 42317") ||
			!strings.Contains(got, "mdev key --name lost-owner Quit") ||
			!strings.Contains(got, "recorded PID "+strconv.Itoa(wantPID)+" is advisory only") ||
			!strings.Contains(got, "--persistent followed by "+strconv.Quote(state.Profile)) ||
			(runtime.GOOS == "linux" && !strings.Contains(got, "/proc/"+strconv.Itoa(wantPID)+"/cmdline")) {
			t.Errorf("stop did not give safe recovery guidance: %s %v", got, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "clean")); !os.IsNotExist(err) {
			t.Errorf("unreachable stop signaled the child: %v", err)
		}
	})
	raw, err := execNamedFixture(t, mdev, "run", "--name", "lost-owner", "--binary", fixture, "--wipe")
	if err == nil || !strings.Contains(string(raw), "already running") {
		t.Fatalf("replacement allowed while orphan owns lease: %s %v", raw, err)
	}
	namedFixtureMarker(t, filepath.Join(dir, "exit"))
	waitNamedFixture(t, "inherited lease release", func() bool {
		got, err := runtimeNamedLookup("lost-owner")
		return err == nil && !got.LeaseHeld
	})
	if raw, err := execNamedFixture(t, mdev, "stop", "--name", "lost-owner"); err == nil ||
		strings.Contains(string(raw), "session lease is still held") {
		t.Fatalf("stop suggested stale recovery after lease release: %s %v", raw, err)
	}
}

func TestNamedStopDuringStartup(t *testing.T) {
	mdev := buildTestMdev(t)
	fixture, dir := lifecycleFixture(t)
	t.Cleanup(func() { _, _ = execNamedFixture(t, mdev, "stop", "--name", "slow-start") })
	proc := exec.Command(mdev, "run", "--name", "slow-start", "--binary", fixture)
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if proc.ProcessState == nil {
			_ = proc.Process.Kill()
			_ = proc.Wait()
		}
	})
	waitNamedFile(t, filepath.Join(dir, "started"))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	got, err := exec.CommandContext(ctx, mdev, "stop", "--name", "slow-start").CombinedOutput()
	if err != nil || !strings.Contains(string(got), `"stopped":true`) {
		t.Fatalf("stop blocked on port discovery: %s %v", got, err)
	}
	waitNamedFile(t, filepath.Join(dir, "clean"))
	if err = proc.Wait(); err == nil {
		t.Fatal("interrupted start reported success")
	}
}

func TestNamedLookupAndStartLeaseModes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	dir, err := runtimeNamedDir("readers", true)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtimeNamedSave(dir, runtimeNamedState{Name: "readers", Started: true}); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(dir, "owner.lock")
	reader, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err = syscall.Flock(int(reader.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	if state, err := runtimeNamedLookup("readers"); err != nil || state.LeaseHeld {
		t.Errorf("reader incorrectly counted as running owner: %+v %v", state, err)
	}
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(25 * time.Millisecond)
		_ = reader.Close()
	}()
	owner, err := runtimeNamedAcquire(dir)
	<-released
	if err != nil {
		t.Fatalf("short-lived lookup prevented start: %v", err)
	}
	owner.Close()
}

func TestNamedOwnerHiddenInHelp(t *testing.T) {
	var help bytes.Buffer
	if code := runRuntimeSession(context.Background(), []string{"run", "-h"}, io.Discard, &help); code != 0 || strings.Contains(help.String(), "named-owner") {
		t.Fatalf("internal switch in help: code %d, %s", code, &help)
	}
}

func TestNamedHandshakeBadReceiptAndTimeout(t *testing.T) {
	for _, tc := range []struct {
		name, script, want string
		deadline           time.Duration
	}{
		{"malformed", "echo 'not JSON' >&3; while :; do :; done", "invalid startup receipt", time.Second},
		{"timeout", "while :; do :; done", "", 120 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			proc := exec.CommandContext(ctx, "/bin/sh", "-c", tc.script)
			var out bytes.Buffer
			err := runtimeNamedHandshake(ctx, proc, &out, io.Discard, tc.deadline)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("malformed receipt not rejected: %v", err)
				}
			} else if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("deadline not enforced: %v", err)
			}
			if ctx.Err() != nil || proc.ProcessState == nil || out.Len() != 0 {
				t.Fatalf("failed handshake not reaped promptly: %v %v %q", ctx.Err(), proc.ProcessState, &out)
			}
		})
	}
}
