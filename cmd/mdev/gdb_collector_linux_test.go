//go:build linux

package main

import (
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

const collectorTestInventory = `{"schemaVersion":2,"entries":[
  {"symbol":"main_init","category":"core-init"},
  {"symbol":"app_shutdown","category":"prop-subscribe"},
  {"symbol":"shutdown_eject","category":"prop-subscribe"},
  {"symbol":"arch_exit","category":"core-init"},
  {"symbol":"hot_fn","category":"prop-subscribe"},
  {"symbol":"not_bound","category":"prop-subscribe"},
  {"symbol":"other","category":"plugin"}
]}`

func collectorTestPlan(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(root, "support", "devtools", "gdb", "inventory.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(collectorTestInventory), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestGDBCollectorInventoryAndLaunchCommand(t *testing.T) {
	root := t.TempDir()
	inventory := collectorTestPlan(t, root)
	plan, err := collectorLoadPlan(inventory, "prop-subscribe")
	if err != nil || len(plan.Probes) != 6 {
		t.Fatalf("category plus mandatory probes were not selected: %#v, %v", plan, err)
	}
	if _, err := collectorLoadPlan(inventory, "missing-category"); err == nil {
		t.Fatal("unknown category accepted")
	}
	if _, err := collectorCommand(filepath.Join(root, "absent-gdb"), root, filepath.Join(root, "miss"), "session-test", []string{"/usr/bin/true"}, ""); err == nil || !strings.Contains(err.Error(), "Python-enabled GDB") {
		t.Fatalf("missing debugger is not actionable: %v", err)
	}
	fake := filepath.Join(root, "fake gdb")
	script := `#!/bin/sh
set -eu
test "$MDEV_GDB_SESSION" = session-test
test "$(stat -c %a "$MDEV_GDB_STATE")" = 700
test -f "$MDEV_GDB_STATE/collector.py"
test -f "$MDEV_GDB_STATE/wedge.py"
test -f "$MDEV_GDB_STATE/collector.json"
test -z "${PYTHONPATH:-}"
test -z "${DEBUGINFOD_URLS:-}"
launch=0
finish=0
for a in "$@"; do
  case "$a" in
    mdev-collector-start) test "$launch" = 0; launch=1 ;;
    mdev-wedge-loop) test "$launch" = 1; launch=2 ;;
    mdev-collector-final) test "$launch" = 2; finish=1 ;;
    --args) test "$finish" = 1; launch=3 ;;
    "path with spaces") test "$launch" = 3; launch=4 ;;
    --pid|-p) exit 8 ;;
  esac
done
test "$launch" = 4
printf 'owned-argv-ok'
`
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PYTHONPATH", "do-not-inherit")
	t.Setenv("DEBUGINFOD_URLS", "https://should-not-contact.invalid")
	dir := filepath.Join(root, "private state")
	cmd, err := collectorCommand(fake, root, dir, "session-test", []string{"/usr/bin/true", "path with spaces"}, "prop-subscribe")
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "owned-argv-ok" {
		t.Fatalf("launch command behavior: %v: %s", err, out)
	}
	if _, err := collectorCommand(fake, root, dir, "session-test", []string{"/usr/bin/true"}, ""); err == nil {
		t.Fatal("stale capture directory accepted")
	}
}

func TestGDBCollectorReadinessRejectsForeignTracerAndReusedPID(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	owned := exec.CommandContext(ctx, "sleep", "5")
	if err := owned.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = owned.Process.Kill(); _ = owned.Wait() })
	id := collectorIdentity{
		Protocol: collectorProtocol, SessionID: "matching-name",
		GDBPID: os.Getpid(), InferiorPID: owned.Process.Pid,
	}
	id.GDBStart, _ = strconv.ParseUint(namedProcessStart(id.GDBPID), 10, 64)
	id.InferiorStart, _ = strconv.ParseUint(namedProcessStart(id.InferiorPID), 10, 64)
	write := func() {
		t.Helper()
		data, _ := json.Marshal(id)
		if err := os.WriteFile(filepath.Join(dir, "ready.json"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if _, err := collectorReady(ctx, dir, id.SessionID, id.GDBPID); err == nil || !strings.Contains(err.Error(), "traced") {
		t.Fatalf("non-traced owned child accepted: %v", err)
	}
	if _, err := collectorReady(ctx, dir, "different-session", id.GDBPID); err == nil || !strings.Contains(err.Error(), "identity") {
		t.Fatalf("mismatched launch identity accepted: %v", err)
	}
	id.InferiorStart++
	write()
	if _, err := collectorReady(ctx, dir, id.SessionID, id.GDBPID); err == nil || !strings.Contains(err.Error(), "reused or exited") {
		t.Fatalf("stale inferior start accepted: %v", err)
	}
}

func TestGDBCollectorBridgeEventsAndMandatoryRateLimit(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable (optional embedded-GDB backend)")
	}
	dir := t.TempDir()
	inventory := collectorTestPlan(t, dir)
	plan, err := collectorLoadPlan(inventory, "prop-subscribe")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := json.Marshal(plan)
	write("collector.json", data)
	write("collector.py", gdbCollectorBridge)
	write("fixture.py", []byte(collectorFakeGDB))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := exec.CommandContext(ctx, python, "-I", "fixture.py")
	p.Dir = dir
	p.Env = append(os.Environ(), "MDEV_GDB_STATE="+dir, "MDEV_GDB_SESSION=test-session")
	if out, err := p.CombinedOutput(); err != nil {
		t.Fatalf("collector bridge failed on controlled GDB API: %v: %s", err, out)
	}
	log, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	var installed, started, limited, end, fired bool
	for i, line := range lines {
		var e struct {
			Seq         int      `json:"seq"`
			MonotonicNS int64    `json:"monotonicNs"`
			Kind        string   `json:"event"`
			Symbol      string   `json:"symbol"`
			SessionID   string   `json:"sessionId"`
			Unbound     []string `json:"unbound"`
			Missing     []string `json:"mandatoryMissing"`
			ExitCode    *int     `json:"exitCode"`
			Signal      *string  `json:"signal"`
			Thread      struct {
				OSTID int `json:"osTid"`
			} `json:"thread"`
			Eject struct {
				State string `json:"state"`
			} `json:"emergencyEject"`
			Stack     []any          `json:"stack"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil || e.Seq != i+1 || e.MonotonicNS == 0 || e.SessionID != "test-session" {
			t.Fatalf("invalid event %d: %s (%v)", i, line, err)
		}
		switch e.Kind {
		case "collector-installed":
			installed = len(e.Unbound) == 1 && e.Unbound[0] == "not_bound" && len(e.Missing) == 0
		case "inferior-started":
			started = installed
		case "enter":
			if !started || e.Thread.OSTID == 0 || len(e.Stack) != 6 || len(e.Arguments) != 6 {
				t.Fatalf("missing bounded probe data or ran before bootstrap: %s", line)
			}
			if e.Symbol == "arch_exit" && e.Eject.State == "fired" {
				fired = true
			}
		case "rate-limited":
			if limited {
				t.Fatal("duplicated rate-limit summary")
			}
			limited = true
		case "inferior-exited":
			end = e.ExitCode != nil && *e.ExitCode == 7 && e.Signal == nil
		case "collector-final":
			if !end || e.Eject.State != "fired" {
				t.Fatalf("exit or emergency-eject data missing: %s", line)
			}
		}
	}
	if !installed || !started || !limited || !end || !fired {
		t.Fatalf("incomplete capture: installed=%t started=%t limit=%t exit=%t fired=%t", installed, started, limited, end, fired)
	}
}

func TestGDBCollectorBridgeKillsStoppedInferiorWithoutAck(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable (optional embedded-GDB backend)")
	}
	dir := t.TempDir()
	plan, err := collectorLoadPlan(collectorTestPlan(t, dir), "prop-subscribe")
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(plan)
	lspTestFile(t, filepath.Join(dir, "collector.json"), string(data), 0600)
	lspTestFile(t, filepath.Join(dir, "collector.py"), string(gdbCollectorBridge), 0600)
	lspTestFile(t, filepath.Join(dir, "fixture.py"), collectorFakeGDB, 0600)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "fixture.py")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MDEV_GDB_STATE="+dir, "MDEV_GDB_SESSION=test-session", "MDEV_FIXTURE_NO_ACK=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("collector did not safely close a failed startup: %v: %s", err, out)
	}
	b, err := os.ReadFile(filepath.Join(dir, "events.jsonl"))
	if err != nil || !strings.Contains(string(b), `"event":"inferior-exited"`) ||
		!strings.Contains(string(b), `"event":"collector-final"`) ||
		!strings.Contains(string(b), "never continued from startup") ||
		strings.Contains(string(b), `"event":"enter"`) {
		t.Fatalf("missing honest failed-start evidence or inferior ran unacknowledged: %s (%v)", b, err)
	}
}

const collectorFakeGDB = `
import json, os, sys, threading, time, types
gdb = types.ModuleType("gdb")
sys.modules["gdb"] = gdb
breaks = {}
commands = {}
gdb.COMMAND_RUNNING = gdb.COMMAND_DATA = 0
gdb.TYPE_CODE_INT = 1
gdb.TYPE_CODE_BOOL = 2
gdb.TYPE_CODE_ENUM = 3
gdb.TYPE_CODE_PTR = 4
gdb.GdbError = ValueError
no_ack = os.getenv("MDEV_FIXTURE_NO_ACK") == "1"
class Breakpoint:
    def __init__(self, s, internal=False):
        assert internal
        self.locations = [] if s == "not_bound" else [1]
        self.enabled = True
        breaks[s] = self
    def delete(self):
        self.enabled = False
class Command:
    def __init__(self, name, kind):
        commands[name] = self
class Hook:
    def __init__(self): self.handlers = []
    def connect(self, fn): self.handlers.append(fn)
    def fire(self, event):
        for handler in self.handlers: handler(event)
gdb.Breakpoint = Breakpoint
gdb.Command = Command
gdb.events = types.SimpleNamespace(exited=Hook(), stop=Hook(), new_thread=Hook(), thread_exited=Hook())
thread = types.SimpleNamespace(global_num=1, name="fixture", ptid=(os.getpid(), 2, 0))
gdb.selected_thread = lambda: thread
gdb.selected_inferior = lambda: types.SimpleNamespace(pid=os.getpid())
class Val:
    is_optimized_out = False
    type = types.SimpleNamespace(strip_typedefs=lambda: types.SimpleNamespace(code=1))
    def __int__(self): return 17
class Block:
    function = "fn"
    def __iter__(self):
        return iter(types.SimpleNamespace(is_argument=True, name="arg%d" % i) for i in range(50))
class Frame:
    def name(self): return "fake_frame"
    def find_sal(self): return types.SimpleNamespace(symtab=types.SimpleNamespace(filename="fixture.c"), line=9)
    def pc(self): return 1
    def older(self): return self
    def block(self): return Block()
    def read_var(self, sym): return Val()
gdb.newest_frame = lambda: Frame()
def hit(name):
    assert breaks[name].enabled, name
    assert breaks[name].stop() is False, "probe stopped the inferior"
def execute(cmd):
    if cmd == "starti":
        with open("events.jsonl") as f:
            assert json.loads(f.readline())["event"] == "collector-installed"
        assert not os.path.exists("ready.json")
    elif cmd == "continue":
        with open("ready-ack.json") as f:
            assert json.load(f)["sessionId"] == "test-session", "continued before matching host acknowledgment"
        hit("main_init")
        for i in range(65):
            hit("hot_fn")
        assert not breaks["hot_fn"].enabled
        hit("app_shutdown")
        hit("shutdown_eject")
        thread.ptid = (os.getpid(), 3, 0)
        hit("arch_exit")
        assert gdb._mdev_eject_snapshot()["state"] == "armed"
        thread.ptid = (os.getpid(), 2, 0)
        hit("arch_exit")
        gdb.events.exited.fire(types.SimpleNamespace(exit_code=7))
    elif cmd == "kill":
        assert no_ack, "normal scenario was killed"
        gdb.events.exited.fire(types.SimpleNamespace(exit_code=None))
    else:
        raise ValueError(cmd)
gdb.execute = execute
with open("collector.py", "rb") as f:
    exec(compile(f.read(), "mdev-gdb-collector", "exec"), {"__name__": "mdev_gdb_collector"})
def host_ack():
    deadline = time.monotonic() + 1
    while not os.path.exists("ready.json") and time.monotonic() < deadline:
        time.sleep(0.005)
    with open("ready.json") as f:
        ready = json.load(f)
    # Mismatched data must not let the inferior continue.
    fd = os.open("ready-ack.json", os.O_CREAT|os.O_WRONLY, 0o600)
    with os.fdopen(fd,"w") as f:
        json.dump(dict(ready, sessionId="other-session"), f)
    time.sleep(0.08)
    with open("events.jsonl") as f:
        assert not any(json.loads(line)["event"] == "enter" for line in f)
    fd = os.open("host.ack", os.O_CREAT|os.O_WRONLY, 0o600)
    with os.fdopen(fd,"w") as f:
        json.dump(ready, f)
    os.rename("host.ack", "ready-ack.json")
start = commands["mdev-collector-start"].invoke
if no_ack:
    cls = start.__func__.__globals__["_Collector"]
    wait = cls.wait_ack
    cls.wait_ack = lambda self, ready: wait(self, ready, 0.08)
    try:
        start("", False)
    except gdb.GdbError as exc:
        assert "no verified host acknowledgment" in str(exc), repr(exc)
    else:
        raise AssertionError("startup completed without a host acknowledgment")
else:
    h = threading.Thread(target=host_ack)
    h.start()
    start("", False)
    h.join()
    commands["mdev-collector-final"].invoke("", False)
`
