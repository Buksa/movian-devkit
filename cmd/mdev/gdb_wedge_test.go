//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func gdbWedgeFixture(t *testing.T) (string, string, gdbWedgeTarget, gdbWedgeOps) {
	t.Helper()
	d, b := t.TempDir(), t.TempDir()
	for _, path := range []string{d, b} {
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	target := gdbWedgeTarget{PID: 100001, Start: "100", Collector: true, SessionID: strings.Repeat("4", 32),
		GDBPID: 100002, GDBStart: "101", Verify: func() error { return nil }}
	ops := gdbWedgeOps{
		identity: func(p int) (string, int) {
			switch p {
			case target.PID:
				return target.Start, target.GDBPID
			case target.GDBPID:
				return target.GDBStart, 0
			case os.Getpid():
				return "102", 0
			}
			return "", -1
		},
		poll: time.Millisecond,
	}
	return d, b, target, ops
}

func gdbWedgeReplyTo(t *testing.T, d string, fn func(*gdbWedgeReply), dump string, escape bool) string {
	t.Helper()
	path := filepath.Join(d, "wedge-request.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var req gdbWedgeRequest
	if err = json.Unmarshal(b, &req); err != nil {
		t.Fatal(err)
	}
	reply := gdbWedgeReply{req, "success", "one real frame", 1, 1, true}
	if fn != nil {
		fn(&reply)
	}
	if dump != "" {
		dumpPath := filepath.Join(d, req.DumpName)
		if escape {
			foreign := filepath.Join(t.TempDir(), "foreign")
			if err = os.WriteFile(foreign, []byte(dump), 0600); err != nil {
				t.Fatal(err)
			}
			if err = os.Symlink(foreign, dumpPath); err != nil {
				t.Fatal(err)
			}
		} else if err = os.WriteFile(dumpPath, []byte(dump), 0600); err != nil {
			t.Fatal(err)
		}
	}
	b, err = json.Marshal(reply)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(d, "wedge-response.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	return req.RequestID
}

func TestGDBWedgeCollectorMatchedRequest(t *testing.T) {
	dir, bundle, target, ops := gdbWedgeFixture(t)
	var id string
	signals := 0
	ops.pin = func(p int) (func() error, func(), error) {
		if p != target.PID {
			t.Fatal(p)
		}
		return func() error {
			signals++
			id = gdbWedgeReplyTo(t, dir, nil, "Thread 1\n#0 in glw_main\n", false)
			return nil
		}, func() {}, nil
	}
	ops.run = func(context.Context, string, int, string) ([]byte, error) {
		t.Fatal("collector used a reactive attach")
		return nil, nil
	}
	first := gdbWedgeCaptureWith(context.Background(), dir, bundle, target, ops)
	b, err := os.ReadFile(first.DumpPath)
	if first.Status != "success" || first.FrameCount != 1 || !first.Released || !first.TargetAlive || !first.StillTraced ||
		signals != 1 || err != nil || !strings.Contains(string(b), "glw_main") {
		t.Fatalf("%#v / %v / %s", first, err, b)
	}
	old := id
	fresh := t.TempDir()
	_ = os.Chmod(fresh, 0700)
	next := gdbWedgeCaptureWith(context.Background(), dir, fresh, target, ops)
	if next.Status != "success" || old == id || signals != 2 {
		t.Fatalf("repeated request: %#v id changed %t signals %d", next, old != id, signals)
	}
}

func TestGDBWedgeCollectorRejectsStaleIdentitiesAndPaths(t *testing.T) {
	for _, name := range []string{"foreign", "reused", "gdb-reused", "wrong-tracer", "bad-state-directory", "stale-response",
		"bad-reply-identity", "wrong-dump-name", "symlink-dump", "zero", "unreleased", "debugger-exited"} {
		t.Run(name, func(t *testing.T) {
			dir, bundle, target, ops := gdbWedgeFixture(t)
			initial := ops.identity
			signals := 0
			var msg string
			wantSignal := true
			var reply func(*gdbWedgeReply)
			dump := "Thread 1\n#0 in glw_main\n"
			escape := false
			switch name {
			case "foreign":
				target.Verify = func() error { return errors.New("witness replaced") }
				wantSignal = false
				msg = "ownership"
			case "reused":
				target.Start = "different"
				wantSignal = false
				msg = "PID reused"
			case "gdb-reused":
				target.GDBStart = "different"
				wantSignal = false
				msg = "tracer"
			case "wrong-tracer":
				ops.identity = func(p int) (string, int) {
					if p == target.PID {
						return target.Start, 2
					}
					return initial(p)
				}
				wantSignal = false
				msg = "tracer"
			case "bad-state-directory":
				dir = filepath.Join(dir, "missing")
				wantSignal = false
				msg = "no such file"
			case "stale-response":
				reply = func(r *gdbWedgeReply) { r.RequestID = strings.Repeat("1", 32) }
				msg = "no matched collector response"
			case "bad-reply-identity":
				reply = func(r *gdbWedgeReply) { r.GDBStart = "wrong" }
				msg = "no matched collector response"
			case "wrong-dump-name":
				reply = func(r *gdbWedgeReply) { r.DumpName = "../escape" }
				msg = "no matched collector response"
			case "symlink-dump":
				escape = true
				msg = "confined dump"
			case "zero":
				dump = "Thread 1\n"
				reply = func(r *gdbWedgeReply) { r.Frames = 0 }
				msg = "zero stack frames"
			case "unreleased":
				reply = func(r *gdbWedgeReply) { r.Released = false }
				msg = "did not confirm release"
			case "debugger-exited":
				ops.identity = func(p int) (string, int) {
					if p == target.GDBPID && signals > 0 {
						return "", -1
					}
					return initial(p)
				}
				msg = "tracer"
			}
			ops.pin = func(int) (func() error, func(), error) {
				return func() error {
					signals++
					gdbWedgeReplyTo(t, dir, reply, dump, escape)
					return nil
				}, func() {}, nil
			}
			ops.run = func(context.Context, string, int, string) ([]byte, error) {
				t.Fatal("collector tried reactive fallback")
				return nil, nil
			}
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
			defer cancel()
			got := gdbWedgeCaptureWith(ctx, dir, bundle, target, ops)
			if got.Status == "success" || (signals == 1) != wantSignal || !strings.Contains(got.Detail, msg) || got.DumpPath == "" {
				t.Fatalf("%#v signals=%d want msg %q", got, signals, msg)
			}
		})
	}
}

func TestGDBWedgeReactiveObservations(t *testing.T) {
	for _, name := range []string{"missing", "ptrace", "timeout", "no-frames", "exited", "success"} {
		t.Run(name, func(t *testing.T) {
			dir, bundle, target, ops := gdbWedgeFixture(t)
			target.Collector = false
			target.Debugger = "sh" // fixture run intercepts; never actually attaches
			runs := 0
			ops.identity = func(p int) (string, int) {
				if p == target.PID && !(name == "exited" && runs > 0) {
					return target.Start, 0
				}
				return "", -1
			}
			ops.pin = func(int) (func() error, func(), error) {
				t.Fatal("reactive capture sent SIGSTOP")
				return nil, nil, nil
			}
			if name == "missing" {
				target.Debugger = filepath.Join(dir, "missing")
			}
			ops.run = func(ctx context.Context, _ string, _ int, _ string) ([]byte, error) {
				runs++
				switch name {
				case "ptrace":
					return []byte("ptrace: Operation not permitted"), errors.New("gdb exited 1")
				case "timeout":
					<-ctx.Done()
					return nil, ctx.Err()
				case "no-frames":
					return []byte("No stack."), nil
				default:
					return []byte("Thread 1\n#0 in glw_main\n"), nil
				}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
			defer cancel()
			got := gdbWedgeCaptureWith(ctx, dir, bundle, target, ops)
			want := map[string]string{"missing": "missing-gdb", "ptrace": "error", "timeout": "timeout", "no-frames": "no-frames", "exited": "error", "success": "success"}[name]
			data, err := os.ReadFile(got.DumpPath)
			if got.Status != want || err != nil || (name == "ptrace" && !strings.Contains(string(data), "Operation not permitted")) ||
				(name == "exited" && got.TargetAlive) || (name == "missing" && runs != 0) {
				t.Fatalf("%#v runs=%d data=%s err=%v", got, runs, data, err)
			}
		})
	}
}

func TestGDBWedgeBridgePreservesSignals(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable; optional GDB bridge uses GDB's embedded Python")
	}
	dir := t.TempDir()
	bridge := filepath.Join(dir, "bridge.py")
	if err = os.WriteFile(bridge, gdbWedgeBridge, 0600); err != nil {
		t.Fatal(err)
	}
	code := `
import os, signal, sys, types
g = types.ModuleType('gdb')
class Hook:
    def connect(self, cb): self.cb = cb
g.events=types.SimpleNamespace(stop=Hook(), cont=Hook())
g.error=RuntimeError
g.COMMAND_DATA=0
g.Command=lambda *args:None
class Command:
    def __init__(self,*args):pass
g.Command=Command
state=types.SimpleNamespace(pid=123)
g.selected_inferior=lambda: state
commands=[]
def execute(cmd):
    commands.append(cmd)
    state.pid=0
g.execute=execute
sys.modules['gdb']=g
os.environ.update(MDEV_GDB_STATE='/fake',MDEV_GDB_SESSION='session')
namespace={}
exec(compile(open(sys.argv[1],'rb').read(),sys.argv[1],'exec'),namespace)
namespace['_request'] = lambda pid,sender: {'request_id':'fresh'} if sender == 10 and 'fresh' not in namespace['_processed'] else None
namespace['_dump'] = lambda req: {'released':False}
g.parse_and_eval=lambda expr: 10
controller=namespace['MdevWedgeLoop']()
for sig, expected in [('SIGSEGV','signal SIGSEGV'),('SIGABRT','signal SIGABRT'),('SIGSTOP','signal 0')]:
    state.pid=123
    g.events.stop.cb(types.SimpleNamespace(stop_signal=sig))
    controller.invoke('',False)
    assert commands[-1]==expected, commands
os.pidfd_open=lambda pid: 55
os.close=lambda fd:None
signal.pidfd_send_signal=lambda fd, sig:commands.append((fd,sig))
for sender in [10,99]:
    state.pid=123
    g.parse_and_eval=lambda expr: sender
    g.events.stop.cb(types.SimpleNamespace(stop_signal='SIGSTOP'))
    controller.invoke('',False)
    assert commands[-2:]==['detach',(55,signal.SIGSTOP)], commands
`
	cmd := exec.Command(python, "-c", code, bridge)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bridge: %v: %s", err, b)
	}
}

func TestGDBWedgeBridgeRejectsUnmatchedRequests(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python fixture unavailable")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	bridge := filepath.Join(dir, "bridge.py")
	if err = os.WriteFile(bridge, gdbWedgeBridge, 0600); err != nil {
		t.Fatal(err)
	}
	code := `
import json, os, sys, types, time
g = types.ModuleType('gdb')
class Hook:
    def connect(self, cb): pass
g.events=types.SimpleNamespace(stop=Hook(), cont=Hook())
g.error=RuntimeError
g.COMMAND_DATA=0
class Command:
    def __init__(self,*args):pass
g.Command=Command
sys.modules['gdb']=g
state=os.path.dirname(sys.argv[1])
os.environ.update(MDEV_GDB_STATE=state,MDEV_GDB_SESSION='exact-session')
n={}
exec(compile(open(sys.argv[1],'rb').read(),sys.argv[1],'exec'),n)
gpid=os.getpid()
pid,sender=gpid+1,gpid+2
starts={pid:('inferior-birth',gpid),gpid:('gdb-birth',0),sender:('sender-birth',0)}
n['_proc']=lambda p:starts[p]
rid='a'*32
path=os.path.join(state,'wedge-request.json')
now=time.time_ns()
req=dict(protocol='mdev-wedge-v1',session_id='exact-session',request_id=rid,gdb_pid=gpid,
         gdb_start='gdb-birth',inferior_pid=pid,inferior_start='inferior-birth',
         sender_pid=sender,sender_start='sender-birth',dump_name='wedge-'+rid+'.txt',
         created_ns=now,expires_ns=now+1000000000)
def write(req):
    fd=os.open(path,os.O_WRONLY|os.O_TRUNC|os.O_CREAT,0o600)
    with os.fdopen(fd,'w') as f:json.dump(req,f)
write(req)
assert n['_request'](pid,sender)==req
for key,value in dict(protocol='wrong',session_id='wrong',gdb_pid=gpid+9,
                      gdb_start='wrong',inferior_pid=pid+9,inferior_start='wrong',
                      sender_pid=sender+9,sender_start='wrong',request_id='x'*32,
                      dump_name='../escape',created_ns=now+2000000000,
                      expires_ns=now-1000000000).items():
    write(dict(req,**{key:value}))
    assert n['_request'](pid,sender) is None,key
write(req)
assert n['_request'](pid,sender+9) is None
starts[pid]=('inferior-birth',gpid+8)
assert n['_request'](pid,sender) is None
starts[pid]=('inferior-birth',gpid)
n['_processed'].add(rid)
assert n['_request'](pid,sender) is None
`
	cmd := exec.Command(python, "-c", code, bridge)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bridge protocol: %v: %s", err, b)
	}
}
