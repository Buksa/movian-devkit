//go:build unix

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestNamedSessionsCLI(t *testing.T) {
	mdev := buildTestMdev(t)
	d := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", d)
	// os.UserConfigDir uses HOME on Darwin rather than XDG_CONFIG_HOME.
	t.Setenv("HOME", d)
	fixture := filepath.Join(d, "movian-fixture")
	script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
 if [ "$1" = "--persistent" ]; then shift; p="$1"; else url="$1"; fi
 shift
done
trap 'echo cleaned >"$p/cleaned"; exit 0' INT
printf '%s' "$url" >"$p/start-url"
echo 'http-server: Listening on port 42317'
while :; do :; done
`
	if err := os.WriteFile(fixture, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, mdev, args...).CombinedOutput()
	}
	stop := func() { _, _ = run("stop", "--name", "pluginQA") }
	t.Cleanup(stop)
	start := func(wipe bool) runtimeNamedState {
		t.Helper()
		args := []string{"run", "--name", "pluginQA", "--binary", fixture}
		if wipe {
			args = append(args, "--wipe")
		}
		args = append(args, "settings:")
		result, err := run(args...)
		if err != nil {
			t.Fatalf("start: %s %v", result, err)
		}
		var s runtimeNamedState
		if e := json.Unmarshal(result, &s); e != nil {
			t.Fatalf("receipt: %s %v", result, e)
		}
		if !s.Started || s.Port != 42317 || s.Name != "pluginQA" || !filepath.IsAbs(s.Log) || !filepath.IsAbs(s.Socket) {
			t.Fatal(s)
		}
		return s
	}
	s := start(false)
	root := filepath.Dir(s.Profile)
	info, err := os.Stat(root)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("private root %s: %v %v", root, info, err)
	}
	data, err := os.ReadFile(filepath.Join(s.Profile, "start-url"))
	if err != nil || string(data) != "settings:" {
		t.Fatalf("start URL %q %s", data, err)
	}
	lookup, err := run("session", "--name", "pluginQA")
	var found runtimeNamedState
	if err != nil || json.Unmarshal(lookup, &found) != nil || found != s {
		t.Fatalf("lookup: %s %v", lookup, err)
	}
	dup, err := run("run", "--name", "pluginQA", "--binary", fixture)
	if err == nil || !strings.Contains(string(dup), "already running") {
		t.Fatalf("duplicate: %s %v", dup, err)
	}
	file := filepath.Join(s.Profile, "saved")
	if err := os.WriteFile(file, []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := run("stop", "--name", "pluginQA")
	if err != nil || !strings.Contains(string(got), `"stopped":true`) {
		t.Fatalf("stop: %s %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(s.Profile, "cleaned")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "cache")); !os.IsNotExist(err) {
		t.Fatal("cache retained", err)
	}
	if s2 := start(false); s2.Profile != s.Profile {
		t.Fatalf("profile path changed: %v", s2)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal("profile not retained", err)
	}
	stop()
	start(true)
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("profile was not wiped", err)
	}
}

func TestNamedSessionStaleSafety(t *testing.T) {
	d := t.TempDir()
	for _, active := range []string{"starting", fmt.Sprint(os.Getpid())} {
		if err := runtimeNamedAtomic(d, "active", []byte(active)); err != nil {
			t.Fatal(err)
		}
		if f, err := runtimeNamedAcquire(d); err == nil {
			f.Close()
			t.Fatal("accepted ambiguous live marker", active)
		}
	}
	const absentPID = 2147483647
	if !errors.Is(syscall.Kill(absentPID, 0), syscall.ESRCH) {
		t.Skip("test's absent PID is not provably absent")
	}
	if err := runtimeNamedAtomic(d, "active", []byte(fmt.Sprint(absentPID))); err != nil {
		t.Fatal(err)
	}
	f, err := runtimeNamedAcquire(d)
	if err != nil {
		t.Fatal("refused provably absent PID", err)
	}
	f.Close()
}

func TestNamedSessionLookupRefreshesLease(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("HOME", root)
	dir, err := runtimeNamedDir("record", true)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := runtimeNamedAcquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err = runtimeNamedSave(dir, runtimeNamedState{Name: "record", Started: true, LeaseHeld: true}); err != nil {
		t.Fatal(err)
	}
	if state, err := runtimeNamedLookup("record"); err != nil || !state.LeaseHeld {
		t.Fatalf("active lease: %+v, %v", state, err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if state, err := runtimeNamedLookup("record"); err != nil || state.LeaseHeld {
		t.Fatalf("stopped lease: %+v, %v", state, err)
	}
}
