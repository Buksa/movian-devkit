//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const fakeCollectorPython = `
import json, os, signal, sys, time
root = os.environ["MDEV_COLLECTOR_FIXTURE"]
mode = os.environ["MDEV_COLLECTOR_CASE"]
state = os.environ["MDEV_GDB_STATE"]
nonce = os.environ["MDEV_GDB_SESSION"]
def put(path, obj):
    temp = path + ".tmp"
    fd = os.open(temp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as out:
        json.dump(obj, out)
        out.write("\n")
    os.replace(temp,path)
def birth(pid):
    with open("/proc/%d/stat"%pid) as f:
        return int(f.read().rsplit(")",1)[1].split()[19])
def mark(name, data):
    put(root + "/" + name, data)
args = sys.argv[sys.argv.index("--args")+1:]
r, w = os.pipe()
pid = os.fork()
if pid == 0:
    os.close(w)
    if os.read(r,1) != b"x":
        os._exit(77)
    os.close(r)
    os.execve(args[0], args, dict(os.environ))
os.close(r)
reported = int(os.environ["MDEV_COLLECTOR_FOREIGN_PID"]) if mode=="foreign" else pid
mark("actual",{"pid":pid,"birth":birth(pid),"tracer":os.getpid()})
put(state+"/events.jsonl",{"seq":1,"sessionId":nonce,"event":"collector-installed","armed":["main_init","app_shutdown","shutdown_eject","arch_exit"],"mandatoryMissing":[]})
put(state+"/ready.json",{"protocol":"movian-devkit-gdb-collector-v1","sessionId":nonce,"gdbPid":os.getpid(),"gdbStart":birth(os.getpid()),"inferiorPid":reported,"inferiorStart":birth(reported)})
ack = state+"/ready-ack.json"
end = time.monotonic()+1.5
while not os.path.exists(ack) and time.monotonic()<end:
    time.sleep(.01)
if not os.path.exists(ack):
    os.close(w)
    os.waitpid(pid,0)
    sys.exit(2)
mark("acknowledged",pid)
os.write(w,b"x")
os.close(w)
while True:
    got, status = os.waitpid(pid,os.WNOHANG)
    if got:
        mark("inferiorExit",status)
        sys.exit(0)
    if mode == "gdb-exits" and os.path.exists(root+"/exitDebugger"):
        sys.exit(0)
    if mode == "before-signal" and os.path.exists(root+"/stopObserved"):
        os.kill(pid,signal.SIGKILL)
    time.sleep(.01)
`

func TestCollectorSupervisorProcess(t *testing.T) {
	if os.Getenv("MDEV_COLLECTOR_SUPERVISOR_FIXTURE") != "1" {
		return
	}
	root, mode := os.Getenv("MDEV_COLLECTOR_FIXTURE"), os.Getenv("MDEV_COLLECTOR_CASE")
	args := os.Args
	for len(args) != 0 && args[0] != "--" {
		args = args[1:]
	}
	if len(args) < 2 {
		os.Exit(98)
	}
	var pinned int
	ops := runtimeCollectorFixtureOps{
		start: func(pid int) string {
			birth := namedProcessStart(pid)
			if pid == pinned && mode == "after-pin" {
				return "1"
			}
			if pid == pinned && mode == "before-signal" {
				if _, err := os.Stat(filepath.Join(root, "reuse")); err == nil {
					_ = os.WriteFile(filepath.Join(root, "stopObserved"), nil, 0600)
					return "1"
				}
			}
			return birth
		},
		pin: func(pid int) (func(syscall.Signal) error, func(), error) {
			if mode == "pin-refused" {
				return nil, nil, syscall.EPERM
			}
			send, closeFD, err := gdbPinOwnedPID(pid)
			if err != nil {
				return nil, nil, err
			}
			pinned = pid
			return func(sig syscall.Signal) error {
				f, e := os.OpenFile(filepath.Join(root, "sent"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
				if e != nil {
					return e
				}
				_, e = fmt.Fprintf(f, "%d:%d\n", pid, sig)
				if e := errors.Join(e, f.Close()); e != nil {
					return e
				}
				return send(sig)
			}, closeFD, nil
		},
		ready: func(ctx context.Context, dir, nonce string, pid int) (collectorIdentity, error) {
			d, _ := ctx.Deadline()
			_ = os.WriteFile(filepath.Join(root, "budget"), []byte(time.Until(d).String()), 0600)
			for {
				data, err := os.ReadFile(filepath.Join(dir, "ready.json"))
				if err == nil {
					var id collectorIdentity
					if json.Unmarshal(data, &id) != nil || id.Protocol != collectorProtocol || id.SessionID != nonce || id.GDBPID != pid {
						return id, errors.New("invalid fake ready identity")
					}
					return id, collectorFixtureVerify(root, id)
				}
				if !os.IsNotExist(err) {
					return collectorIdentity{}, err
				}
				select {
				case <-ctx.Done():
					return collectorIdentity{}, ctx.Err()
				case <-time.After(10 * time.Millisecond):
				}
			}
		},
		ack: func(dir string, id collectorIdentity, _ ...bool) error {
			if err := collectorFixtureVerify(root, id); err != nil {
				return err
			}
			data, err := json.Marshal(id)
			if err != nil {
				return err
			}
			return runtimeNamedAtomic(dir, "ready-ack.json", data)
		},
	}
	ctx := context.WithValue(context.Background(), runtimeCollectorFixtureKey{}, ops)
	code := runRuntimeSessionWithReceipt(ctx, args[1:], io.Discard, os.Stderr, nil)
	_ = os.WriteFile(filepath.Join(root, "return"), []byte(strconv.Itoa(code)), 0600)
	os.Exit(code)
}

// The fake debugger supplies a deterministic tracer observation. Validate
// real parent and birth data independently; no host ptrace permission needed.
func collectorFixtureVerify(root string, id collectorIdentity) error {
	data, err := os.ReadFile(filepath.Join(root, "actual"))
	var observed struct {
		PID    int
		Birth  uint64
		Tracer int
	}
	if err != nil || json.Unmarshal(data, &observed) != nil ||
		observed.PID != id.InferiorPID || observed.Birth != id.InferiorStart || observed.Tracer != id.GDBPID ||
		namedProcessStart(id.GDBPID) != strconv.FormatUint(id.GDBStart, 10) ||
		namedProcessStart(id.InferiorPID) != strconv.FormatUint(id.InferiorStart, 10) {
		return errors.New("inferior is not the same owned child traced by launch-attached GDB")
	}
	stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", id.InferiorPID))
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if err != nil || len(fields) < 2 || fields[1] != strconv.Itoa(id.GDBPID) {
		return errors.New("fake debugger is not the inferior's actual parent")
	}
	return nil
}

func TestCollectorInferiorFixture(t *testing.T) {
	if os.Getenv("MDEV_COLLECTOR_INFERIOR_FIXTURE") != "1" {
		return
	}
	t.Setenv("MDEV_TEST_ATTACHED", "1")
	TestDev5NamedFixture(t)
}

func makeCollectorSupervisorFixture(t *testing.T, mode string) (context.Context, string, string, string) {
	t.Helper()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python unavailable for fake GDB process")
	}
	root, core := t.TempDir(), makeCore(t, "c")
	guardTestProcesses(t)
	collectorTestPlan(t, core)
	for _, dir := range []string{"res", "glwskins"} {
		if err := os.MkdirAll(filepath.Join(core, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("HOME", root)
	t.Setenv("MDEV_COLLECTOR_FIXTURE", root)
	t.Setenv("MDEV_COLLECTOR_CASE", mode)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	lspTestFile(t, filepath.Join(root, "gdb.py"), fakeCollectorPython, 0600)
	gdb := lspTestFile(t, filepath.Join(root, "gdb"), "#!/bin/sh\nexec "+strconv.Quote(python)+" -I "+strconv.Quote(filepath.Join(root, "gdb.py"))+" \"$@\"\n", 0700)
	binary := lspTestFile(t, filepath.Join(core, "build.debug", "movian"), "#!/bin/sh\nMDEV_COLLECTOR_INFERIOR_FIXTURE=1 exec "+strconv.Quote(self)+" -test.run=^TestCollectorInferiorFixture$ -- \"$@\"\n", 0700)
	other := exec.Command("sleep", "45")
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	t.Setenv("MDEV_COLLECTOR_FOREIGN_PID", strconv.Itoa(other.Process.Pid))
	t.Cleanup(func() {
		if err := other.Process.Signal(syscall.Signal(0)); err != nil {
			t.Errorf("unrelated fixture was signaled: %v", err)
		}
	})
	ops := runtimeCollectorFixtureOps{supervisor: func(path string, args []string) *exec.Cmd {
		cmd := exec.Command(path, append([]string{"-test.run=^TestCollectorSupervisorProcess$", "--"}, args...)...)
		cmd.Env = append(os.Environ(), "MDEV_COLLECTOR_SUPERVISOR_FIXTURE=1")
		return cmd
	}}
	ctx, cancel := context.WithTimeout(context.WithValue(context.Background(), runtimeCollectorFixtureKey{}, ops), 20*time.Second)
	t.Cleanup(cancel)
	return ctx, core, binary, gdb
}

func collectorSupervisorFixtureFile(t *testing.T, name string) []byte {
	t.Helper()
	root := os.Getenv("MDEV_COLLECTOR_FIXTURE")
	until := time.Now().Add(10 * time.Second)
	for {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err == nil && len(data) != 0 {
			return data
		}
		if time.Now().After(until) {
			t.Fatalf("missing fixture result %q", name)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A supervisor may create the exit-code file before writing its contents.
func TestCollectorSupervisorFixtureWaitsForNonEmptyResult(t *testing.T) {
	root := t.TempDir()
	t.Setenv("MDEV_COLLECTOR_FIXTURE", root)
	path := lspTestFile(t, filepath.Join(root, "return"), "", 0600)
	written := make(chan error, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		written <- os.WriteFile(path, []byte("0"), 0600)
	}()
	got := collectorSupervisorFixtureFile(t, "return")
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if string(got) != "0" {
		t.Fatalf("read incomplete exit-code file: %q", got)
	}
}

func TestCollectorSupervisorIntegration(t *testing.T) {
	for _, mode := range []string{"correct", "foreign", "after-pin", "before-signal", "pin-refused", "gdb-exits"} {
		t.Run(mode, func(t *testing.T) {
			ctx, core, binary, gdb := makeCollectorSupervisorFixture(t, mode)
			root := os.Getenv("MDEV_COLLECTOR_FIXTURE")
			var receipt runtimeNamedReceipt
			var out, errs bytes.Buffer
			args := []string{"run", "--name", "test", "--core", core, "--binary", binary, "--gdb-collector", "--gdb", gdb, "--no-preview-helper"}
			if mode == "correct" {
				args = append(args, "--ready-timeout", "25s")
			}
			rc := runRuntimeSessionWithReceipt(ctx, args, &out, &errs, &receipt)
			if receipt.Started {
				t.Cleanup(func() {
					stopCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					_ = runtimeStopControl(stopCtx, receipt.Control)
				})
			}
			d, e := time.ParseDuration(string(collectorSupervisorFixtureFile(t, "budget")))
			if e != nil || mode == "correct" && (d < 24*time.Second || d > 25*time.Second) || mode != "correct" && (d < 89*time.Second || d > 90*time.Second) {
				t.Fatalf("GDB readiness deadline = %v (%v), case %s", d, e, mode)
			}
			switch mode {
			case "foreign", "after-pin", "pin-refused":
				want := map[string]string{"foreign": "traced by launch-attached GDB", "after-pin": "identity changed after readiness", "pin-refused": "needs a working Linux pidfd"}[mode]
				if rc == 0 || receipt.Started || !strings.Contains(errs.String(), want) {
					t.Fatalf("bad identity or pin did not fail closed: rc=%d receipt=%+v diagnostic=%s", rc, receipt, errs.String())
				}
				for _, f := range []string{"sent", "acknowledged"} {
					if _, e := os.Stat(filepath.Join(root, f)); !os.IsNotExist(e) {
						t.Fatalf("rejected target reached %s: %v", f, e)
					}
				}
				return
			}
			if rc != 0 || !receipt.Ready || receipt.CollectorDir == "" || receipt.GDBPID <= 1 || receipt.GDBStart == "" || receipt.ProcStart == "" {
				t.Fatalf("launch receipt rc=%d %+v: %s / %s", rc, receipt, out.String(), errs.String())
			}
			assertCollectorRedacted(t, out.Bytes())
			out.Reset()
			if runRuntimeSessionWithReceipt(ctx, []string{"session", "--name", "test"}, &out, &errs, nil) != 0 {
				t.Fatal(errs.String())
			}
			assertCollectorRedacted(t, out.Bytes())
			switch mode {
			case "gdb-exits":
				lspTestFile(t, filepath.Join(root, "exitDebugger"), "", 0600)
				if got := string(collectorSupervisorFixtureFile(t, "return")); got != "1" {
					t.Fatalf("GDB exit with live inferior reported %q", got)
				}
				if got := string(collectorSupervisorFixtureFile(t, "sent")); strings.ReplaceAll(got, fmt.Sprintf("%d:%d\n", receipt.PID, syscall.SIGKILL), "") != "" {
					t.Fatalf("debugger exit signaled wrong process: %q", got)
				}
			case "before-signal":
				lspTestFile(t, filepath.Join(root, "reuse"), "", 0600)
				_ = runtimeStopControl(ctx, receipt.Control)
				collectorSupervisorFixtureFile(t, "return")
				if b, e := os.ReadFile(filepath.Join(root, "sent")); !os.IsNotExist(e) {
					t.Fatalf("signal dispatched to recycled PID: %s %v", b, e)
				}
			default:
				if err := runtimeStopControl(ctx, receipt.Control); err != nil {
					t.Fatal(err)
				}
				if got := string(collectorSupervisorFixtureFile(t, "sent")); !strings.HasPrefix(got, fmt.Sprintf("%d:%d\n", receipt.PID, syscall.SIGINT)) {
					t.Fatalf("expected exact owned SIGINT, got %q", got)
				}
			}
		})
	}
}

func assertCollectorRedacted(t *testing.T, data []byte) {
	t.Helper()
	var receipt map[string]json.RawMessage
	if err := json.Unmarshal(data, &receipt); err != nil {
		t.Fatalf("bad public receipt: %s", data)
	}
	for _, field := range []string{"gdb_pid", "gdb_start", "process_start", "collector_dir"} {
		if _, ok := receipt[field]; ok {
			t.Errorf("private %s in public receipt: %s", field, data)
		}
	}
}

func TestSmokeCollectorBundleUnderOutDir(t *testing.T) {
	ctx, core, binary, gdb := makeCollectorSupervisorFixture(t, "smoke")
	outDir := t.TempDir()
	captured := false
	capture := smokeGDBCapture(func(ctx context.Context, stateDir, dst string, target gdbWedgeTarget) gdbWedgeResult {
		if !target.Collector || target.Verify == nil || target.Verify() != nil || target.SessionID == "" || target.GDBPID <= 1 ||
			target.Start != namedProcessStart(target.PID) || target.GDBStart != namedProcessStart(target.GDBPID) {
			t.Fatalf("no witnessed collector in smoke: %+v", target)
		}
		if _, err := os.Stat(filepath.Join(stateDir, "ready-ack.json")); err != nil {
			t.Fatal(err)
		}
		p := lspTestFile(t, filepath.Join(dst, "thread-dump.txt"), "fixture_wedge", 0600)
		captured = true
		return gdbWedgeResult{Status: "success", Source: "launch-attached-gdb", DumpPath: p, FrameCount: 1}
	})
	ctx = context.WithValue(ctx, smokeCaptureFixtureKey{}, capture)
	lspTestFile(t, filepath.Join(core, "support/devtools/smokes/collector-fixture.json"),
		`{"name":"collector-fixture","describe":"controlled debugger fixture","needs":{"binary":"movian","plugin":null},"steps":[{"do":"sleep","seconds":0},{"do":"assert_log","must_match":"never emitted"}]}`, 0600)
	var stdout, stderr bytes.Buffer
	code, _ := runSmokeCommand(ctx, []string{"smoke", "run", "collector-fixture", "--name", "test", "--core", core, "--binary", binary, "--gdb-collector", "--gdb", gdb, "--out-dir", outDir}, &stdout, &stderr)
	entries, e := os.ReadDir(outDir)
	if code != 1 || e != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("no collector failure bundle under requested directory: rc=%d entries=%v (%v): %s", code, entries, e, stderr.String())
	}
	dir := filepath.Join(outDir, entries[0].Name())
	data, e := os.ReadFile(filepath.Join(dir, "thread-dump.txt"))
	if e != nil || !captured || !strings.Contains(string(data), "fixture_wedge") {
		t.Fatalf("collector did not capture through launch-attached debugger: %s %v (%s)", data, e, stderr.String())
	}
	s, e := runtimeNamedLookup("test")
	if e != nil || s.LeaseHeld {
		t.Fatalf("smoke failed to release owned collector lease: %+v %v", s, e)
	}
}
