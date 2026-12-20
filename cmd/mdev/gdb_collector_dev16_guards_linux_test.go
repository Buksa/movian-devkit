//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func makeCollectorHistoryFixture(t *testing.T, root, suffix string, stamp int64, ready *collectorIdentity) string {
	t.Helper()
	dir := filepath.Join(root, "collector-"+suffix)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	lspTestFile(t, filepath.Join(dir, "collector-exit.json"), `{"sessionId":"completed-session","exitCode":0}`, 0600)
	if ready != nil {
		data, err := json.Marshal(ready)
		if err != nil {
			t.Fatal(err)
		}
		lspTestFile(t, filepath.Join(dir, "ready.json"), string(data), 0600)
	}
	stampTime := time.Unix(stamp, 0)
	if err := os.Chtimes(dir, stampTime, stampTime); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestGDBCollectorPruneGuardFixtures(t *testing.T) {
	pid := os.Getpid()
	birth, err := strconv.ParseUint(namedProcessStart(pid), 10, 64)
	if err != nil || birth == 0 {
		t.Fatalf("cannot observe test process birth: %d %v", birth, err)
	}
	for _, mode := range []string{"live-gdb", "live-inferior", "permissions", "uid", "session-mismatch", "nondigits", "current"} {
		t.Run(mode, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "session")
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			uid, suffix, current := os.Geteuid(), "1", ""
			var ready *collectorIdentity
			switch mode {
			case "live-gdb":
				ready = &collectorIdentity{SessionID: "completed-session", GDBPID: pid, GDBStart: birth}
			case "live-inferior":
				ready = &collectorIdentity{SessionID: "completed-session", InferiorPID: pid, InferiorStart: birth}
			case "session-mismatch":
				ready = &collectorIdentity{SessionID: "not-the-completed-session"}
			case "nondigits":
				suffix = "not-digits"
			case "uid":
				// Exercise the capture-directory ownership comparison as an
				// ordinary user, without chown, root, or user namespaces.
				uid++
			}
			candidate := makeCollectorHistoryFixture(t, root, suffix, 100, ready)
			for i := 2; i < 8; i++ {
				makeCollectorHistoryFixture(t, root, strconv.Itoa(i), 100+int64(i), nil)
			}
			if mode == "current" {
				current = candidate
			}
			if mode == "permissions" {
				if err := os.Chmod(candidate, 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := collectorPruneForUID(root, current, uid); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(candidate); err != nil {
				t.Fatalf("removed protected %s capture: %v", mode, err)
			}
			if mode != "uid" {
				oldCompleted := filepath.Join(root, "collector-2")
				if _, err := os.Lstat(oldCompleted); !os.IsNotExist(err) {
					t.Fatalf("prune not exercised; old completed capture still exists: %v", err)
				}
			}
		})
	}
}

func TestGDBCollectorSupervisorPrunesOnExit(t *testing.T) {
	ctx, core, binary, gdb := makeCollectorSupervisorFixture(t, "prune")
	root, err := runtimeNamedDir("test", true)
	if err != nil {
		t.Fatal(err)
	}
	first := ""
	for i := 1; i <= 7; i++ {
		dir := makeCollectorHistoryFixture(t, root, strconv.Itoa(i), 100+int64(i), nil)
		if i == 1 {
			first = dir
		}
	}
	var receipt runtimeNamedReceipt
	var out, errs bytes.Buffer
	args := []string{"run", "--name", "test", "--core", core, "--binary", binary, "--gdb-collector", "--gdb", gdb, "--no-preview-helper"}
	rc := runRuntimeSessionWithReceipt(ctx, args, &out, &errs, &receipt)
	if receipt.Started {
		t.Cleanup(func() {
			stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = runtimeStopControl(stop, receipt.Control)
		})
	}
	if rc != 0 || !receipt.Ready || receipt.CollectorDir == "" {
		t.Fatalf("launch receipt rc=%d %+v: %s / %s", rc, receipt, out.String(), errs.String())
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("old history was removed before supervisor exit: %v", err)
	}
	if err := runtimeStopControl(ctx, receipt.Control); err != nil {
		t.Fatal(err)
	}
	if got := string(collectorSupervisorFixtureFile(t, "return")); got != "0" {
		t.Fatalf("supervisor shutdown failed: rc=%s", got)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	kept := 0
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "collector-") {
			kept++
		}
	}
	if _, err := os.Stat(first); kept != 5 || !os.IsNotExist(err) {
		t.Fatalf("supervisor exit left %d captures; oldest stat=%v", kept, err)
	}
	if _, err := os.Stat(filepath.Join(receipt.CollectorDir, "collector-exit.json")); err != nil {
		t.Fatalf("missing current capture's exit footer: %v", err)
	}
}

func TestGDBCollectorAcknowledgesOnlyFirstCurrentSessionEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, session string
		seq           int
		allowed       bool
	}{
		{"current-first", "fixture", 1, true},
		{"wrong-sequence", "fixture", 2, false},
		{"different-session", "other", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			id := collectorIdentity{SessionID: "fixture", Protocol: collectorProtocol}
			row := fmt.Sprintf(`{"seq":%d,"event":"collector-installed","sessionId":%q,"armed":["main_init","app_shutdown","shutdown_eject","arch_exit"],"mandatoryMissing":[]}`+"\n", tc.seq, tc.session)
			lspTestFile(t, filepath.Join(dir, "events.jsonl"), row, 0600)
			err := collectorAcknowledgeWith(dir, id, false, func(collectorIdentity) error { return nil })
			_, ack := os.Stat(filepath.Join(dir, "ready-ack.json"))
			if tc.allowed && (err != nil || ack != nil) {
				t.Fatalf("valid current launch was not acknowledged: %v / %v", err, ack)
			}
			if !tc.allowed && (err == nil || !strings.Contains(err.Error(), "invalid current-session mandatory probe evidence") || !os.IsNotExist(ack)) {
				t.Fatalf("bad probe evidence was acknowledged: %v / %v", err, ack)
			}
		})
	}
}
