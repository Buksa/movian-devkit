//go:build linux

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestGDBCollectorRejectsMismatchedParentDespiteMatchingTracer(t *testing.T) {
	id := collectorIdentity{GDBPID: 23, GDBStart: 77, InferiorPID: 42, InferiorStart: 88}
	start := func(pid int) uint64 { return map[int]uint64{23: 77, 42: 88}[pid] }
	observe := func(parent int) func(int) ([]byte, error) {
		return func(int) ([]byte, error) { return []byte(fmt.Sprintf("PPid:\t%d\nTracerPid:\t23\n", parent)), nil }
	}
	if err := collectorVerifyProcWith(id, start, observe(23)); err != nil {
		t.Fatalf("fully witnessed: %v", err)
	}
	if err := collectorVerifyProcWith(id, start, observe(24)); err == nil {
		t.Fatal("foreign parent was accepted just because tracer matched")
	}
}

func TestGDBCollectorRefusesAckWithoutMandatoryProbes(t *testing.T) {
	for _, tc := range []struct {
		name, armed, missing string
		exploration, allowed bool
	}{
		{"complete", `"main_init","app_shutdown","shutdown_eject","arch_exit"`, "", false, true},
		{"default-refuses", `"main_init","app_shutdown","shutdown_eject"`, `"arch_exit"`, false, false},
		{"exploratory-opt-in", `"main_init","app_shutdown","shutdown_eject"`, `"arch_exit"`, true, true},
		{"missing-list-cannot-fake", `"main_init","app_shutdown","shutdown_eject"`, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			id := collectorIdentity{SessionID: "fixture", Protocol: collectorProtocol}
			row := fmt.Sprintf(`{"seq":1,"event":"collector-installed","sessionId":"fixture","armed":[%s],"mandatoryMissing":[%s]}`+"\n", tc.armed, tc.missing)
			lspTestFile(t, filepath.Join(dir, "events.jsonl"), row, 0600)
			err := collectorAcknowledgeWith(dir, id, tc.exploration, func(collectorIdentity) error { return nil })
			_, ack := os.Stat(filepath.Join(dir, "ready-ack.json"))
			if tc.allowed && (err != nil || ack != nil) {
				t.Fatalf("authorized inferior not acknowledged: %v / %v", err, ack)
			}
			if !tc.allowed && (err == nil || !strings.Contains(err.Error(), "mandatory probes are unbound") || !os.IsNotExist(ack)) {
				t.Fatalf("unauthorized inferior was acknowledged: %v / %v", err, ack)
			}
		})
	}
}

const collectorFixtureDev15 = `
import json, os, sys, types
gdb = types.ModuleType("gdb")
sys.modules["gdb"] = gdb
class Command:
    def __init__(self,*args): pass
gdb.Command = gdb.Breakpoint = Command
gdb.COMMAND_RUNNING = gdb.COMMAND_DATA = 0
gdb.selected_thread = lambda: None
gdb.write = lambda s: None
gdb.parse_and_eval = lambda key: None
ns = {}
exec(compile(open("collector.py", "rb").read(), "mdev-fixture", "exec"), ns)
c = ns["_Collector"](".", "current-session")
`

func collectorRunPython(t *testing.T, tail string) (string, []byte) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	dir := t.TempDir()
	lspTestFile(t, filepath.Join(dir, "collector.py"), string(gdbCollectorBridge), 0600)
	lspTestFile(t, filepath.Join(dir, "fixture.py"), collectorFixtureDev15+tail, 0600)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "fixture.py")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bridge fixture: %v: %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	return dir, b
}

func TestGDBCollectorBoundsThreadEventsAndJSONL(t *testing.T) {
	_, b := collectorRunPython(t, `
cap = ns["_THREAD_EVENT_CAP"]
fake = types.SimpleNamespace(inferior_thread=None)
for _ in range(cap+20):
    c.new_thread(fake)
    c.old_thread(fake)
assert c.thread_counts == {"thread-started": cap, "thread-exited": cap}
# Simulate a file near its budget with a small test ceiling.
ns["_EVENT_BYTES"] = c.written + 8192
ns["_EVENT_RESERVE"] = 4096
for _ in range(200):
    c.emit("fixture", "enter", "fixture", {"payload": "x"*700})
c.exited(types.SimpleNamespace(exit_code=0))
c.close()
assert os.path.getsize("events.jsonl") <= ns["_EVENT_BYTES"]
`)
	if strings.Count(string(b), `"event":"thread-started"`) != 512 || strings.Count(string(b), `"event":"thread-exited"`) != 512 {
		t.Fatal("thread event cap did not govern persisted events")
	}
	for _, reason := range []string{"thread-started-limit", "thread-exited-limit", "byte-limit"} {
		if strings.Count(string(b), `"reason":"`+reason+`"`) != 1 {
			t.Fatalf("expected one truncation marker for %s", reason)
		}
	}
	if !strings.Contains(string(b), `"event":"inferior-exited"`) || !strings.Contains(string(b), `"event":"collector-final"`) {
		t.Fatal("capture limit swallowed essential final records")
	}
	for i, row := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e struct{ Seq int }
		if json.Unmarshal([]byte(row), &e) != nil || e.Seq != i+1 {
			t.Fatalf("invalid bounded JSONL sequence at line %d", i+1)
		}
	}
}

func TestGDBCollectorReportsConfirmedTerminationNotMereStop(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(fmt.Sprint("terminated=", terminal), func(t *testing.T) {
			terminalValue := "False"
			if terminal {
				terminalValue = "True"
			}
			dir, b := collectorRunPython(t, "terminal = "+terminalValue+"\n"+`
c.stop(types.SimpleNamespace(stop_signal="SIGABRT"))
def execute(command, *, to_string):
    assert command == "signal SIGABRT" and to_string
    if terminal:
        # Older GDB may lack $_exitsignal even with a witnessed ExitedEvent.
        c.exited(types.SimpleNamespace(exit_code=8))
        return "Program terminated with signal SIGABRT, Aborted.\n"
    c.stop(types.SimpleNamespace(stop_signal="SIGABRT"))
    c.exited(types.SimpleNamespace(exit_code=8))
    return "Thread 1 received signal SIGABRT, Aborted.\n"
gdb.execute = execute
c.deliver_signal("SIGABRT")
c.close()
`)
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			var exit collectorExitEvidence
			for _, row := range lines {
				if strings.Contains(row, `"event":"inferior-exited"`) {
					if err := json.Unmarshal([]byte(row), &exit); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := collectorRecordExit(dir, "current-session", 8, ""); err != nil {
				t.Fatal(err)
			}
			out, err := os.ReadFile(filepath.Join(dir, "collector-exit.json"))
			if err != nil {
				t.Fatal(err)
			}
			if terminal {
				if exit.Signal != "SIGABRT" || exit.SignalNumber != 6 || exit.ExitCode != nil ||
					!strings.Contains(string(out), `"signal":"SIGABRT"`) || !strings.Contains(string(out), `"signalNumber":6`) {
					t.Fatalf("confirmed SIGABRT incomplete: %+v / %s", exit, out)
				}
			} else if exit.Signal != "" || exit.SignalNumber != 0 || exit.ExitCode == nil || *exit.ExitCode != 8 ||
				strings.Contains(string(out), `"signal":"SIGABRT"`) {
				t.Fatalf("a mere stop became false signal evidence: %+v / %s", exit, out)
			}
		})
	}
}

func TestGDBCollectorReplaysCTrapExit(t *testing.T) {
	for _, mode := range []string{"delivered", "not-delivered", "unrelated-code", "non-trap", "stale-exit", "stop-only"} {
		t.Run(mode, func(t *testing.T) {
			dir, events := collectorRunPython(t, "mode = "+fmt.Sprintf("%q", mode)+"\n"+`
# GDB 15.1 saw the initial SIGABRT stop but then a normal exit code
# (_exit(8) in the C trap handler), not a terminal-signal notification.
name = "SIGUSR1" if mode == "non-trap" else "SIGABRT"
c.stop(types.SimpleNamespace(stop_signal=name))
def execute(command, *, to_string):
    assert command == "signal " + name and to_string
    if mode == "stale-exit":
        return ""
    code = 7 if mode == "unrelated-code" else 8
    c.exited(types.SimpleNamespace(exit_code=code))
    return "[Inferior 1 (process 146885) exited with code %03o]\n" % code
gdb.execute = execute
if mode in ("not-delivered", "stale-exit"):
    c.exited(types.SimpleNamespace(exit_code=8))
if mode not in ("not-delivered", "stop-only"):
    c.deliver_signal(name)
c.close()
`)
			type row struct {
				Event string
				collectorExitEvidence
			}
			var stop, exit row
			var exits int
			for _, raw := range strings.Split(strings.TrimSpace(string(events)), "\n") {
				var r row
				if err := json.Unmarshal([]byte(raw), &r); err != nil {
					t.Fatal(err)
				}
				switch r.Event {
				case "inferior-stopped":
					stop = r
				case "inferior-exited":
					exit = r
					exits++
				}
			}
			wantStop, wantNum := "SIGABRT", int(syscall.SIGABRT)
			if mode == "non-trap" {
				wantStop, wantNum = "SIGUSR1", int(syscall.SIGUSR1)
			}
			if stop.Signal != wantStop || stop.SignalNumber != wantNum {
				t.Fatalf("incomplete stop telemetry: %+v", stop)
			}
			if mode == "stop-only" {
				_, err := os.Stat(filepath.Join(dir, "inferior-exit.json"))
				if exits != 0 || !os.IsNotExist(err) {
					t.Fatalf("stop alone produced exit evidence: events=%s sidecar=%v", events, err)
				}
				return
			}
			if exits != 1 {
				t.Fatalf("expected one exit, got %d", exits)
			}
			code := 8
			if mode == "unrelated-code" {
				code = 7
			}
			if err := collectorRecordExit(dir, "current-session", code, ""); err != nil {
				t.Fatal(err)
			}
			var side, collected collectorExitEvidence
			for name, dst := range map[string]*collectorExitEvidence{"inferior-exit.json": &side, "collector-exit.json": &collected} {
				b, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(b, dst); err != nil {
					t.Fatal(err)
				}
				if name == "collector-exit.json" {
					var footer struct{ InferiorExitCode *int }
					if json.Unmarshal(b, &footer) != nil || footer.InferiorExitCode == nil || *footer.InferiorExitCode != code {
						t.Fatalf("C crash handler exit code lost: %s", b)
					}
				}
			}
			for _, event := range []collectorExitEvidence{exit.collectorExitEvidence, side, collected} {
				if event.ExitCode == nil || *event.ExitCode != code {
					t.Fatalf("GDB code changed: %+v", event)
				}
				if mode == "delivered" {
					if event.Signal != "SIGABRT" || event.SignalNumber != 6 || event.SignalEvidence != "delivered-fatal-stop" {
						t.Fatalf("delivered SIGABRT missing or unqualified: %+v", event)
					}
				} else if event.Signal != "" || event.SignalNumber != 0 || event.SignalEvidence != "" {
					t.Fatalf("unwitnessed cause reported: %+v", event)
				}
			}
		})
	}
}

func TestGDBCollectorExitEvidenceGuards(t *testing.T) {
	for _, tc := range []struct {
		name, evidence string
		want           bool
	}{
		{"valid-kernel-exit", `"exitCode":null,"signal":"SIGABRT","signalNumber":6`, true},
		{"code-is-not-signal-exit", `"exitCode":8,"signal":"SIGABRT","signalNumber":6`, false},
		{"malformed-signal-name", `"exitCode":null,"signal":"SIGABRT bogus","signalNumber":6`, false},
		{"wrong-crash-exit-code", `"exitCode":7,"signal":"SIGABRT","signalNumber":6,"signalEvidence":"delivered-fatal-stop"`, false},
		{"wrong-crash-signal-number", `"exitCode":8,"signal":"SIGABRT","signalNumber":7,"signalEvidence":"delivered-fatal-stop"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			lspTestFile(t, filepath.Join(dir, "inferior-exit.json"), `{"sessionId":"current-session",`+tc.evidence+`}`, 0600)
			if err := collectorRecordExit(dir, "current-session", 8, ""); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(filepath.Join(dir, "collector-exit.json"))
			if err != nil {
				t.Fatal(err)
			}
			var got collectorExitEvidence
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			if tc.want && (got.Signal != "SIGABRT" || got.SignalNumber != 6) ||
				!tc.want && (got.Signal != "" || got.SignalNumber != 0) {
				t.Fatalf("incorrect signal evidence: %s", b)
			}
		})
	}
}

func TestGDBCollectorDefaultByteReserve(t *testing.T) {
	_, events := collectorRunPython(t, `
# Simulate an existing stream near the actual production cutoff, without
# overriding either production constant or writing a 16 MiB fixture.
c.written = (16 << 20) - (64 << 10) - 512
c.emit("fixture", "small", None)
c.emit("fixture", "too-large-for-ordinary-budget", None, {"payload": "x"*640})
c.exited(types.SimpleNamespace(exit_code=0))
c.close()
`)
	for _, want := range []string{`"event":"small"`, `"reason":"byte-limit"`, `"event":"inferior-exited"`, `"event":"collector-final"`} {
		if !strings.Contains(string(events), want) {
			t.Fatalf("missing %s at default budget boundary: %s", want, events)
		}
	}
	if strings.Contains(string(events), `"event":"too-large-for-ordinary-budget"`) {
		t.Fatalf("ordinary event used reserved bytes: %s", events)
	}
}

func TestGDBCollectorPrunesOnlyCompletedOwnedCaptures(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	var completed []string
	for i := 0; i < 7; i++ {
		dir := filepath.Join(root, fmt.Sprintf("collector-%d", i+1))
		lspTestFile(t, filepath.Join(dir, "collector-exit.json"), `{"sessionId":"old-session","exitCode":0}`, 0600)
		stamp := time.Unix(int64(100+i), 0)
		if err := os.Chtimes(dir, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		completed = append(completed, dir)
	}
	current := filepath.Join(root, "collector-101")
	unfinished := filepath.Join(root, "collector-102")
	extra := filepath.Join(t.TempDir(), "other")
	for _, path := range []string{current, unfinished, extra} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "collector-103")
	if err := os.Symlink(extra, link); err != nil {
		t.Fatal(err)
	}
	if err := collectorPrune(root, current); err != nil {
		t.Fatal(err)
	}
	for _, dir := range completed[:3] {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("completed capture not pruned: %s: %v", dir, err)
		}
	}
	for _, dir := range append(completed[3:], current, unfinished, extra, link) {
		if _, err := os.Lstat(dir); err != nil {
			t.Fatalf("protected capture was removed: %s: %v", dir, err)
		}
	}
}
