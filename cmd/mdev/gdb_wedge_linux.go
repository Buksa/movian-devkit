//go:build linux

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	gdbWedgeProtocol = "mdev-wedge-v1"
	gdbWedgeTime     = 8 * time.Second
	gdbWedgeMaxDump  = 2 << 20
)

var gdbWedgeFrame = regexp.MustCompile(`(?m)^#[0-9]+[ \t]`)
var gdbWedgeThread = regexp.MustCompile(`(?m)^Thread [0-9]+`)
var gdbWedgeNonce = regexp.MustCompile(`^[0-9a-f]{32}$`)

type gdbWedgeRequest struct {
	Protocol      string `json:"protocol"`
	SessionID     string `json:"session_id"`
	RequestID     string `json:"request_id"`
	GDBPID        int    `json:"gdb_pid"`
	GDBStart      string `json:"gdb_start"`
	InferiorPID   int    `json:"inferior_pid"`
	InferiorStart string `json:"inferior_start"`
	SenderPID     int    `json:"sender_pid"`
	SenderStart   string `json:"sender_start"`
	DumpName      string `json:"dump_name"`
	CreatedNS     int64  `json:"created_ns"`
	ExpiresNS     int64  `json:"expires_ns"`
}

type gdbWedgeReply struct {
	gdbWedgeRequest
	Status   string `json:"status"`
	Detail   string `json:"detail"`
	Frames   int    `json:"frame_count"`
	Threads  int    `json:"thread_count"`
	Released bool   `json:"released"`
}

type gdbWedgeOps struct {
	identity func(int) (string, int)
	pin      func(int) (func() error, func(), error)
	run      func(context.Context, string, int, string) ([]byte, error)
	poll     time.Duration
}

func gdbWedgeIdentity(pid int) (string, int) {
	if pid <= 1 {
		return "", -1
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", -1
	}
	end := bytes.LastIndexByte(b, ')')
	if end < 0 {
		return "", -1
	}
	values := strings.Fields(string(b[end+1:]))
	if len(values) <= 19 || values[0] == "Z" || values[0] == "X" {
		return "", -1
	}
	start := values[19]
	b, err = os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return start, -1
	}
	for _, line := range strings.Split(string(b), "\n") {
		if n, ok := strings.CutPrefix(line, "TracerPid:"); ok {
			if id, err := strconv.Atoi(strings.TrimSpace(n)); err == nil && namedProcessStart(pid) == start {
				return start, id
			}
		}
	}
	return "", -1
}

func gdbWedgeObserve(t gdbWedgeTarget) (alive, traced bool) {
	return gdbWedgeObserveWith(gdbWedgeIdentity, t)
}
func gdbWedgeObserveWith(identity func(int) (string, int), t gdbWedgeTarget) (bool, bool) {
	birth, tracer := identity(t.PID)
	return birth != "" && birth == t.Start, birth != "" && birth == t.Start && tracer > 0
}

func gdbWedgeCapture(ctx context.Context, stateDir, bundleDir string, t gdbWedgeTarget) gdbWedgeResult {
	return gdbWedgeCaptureWith(ctx, stateDir, bundleDir, t, gdbWedgeOps{gdbWedgeIdentity, gdbWedgePin, gdbWedgeRun, 30 * time.Millisecond})
}

func gdbWedgeCaptureWith(ctx context.Context, stateDir, bundleDir string, t gdbWedgeTarget, ops gdbWedgeOps) (r gdbWedgeResult) {
	r = gdbWedgeResult{PID: t.PID, Status: "error", Source: "reactive-gdb"}
	if t.Collector {
		r.Source = "launch-attached-gdb"
	}
	var body []byte
	if dir, err := gdbWedgePrivateDir(bundleDir); err != nil {
		r.Detail = "cannot retain capture outside a private artifact directory: " + err.Error()
		return
	} else {
		bundleDir = dir
	}
	defer func() {
		r.TargetAlive, r.StillTraced = gdbWedgeObserveWith(ops.identity, t)
		name := filepath.Join(bundleDir, "thread-dump.txt")
		header := fmt.Sprintf("capture-status: %s\ncapture-source: %s\npid: %d\nframe-count: %d\nthread-count: %d\ndetail: %s\n", r.Status, r.Source, r.PID, r.FrameCount, r.ThreadCount, r.Detail)
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
		if err == nil {
			_, err = f.WriteString(header)
			if err == nil && len(body) > 0 {
				_, err = f.Write(append([]byte("\ngdb-output:\n"), body...))
			}
			err = errors.Join(err, f.Close())
		}
		if err == nil {
			r.DumpPath = name
		} else {
			r.Status = "error"
			r.Detail += "; retain debugger artifact: " + err.Error()
		}
	}()
	if t.Verify == nil || t.PID <= 1 || t.Start == "" {
		r.Status, r.Detail = "unwitnessed", "missing private mdev launch witness; debugger not invoked"
		return
	}
	ctx, cancel := context.WithTimeout(ctx, gdbWedgeTime)
	defer cancel()
	revalidate := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := t.Verify(); err != nil {
			return fmt.Errorf("cannot revalidate launch ownership: %w", err)
		}
		birth, tracer := ops.identity(t.PID)
		switch {
		case birth == "":
			return errors.New("owned inferior exited or identity unavailable")
		case birth != t.Start:
			return errors.New("owned inferior PID reused")
		case t.Collector:
			if !gdbWedgeNonce.MatchString(t.SessionID) || t.GDBPID <= 1 || t.GDBStart == "" {
				return errors.New("collector lacks valid session or launch GDB identity")
			}
			gdbBirth, _ := ops.identity(t.GDBPID)
			if gdbBirth != t.GDBStart || tracer != t.GDBPID {
				return errors.New("collector GDB identity or tracer relation is stale")
			}
		case tracer != 0:
			return errors.New("cannot prove inferior is untraced; reactive debugger not invoked")
		}
		return nil
	}
	if err := revalidate(); err != nil {
		r.Detail = err.Error()
		return
	}
	if t.Collector {
		body, r.Status, r.Detail, r.FrameCount, r.ThreadCount, r.Released = gdbWedgeAttached(ctx, stateDir, t, ops, revalidate)
		return
	}
	path := t.Debugger
	if path == "" {
		path = "gdb"
	}
	path, err := exec.LookPath(path)
	if err != nil {
		r.Status, r.Detail = "missing-gdb", "GDB not found; install Python-enabled GDB or configure its executable: "+err.Error()
		return
	}
	if err := revalidate(); err != nil {
		r.Detail = err.Error()
		return
	}
	body, err = ops.run(ctx, path, t.PID, t.Start)
	r.FrameCount = len(gdbWedgeFrame.FindAll(body, -1))
	r.ThreadCount = len(gdbWedgeThread.FindAll(body, -1))
	after, tracer := ops.identity(t.PID)
	r.Released = tracer == 0 || after == ""
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		r.Status, r.Detail = "timeout", "reactive GDB exceeded the capture deadline"
	case ctx.Err() != nil:
		r.Status, r.Detail = "cancelled", ctx.Err().Error()
	case err != nil:
		r.Detail = "reactive GDB failed (see retained output for ptrace or debugger errors): " + err.Error()
	case after != t.Start:
		r.Detail = "inferior exited or changed identity during debugger capture"
	case tracer != 0:
		r.Detail = "reactive debugger release not proved"
	case r.FrameCount == 0:
		r.Status, r.Detail = "no-frames", "reactive GDB returned zero stack frames"
	default:
		r.Status, r.Detail = "success", "bounded reactive debugger snapshot"
	}
	return
}

func gdbWedgePrivateDir(path string) (string, error) {
	if path == "" {
		return "", errors.New("private directory not supplied")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	canon, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	if canon != abs {
		return "", errors.New("symlinked directory is not a private capture path")
	}
	st, err := os.Lstat(canon)
	if err != nil {
		return "", err
	}
	u, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || st.Mode().Perm()&0077 != 0 || !ok || int(u.Uid) != os.Geteuid() {
		return "", errors.New("capture directory must be a private directory owned by this user")
	}
	return canon, nil
}

func gdbWedgeRead(path string, max int64) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	u, ok := st.Sys().(*syscall.Stat_t)
	if !st.Mode().IsRegular() || st.Size() > max || st.Mode().Perm()&0077 != 0 || !ok || int(u.Uid) != os.Geteuid() {
		return nil, errors.New("unconfined, non-private or oversized debugger output")
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if int64(len(b)) > max {
		return nil, errors.New("oversized debugger output")
	}
	return b, err
}

func gdbWedgeAttached(ctx context.Context, stateDir string, t gdbWedgeTarget, ops gdbWedgeOps, revalidate func() error) ([]byte, string, string, int, int, bool) {
	fail := func(err error) ([]byte, string, string, int, int, bool) {
		return nil, "error", err.Error(), 0, 0, false
	}
	dir, err := gdbWedgePrivateDir(stateDir)
	if err != nil {
		return fail(err)
	}
	lockname := filepath.Join(dir, "wedge.lock")
	fd, err := syscall.Open(lockname, syscall.O_RDWR|syscall.O_CREAT|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return fail(err)
	}
	defer syscall.Close(fd)
	if err = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fail(errors.New("collector already has a capture in progress"))
	}
	signal, unpin, err := ops.pin(t.PID)
	if err != nil {
		return fail(fmt.Errorf("could not pin owned inferior; requires supported Linux pidfd: %w", err))
	}
	defer unpin()
	if err = revalidate(); err != nil {
		return fail(err)
	}
	var nonce [16]byte
	if _, err = rand.Read(nonce[:]); err != nil {
		return fail(err)
	}
	pid := os.Getpid()
	start, _ := ops.identity(pid)
	deadline, _ := ctx.Deadline()
	req := gdbWedgeRequest{Protocol: gdbWedgeProtocol, SessionID: t.SessionID, RequestID: hex.EncodeToString(nonce[:]),
		GDBPID: t.GDBPID, GDBStart: t.GDBStart, InferiorPID: t.PID, InferiorStart: t.Start, SenderPID: pid, SenderStart: start,
		CreatedNS: time.Now().UnixNano(), ExpiresNS: deadline.UnixNano()}
	req.DumpName = "wedge-" + req.RequestID + ".txt"
	if start == "" {
		return fail(errors.New("capture sender birth proof unavailable"))
	}
	request := filepath.Join(dir, "wedge-request.json")
	response := filepath.Join(dir, "wedge-response.json")
	// A sent request remains the bridge's witness for a late SIGSTOP.
	// Never let another caller overwrite it before the bridge releases it.
	if previous, readErr := gdbWedgeRead(request, 8192); readErr == nil {
		var old gdbWedgeRequest
		var ack gdbWedgeReply
		ackBytes, ackErr := gdbWedgeRead(response, 16<<10)
		if json.Unmarshal(previous, &old) != nil || ackErr != nil ||
			json.Unmarshal(ackBytes, &ack) != nil || ack.gdbWedgeRequest != old || !ack.Released {
			return fail(errors.New("collector still has an unreleased stop request"))
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return fail(fmt.Errorf("previous collector request: %w", readErr))
	}
	dump := filepath.Join(dir, req.DumpName)
	defer os.Remove(dump)
	f, err := os.CreateTemp(dir, "request-*.tmp")
	if err != nil {
		return fail(err)
	}
	defer os.Remove(f.Name())
	err = errors.Join(json.NewEncoder(f).Encode(req), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), request)
	}
	if err != nil {
		return fail(err)
	}
	retainRequest := false
	defer func() {
		if !retainRequest {
			_ = os.Remove(request)
		}
	}()
	if err = revalidate(); err != nil {
		return fail(err)
	}
	if err = signal(); err != nil {
		return fail(fmt.Errorf("could not request diagnostic stop: %w", err))
	}
	retainRequest = true
	tick := time.NewTicker(ops.poll)
	defer tick.Stop()
	for {
		b, err := gdbWedgeRead(response, 16<<10)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return fail(fmt.Errorf("collector response: %w", err))
		}
		var reply gdbWedgeReply
		if err == nil && json.Unmarshal(b, &reply) == nil && reply.gdbWedgeRequest == req {
			if reply.Released {
				retainRequest = false
			}
			// A matched response only describes a snapshot if produced strictly
			// within this request's deadline, by the still-witnessed session.
			if ctx.Err() != nil {
				return nil, "timeout", "collector response arrived after deadline", 0, 0, false
			}
			if reply.Status != "success" && reply.Status != "error" && reply.Status != "no-frames" || reply.Frames < 0 || reply.Frames > 64*24 || reply.Threads < 0 || reply.Threads > 64 {
				return fail(errors.New("malformed matched collector response"))
			}
			data, readErr := gdbWedgeRead(dump, gdbWedgeMaxDump)
			frames := len(gdbWedgeFrame.FindAll(data, -1))
			threads := len(gdbWedgeThread.FindAll(data, -1))
			if identityErr := revalidate(); identityErr != nil {
				// The matched response and confined dump remain useful evidence,
				// but cannot certify a still-owned debugger after an exit.
				return data, "error", identityErr.Error(), frames, threads, reply.Released
			}
			if reply.Status == "error" {
				detail := reply.Detail
				if readErr != nil {
					detail += "; dump unavailable: " + readErr.Error()
				}
				return data, "error", detail, frames, threads, reply.Released
			}
			if !reply.Released {
				return data, "error", "collector did not confirm release", frames, threads, false
			}
			if readErr != nil {
				return nil, "error", "matched response without a confined dump: " + readErr.Error(), 0, 0, true
			}
			if frames == 0 {
				return data, "no-frames", "collector captured zero stack frames", 0, threads, true
			}
			if reply.Status == "no-frames" {
				return data, "error", "collector no-frame status contradicts dump", frames, threads, true
			}
			if frames != reply.Frames || threads != reply.Threads {
				return data, "error", "collector counts do not match retained dump", frames, threads, true
			}
			return data, "success", reply.Detail, frames, threads, true
		}
		if err = revalidate(); err != nil && ctx.Err() == nil {
			return fail(err)
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, "timeout", "no matched collector response before deadline; no reactive attach attempted", 0, 0, false
			}
			return nil, "cancelled", ctx.Err().Error(), 0, 0, false
		case <-tick.C:
		}
	}
}

func gdbWedgePin(pid int) (func() error, func(), error) {
	send, closeFD, err := gdbPinOwnedPID(pid)
	if err != nil {
		return nil, nil, err
	}
	return func() error { return send(syscall.SIGSTOP) }, closeFD, nil
}

func gdbPinOwnedPID(pid int) (func(syscall.Signal) error, func(), error) {
	// Linux pidfd system calls are assigned consecutively in the generic,
	// x86, and PowerPC tables; MIPS uses ABI-specific base offsets.
	var open, send uintptr = 434, 424
	switch runtime.GOARCH {
	case "mips", "mipsle":
		open += 4000
		send += 4000
	case "mips64", "mips64le":
		open += 5000
		send += 5000
	}
	fd, _, errno := syscall.Syscall(open, uintptr(pid), 0, 0)
	if errno != 0 {
		return nil, nil, errno
	}
	return func(sig syscall.Signal) error {
		_, _, e := syscall.Syscall6(send, fd, uintptr(sig), 0, 0, 0, 0)
		if e != 0 {
			return e
		}
		return nil
	}, func() { _ = syscall.Close(int(fd)) }, nil
}

type gdbWedgeBuffer struct{ bytes.Buffer }

func (b *gdbWedgeBuffer) Write(p []byte) (int, error) {
	if len(p)+b.Len() > gdbWedgeMaxDump {
		left := gdbWedgeMaxDump - b.Len()
		_, _ = b.Buffer.Write(p[:left])
		return left, errors.New("debugger output exceeded 2 MiB")
	}
	return b.Buffer.Write(p)
}

//go:embed gdb_reactive_bridge.py
var gdbReactiveBridge string

func gdbWedgeRun(ctx context.Context, path string, pid int, start string) ([]byte, error) {
	if _, err := strconv.ParseUint(start, 10, 64); err != nil {
		return nil, errors.New("invalid inferior birth identity")
	}
	// Repeat PID birth and tracer verification in GDB directly before its
	// attach, not just before starting GDB (which can load slowly).
	code := fmt.Sprintf("import gdb\np=%d\nexpected=%q\n", pid, start) + gdbReactiveBridge
	cmd := exec.CommandContext(ctx, path, "--nx", "-q", "-batch", "-iex", "set auto-load off",
		"-ex", "set confirm off", "-ex", "set print frame-arguments none", "-ex", "python exec("+strconv.Quote(code)+")")
	cmd.Env = append(os.Environ(), "LC_ALL=C", "DEBUGINFOD_URLS=")
	cmd.WaitDelay = 200 * time.Millisecond
	var output gdbWedgeBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	err := cmd.Run()
	return output.Bytes(), err
}
