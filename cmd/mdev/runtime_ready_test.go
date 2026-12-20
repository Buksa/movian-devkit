//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNamedStartupWaitsForNavigation(t *testing.T) {
	mdev := buildTestMdev(t)
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("HOME", dir)
	gate := filepath.Join(dir, "gate")
	t.Setenv("MDEV_TEST_FRAME_GATE", gate)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(dir, "movian-fixture")
	if err := os.WriteFile(fixture, []byte("#!/bin/sh\nMDEV_TEST_ATTACHED=1 exec "+strconv.Quote(self)+" -test.run=^TestDev5NamedFixture$ -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	start := func(name, budget string) *exec.Cmd {
		t.Helper()
		t.Cleanup(func() { _, _ = execNamedFixture(t, mdev, "stop", "--name", name) })
		return exec.Command(mdev, "run", "--name", name, "--binary", fixture, "--ready-timeout", budget)
	}
	t.Run("timeout-keeps-session", func(t *testing.T) {
		cmd := start("timeout", "600ms")
		var errs bytes.Buffer
		cmd.Stderr = &errs
		out, err := cmd.Output()
		var state runtimeNamedState
		if err != nil || json.Unmarshal(out, &state) != nil || !state.Started || state.Ready {
			t.Fatalf("want started but not ready: %s %v", out, err)
		}
		if !strings.Contains(errs.String(), "UI readiness was not verified") {
			t.Fatalf("missing timeout hint: %s", &errs)
		}
		out, err = execNamedFixture(t, mdev, "stop", "--name", "timeout")
		if err != nil || !strings.Contains(string(out), `"stopped":true`) {
			t.Fatalf("session unavailable after timeout: %s %v", out, err)
		}
	})
	_ = os.Remove(gate + ".frame-polled")
	t.Run("immediate-open", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		cmd := start("dev", "8s")
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		finished := make(chan struct{})
		var runErr error
		go func() { runErr = cmd.Wait(); close(finished) }()
		t.Cleanup(func() {
			select {
			case <-finished:
			default:
				_, _ = execNamedFixture(t, mdev, "stop", "--name", "dev")
				_ = cmd.Process.Kill()
				<-finished
			}
		})
		waitPoll := func(path string) {
			t.Helper()
			deadline := time.After(5 * time.Second)
			for {
				if _, err := os.Stat(path); err == nil {
					return
				}
				select {
				case <-finished:
					t.Fatalf("run returned before %s: %s %s %v", filepath.Base(path), &stdout, &stderr, runErr)
				case <-deadline:
					t.Fatalf("no startup poll for %s", filepath.Base(path))
				case <-time.After(10 * time.Millisecond):
				}
			}
		}
		waitPoll(gate + ".frame-polled")
		namedFixtureMarker(t, gate+".frame")
		waitPoll(gate + ".url-polled")
		namedFixtureMarker(t, gate+".home")
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Fatal("startup did not release after UI and home became ready")
		}
		var state runtimeNamedState
		if runErr != nil || json.Unmarshal(stdout.Bytes(), &state) != nil || !state.Ready {
			t.Fatalf("want witnessed readiness: %s %s %v", &stdout, &stderr, runErr)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, mdev, "open", "--name", "dev", "--timeout", "3s", "settings:").CombinedOutput()
		if err != nil || !strings.Contains(string(out), `"url":"settings:"`) {
			t.Fatalf("immediate open: %s %v", out, err)
		}
	})
}
