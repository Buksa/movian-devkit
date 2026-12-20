package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

type smokeDiagnosticTarget struct {
	stateDir, logPath string
	gdb               gdbWedgeTarget
	verify            func() error
}

type smokeGoroutineResult struct {
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
	DumpPath string `json:"dump_path,omitempty"`
}

type smokeFailureBundle struct {
	Dir         string               `json:"dir"`
	ExitCode    int                  `json:"exit_code"`
	Reason      string               `json:"reason,omitempty"`
	Steps       []smokeResult        `json:"steps"`
	RuntimeLog  string               `json:"runtime_log,omitempty"`
	State       map[string]any       `json:"state,omitempty"`
	Capture     gdbWedgeResult       `json:"capture"`
	Goroutines  smokeGoroutineResult `json:"goroutines"`
	Cleanup     string               `json:"cleanup"`
	OwnedByRun  bool                 `json:"owned_by_run"`
	FinalAlive  *bool                `json:"final_target_alive,omitempty"`
	FinalTraced *bool                `json:"final_still_traced,omitempty"`
}

type smokeGDBCapture func(context.Context, string, string, gdbWedgeTarget) gdbWedgeResult

func smokeCollectFailure(out io.Writer, t attachedTarget, target smokeDiagnosticTarget, owned bool, parent, log string, steps []smokeResult, reason string, capture smokeGDBCapture) *smokeFailureBundle {
	// Resolve the caller's existing output directory once: the capture
	// protocol then confines writes to the newly created private child.
	if parent != "" {
		path, err := filepath.Abs(parent)
		if err == nil {
			path, err = filepath.EvalSymlinks(path)
		}
		if err != nil {
			fmt.Fprintln(out, "mdev smoke: invalid failure bundle output directory:", err)
			return nil
		}
		parent = path
	}
	dir, err := os.MkdirTemp(parent, "mdev-smoke-failure-")
	if err != nil {
		fmt.Fprintln(out, "mdev smoke: could not create failure bundle:", err)
		return nil
	}
	b := &smokeFailureBundle{Dir: dir, Steps: steps, Reason: reason, OwnedByRun: owned,
		Capture: gdbWedgeResult{Status: "skipped", Detail: "not a witnessed local mdev session"}, Cleanup: "not owned by this smoke; left running"}
	// Merely selecting an existing session does not authorize sending
	// debugger signals to it, even if it already has a live collector.
	verified := false
	if target.verify != nil {
		if err := target.verify(); err != nil {
			b.Capture.Status, b.Capture.Detail = "identity-unavailable", err.Error()
			log = "" // a new session may now own the old log path
		} else {
			if log == "" {
				log = target.logPath
			}
			verified = true
			if !owned {
				b.Capture.Detail = "existing session left running; no debugger capture requested"
			}
		}
	}
	b.Goroutines = smokeCollectGoroutines(t, target, owned, verified, dir)
	if owned && verified {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		target.gdb.Verify = target.verify
		b.Capture = capture(ctx, target.stateDir, dir, target.gdb)
		cancel()
	}
	if log != "" {
		if err := smokeCopyTail(log, filepath.Join(dir, "runtime-tail.log")); err == nil {
			b.RuntimeLog = filepath.Join(dir, "runtime-tail.log")
		} else {
			b.State = map[string]any{"log_error": err.Error()}
		}
	}
	// Do not query any existing session on failure, even with a witness.
	// For a fresh owned session the pinned connection rechecks identity.
	if owned && verified && t.URL != "" && t.hasWitness() {
		if b.State == nil {
			b.State = make(map[string]any)
		}
		c := t.client()
		defer c.CloseIdleConnections()
		ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		defer cancel()
		if _, err := c.probe(ctx, t.Name, t.target); err != nil {
			b.State["witness_error"] = err.Error()
			return b
		}
		for _, path := range []string{"global/navigators/current/currentpage/model/type", "global/navigators/current/currentpage/model/loading", "global/glw/width"} {
			p, err := c.prop(ctx, t.URL, path)
			if err != nil {
				b.State[path] = map[string]string{"error": err.Error()}
			} else {
				b.State[path] = smokeValue(path, p)
			}
		}
	}
	return b
}

const (
	smokeGoroutineDumpPath   = "/api/debug/goroutines"
	smokeGoroutineLimit      = 1 << 20
	smokeGoroutineTimeout    = 1200 * time.Millisecond
	smokeGoroutineTruncation = "\n[mdev: goroutine dump truncated at the 1 MiB artifact limit]\n"
)

func smokeCollectGoroutines(t attachedTarget, target smokeDiagnosticTarget, owned, verified bool, dir string) smokeGoroutineResult {
	switch {
	case !owned:
		return smokeGoroutineResult{Status: "not-applicable", Reason: "not started by this smoke run"}
	case !verified || t.URL == "" || t.check == nil || t.dial == nil || t.sessionWitness == "" || t.sessionWitness != target.gdb.SessionID:
		return smokeGoroutineResult{Status: "not-applicable", Reason: "no verified original named session"}
	case t.Runtime != "movian-go":
		return smokeGoroutineResult{Status: "not-applicable", Reason: "runtime is not Movian Go"}
	}
	// t.client uses the original session's check and witnessed dial; an
	// HTTP 200 from an unrelated same-port listener cannot authorize it.
	c := t.client()
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), smokeGoroutineTimeout)
	defer cancel()
	requestError := func(err error) smokeGoroutineResult {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return smokeGoroutineResult{Status: "timeout", Reason: "goroutine request exceeded the diagnostic deadline"}
		}
		return smokeGoroutineResult{Status: "http-error", Reason: err.Error()}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL+smokeGoroutineDumpPath, nil)
	if err != nil {
		return requestError(err)
	}
	response, err := c.Do(req)
	if err != nil {
		return requestError(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return smokeGoroutineResult{Status: "http-error", Reason: fmt.Sprintf("HTTP %d", response.StatusCode)}
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, smokeGoroutineLimit+1))
	if err != nil {
		return requestError(err)
	}
	if len(data) == 0 {
		return smokeGoroutineResult{Status: "http-error", Reason: "empty goroutine response"}
	}
	status := "captured"
	if len(data) > smokeGoroutineLimit {
		status = "truncated"
		data = append(data[:smokeGoroutineLimit-len(smokeGoroutineTruncation)], smokeGoroutineTruncation...)
	}
	path := filepath.Join(dir, "goroutines.txt")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		_, err = f.Write(data)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			_ = os.Remove(path)
		}
	}
	if err != nil {
		return smokeGoroutineResult{Status: "http-error", Reason: fmt.Sprintf("could not save goroutine evidence: %v", err)}
	}
	return smokeGoroutineResult{Status: status, DumpPath: path}
}

func smokeCopyTail(source, dest string) error {
	f, err := lspOpenInput(source)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("runtime log is not a readable regular file")
	}
	const limit = 64 << 10
	if _, err = f.Seek(max(0, info.Size()-limit), io.SeekStart); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0600)
}

func smokeFinishFailure(out io.Writer, b *smokeFailureBundle, status int, cleanup string, target smokeDiagnosticTarget) {
	if b == nil {
		return
	}
	b.ExitCode, b.Cleanup = status, cleanup
	if target.gdb.PID > 0 && target.gdb.Start != "" {
		alive, traced := gdbWedgeObserve(target.gdb)
		b.FinalAlive, b.FinalTraced = &alive, &traced
	}
	f, err := os.OpenFile(filepath.Join(b.Dir, "failure.json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = json.NewEncoder(f).Encode(b)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}
	if err != nil {
		fmt.Fprintln(out, "mdev smoke: failure bundle incomplete:", err)
	}
	fmt.Fprintln(out, "mdev smoke: retained failure bundle:", b.Dir)
}
