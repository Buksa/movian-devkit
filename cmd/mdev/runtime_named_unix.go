//go:build unix

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type runtimeNamedState struct {
	CollectorDir  string   `json:"collector_dir,omitempty"`
	GDBPID        int      `json:"gdb_pid,omitempty"`
	GDBStart      string   `json:"gdb_start,omitempty"`
	ProcStart     string   `json:"process_start,omitempty"`
	Witness       string   `json:"witness,omitempty"`
	PreviewHelper string   `json:"preview_helper,omitempty"`
	PreviewStage  string   `json:"preview_stage,omitempty"`
	MovianGo      bool     `json:"movian_go,omitempty"`
	Plugins       []string `json:"plugins,omitempty"`
	Name          string   `json:"name"`
	Profile       string   `json:"profile"`
	Log           string   `json:"log"`
	Socket        string   `json:"socket"`
	Port          int      `json:"port"`
	PID           int      `json:"pid,omitempty"`
	Started       bool     `json:"started"`
	Ready         bool     `json:"ready_verified"`
	LeaseHeld     bool     `json:"lease_held"`
}

func runtimePrivateDir(dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	s, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	st, ok := s.Sys().(*syscall.Stat_t)
	if !ok || int(st.Uid) != os.Geteuid() || !s.IsDir() || s.Mode().Perm() != 0700 {
		return fmt.Errorf("not an owned 0700 directory: %s", dir)
	}
	return nil
}
func runtimeNamedDir(name string, create bool) (string, error) {
	if !namePattern.MatchString(name) {
		return "", errors.New("invalid session name")
	}
	config, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(config) {
		return "", errors.New("user configuration directory must be absolute")
	}
	dir := filepath.Join(config, "movian-devkit", "sessions", name)
	if create {
		if err = os.MkdirAll(config, 0700); err != nil {
			return "", err
		}
		for _, d := range []string{filepath.Dir(filepath.Dir(dir)), filepath.Dir(dir), dir} {
			if err = runtimePrivateDir(d); err != nil {
				return "", err
			}
		}
	} else {
		for _, d := range []string{filepath.Dir(filepath.Dir(dir)), filepath.Dir(dir), dir} {
			info, e := os.Lstat(d)
			if e != nil {
				return "", e
			}
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok || int(st.Uid) != os.Geteuid() || !info.IsDir() || info.Mode().Perm() != 0700 {
				return "", fmt.Errorf("not an owned 0700 directory: %s", d)
			}
		}
	}
	return dir, nil
}

func runtimeNamedAcquire(dir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dir, "owner.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	// Lookup takes a short-lived shared lock to observe the lease. Retry a
	// brief overlap rather than treating a simultaneous reader as an owner.
	deadline := time.Now().Add(100 * time.Millisecond)
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || !time.Now().Before(deadline) {
			lock.Close()
			if errors.Is(err, syscall.EWOULDBLOCK) {
				return nil, errors.New("named session already running or starting")
			}
			return nil, err
		}
		time.Sleep(5 * time.Millisecond)
	}
	// The supervisor and direct child share the lease. An old marker left
	// by dev.2 does not convey ownership once the lock can be acquired.
	active := filepath.Join(dir, "active")
	if err = os.Remove(active); err != nil && !os.IsNotExist(err) {
		lock.Close()
		return nil, fmt.Errorf("remove obsolete session marker %s: %w", active, err)
	}
	return lock, nil
}

func runtimeNamedAtomic(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".mdev-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = runtimeWriteAndClose(f, data); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}

const namedStateLimit = 256 << 10

func runtimeNamedSave(dir string, state runtimeNamedState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if len(raw) > namedStateLimit {
		return errors.New("named session descriptor is too large")
	}
	return runtimeNamedAtomic(dir, "session.json", raw)
}
func runtimeNamedRead(dir string) (runtimeNamedState, error) {
	var state runtimeNamedState
	raw, err := runtimeReadBounded(filepath.Join(dir, "session.json"), namedStateLimit)
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(raw, &state)
	return state, err
}

func runtimeNamedLookup(name string) (runtimeNamedState, error) {
	state, err := runtimeNamedPrivateLookup(name)
	return runtimeNamedPublicState(state), err
}

// Birth tokens and collector control directories belong to the private
// receipt, not to public run/session output.
func runtimeNamedPublicState(state runtimeNamedState) runtimeNamedState {
	state.Witness, state.ProcStart, state.PreviewStage = "", "", ""
	state.GDBPID, state.GDBStart, state.CollectorDir = 0, "", ""
	return state
}

func runtimeNamedPrivateLookup(name string) (runtimeNamedState, error) {
	dir, err := runtimeNamedDir(name, false)
	if err != nil {
		return runtimeNamedState{}, err
	}
	state, err := runtimeNamedRead(dir)
	if err != nil {
		return state, err
	}
	// A persisted receipt describes startup, not current ownership.
	state.LeaseHeld, err = runtimeNamedLeaseHeld(dir)
	return state, err
}

func runtimeNamedLeaseHeld(dir string) (bool, error) {
	lock, err := os.OpenFile(filepath.Join(dir, "owner.lock"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, err
}

// Recovery is advisory only. An old PID or port may have been reused;
// neither value grants authority to signal a process or send an action.
func runtimeNamedStopHint(errs io.Writer, dir string) {
	held, err := runtimeNamedLeaseHeld(dir)
	if err != nil || !held {
		return
	}
	fmt.Fprintf(errs, "mdev: session lease is still held; do not remove %q.\n", filepath.Join(dir, "owner.lock"))
	profile := filepath.Join(dir, "persistent")
	state, err := runtimeNamedRead(dir)
	if err != nil {
		fmt.Fprintf(errs, "mdev: no startup receipt; identify the instance by its session profile %q before closing it manually.\n", profile)
		return
	}
	if state.Port > 0 && state.Port <= 65535 {
		fmt.Fprintf(errs, "mdev: to ask the instance on loopback port %d to quit, run: mdev key --name %s Quit (only works if its session witness still matches)\n", state.Port, filepath.Base(dir))
	}
	if state.PID > 1 {
		if runtime.GOOS == "linux" {
			fmt.Fprintf(errs, "mdev: recorded PID %d is advisory only. Before closing it manually, verify /proc/%d/cmdline has --persistent followed by %q.\n", state.PID, state.PID, profile)
		} else {
			fmt.Fprintf(errs, "mdev: recorded PID %d is advisory only. Before closing it manually, verify its command line has --persistent followed by %q.\n", state.PID, profile)
		}
	} else {
		fmt.Fprintf(errs, "mdev: no recorded PID; identify the instance by its session profile %q before closing it manually.\n", profile)
	}
}

// Only sent on the private startup pipe; the public run receipt is redacted.
type runtimeNamedReceipt struct {
	runtimeNamedState
	Control          runtimeControl `json:"control"`
	ReadinessFailure string         `json:"readiness_failure,omitempty"`
	StartupElapsed   time.Duration  `json:"startup_elapsed,omitempty"`
}

func runtimeNamedDetach(ctx context.Context, args []string, out, errs io.Writer, readyTimeout time.Duration, capture *runtimeNamedReceipt) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	arg := append([]string{"run", "--named-owner"}, args[1:]...)
	proc := exec.Command(self, arg...)
	if ops, _ := ctx.Value(runtimeCollectorFixtureKey{}).(runtimeCollectorFixtureOps); ops.supervisor != nil {
		proc = ops.supervisor(self, arg)
	}
	proc.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// Allow the collector to finish its unacknowledged startup cleanup
	// and still leave time for a delayed startup diagnostic on the pipe.
	const receiptMargin = 5 * time.Second
	return runtimeNamedHandshake(ctx, proc, out, errs, readyTimeout+collectorUnackedGrace+receiptMargin, capture)
}

// Use a private fd (not stdout/stderr): Go does not terminate on EPIPE
// there if the caller disappears before the receipt is ready.
func runtimeNamedHandshake(ctx context.Context, proc *exec.Cmd, out, errs io.Writer, timeout time.Duration, capture ...*runtimeNamedReceipt) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	proc.ExtraFiles = []*os.File{w}
	err = proc.Start()
	_ = w.Close()
	if err != nil {
		return err
	}
	type answer struct {
		msg string
		err error
	}
	result := make(chan answer, 1)
	go func() { s, e := bufio.NewReader(io.LimitReader(r, 16385)).ReadString('\n'); result <- answer{s, e} }()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cancelStart := func() {
		// Stop only this started supervisor and let it reap its own child.
		_ = proc.Process.Signal(syscall.SIGTERM)
		_ = proc.Wait()
	}
	select {
	case a := <-result:
		var receipt runtimeNamedReceipt
		if a.err != nil || json.Unmarshal([]byte(a.msg), &receipt) != nil || !receipt.Started {
			cancelStart()
			detail := strings.TrimSpace(a.msg)
			if !strings.HasPrefix(detail, "mdev:") {
				detail = "invalid startup receipt"
			}
			return fmt.Errorf("named supervisor did not start: %s", detail)
		}
		if len(capture) > 0 && capture[0] != nil {
			if receipt.Witness == "" || receipt.Control.Token == "" {
				cancelStart()
				return errors.New("named supervisor did not return its ownership receipt")
			}
			*capture[0] = receipt
		}
		state := runtimeNamedPublicState(receipt.runtimeNamedState)
		state.Plugins = nil
		if err = proc.Process.Release(); err != nil {
			return err
		}
		if !state.Ready {
			if receipt.CollectorDir == "" || receipt.ReadinessFailure == "" {
				fmt.Fprintf(errs, "mdev: session %q started but UI readiness was not verified; check the log or retry after startup.\n", state.Name)
			} else {
				fmt.Fprintf(errs, "mdev: session %q started but UI readiness was not verified after %s (port=%d): %s; runtime log: %q; collector log: %q\n",
					state.Name, receipt.StartupElapsed.Round(time.Millisecond), state.Port, receipt.ReadinessFailure,
					state.Log, filepath.Join(receipt.CollectorDir, "events.jsonl"))
			}
		}
		return json.NewEncoder(out).Encode(state)
	case <-ctx.Done():
		cancelStart()
		return ctx.Err()
	}
}

// A C navigator can expose home before GLW starts: HTTP /api/open sends
// to the UI event sink rather than directly to the navigator. Also require
// a positive frame width, published by GLW's prepare-frame path in C and Go.
// An empty result means that all original readiness checks passed.
func runtimeWaitNamedReady(ctx context.Context, name, route string) string {
	t, err := resolveNamedTarget(name)
	if err != nil {
		return fmt.Sprintf("named session witness: %v", err)
	}
	c := t.client()
	defer c.CloseIdleConnections()
	const uiRoot = "global/userinterfaces"
	probe := func(ctx context.Context) string {
		// Prop lookups can create missing nodes on C and Go. Do not resolve
		// the UI subtree before GLW registers its own UI and width properties.
		root, err := c.prop(ctx, t.URL, uiRoot)
		if err != nil {
			return fmt.Sprintf("HTTP UI root: %v", err)
		}
		if !slices.Contains(root.Children, "ui") {
			return uiRoot + ": response has no ui child"
		}
		ui, err := c.prop(ctx, t.URL, uiRoot+"/ui")
		if err != nil {
			return fmt.Sprintf("HTTP UI directory: %v", err)
		}
		if !slices.Contains(ui.Children, "width") {
			return uiRoot + "/ui: response has no width child"
		}
		width, err := c.prop(ctx, t.URL, uiRoot+"/ui/width")
		if err != nil {
			return fmt.Sprintf("HTTP frame width: %v", err)
		}
		n, _ := strconv.Atoi(width.Value)
		if !width.hasValue() || n <= 0 {
			return uiRoot + "/ui/width: response has no positive frame width"
		}
		p, err := c.probe(ctx, name, t.target)
		if err != nil {
			return fmt.Sprintf("HTTP startup navigation: %v", err)
		}
		if p.navigationURL != route {
			// Startup URLs can contain secrets; report the comparison,
			// not either raw URL or the property body.
			return "HTTP startup navigation: response URL does not match the startup route"
		}
		return ""
	}
	var last string
	for ctx.Err() == nil {
		probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		failure := probe(probeCtx)
		cancel()
		if failure == "" {
			if ctx.Err() == nil {
				return ""
			}
			return "HTTP probes matched but the readiness deadline elapsed"
		}
		// Keep the last completed observation if the total deadline
		// interrupted a retry before it could finish.
		if ctx.Err() != nil && last != "" {
			break
		}
		last = failure
		if runtimeSleep(ctx, 100*time.Millisecond) != nil {
			break
		}
	}
	if last == "" {
		return "HTTP UI probe did not start before the readiness deadline"
	}
	return last
}

var runtimePortLine = regexp.MustCompile(`(?im)(?:http-server\s*:\s*listening on port\s+|\bHTTP\s+\[(?:DEBUG|INFO)\s*\]\s*:\s*(?:HTTP control server )?listening on port\s+)([0-9]{1,5})\b`)

func runtimeNamedPort(ctx context.Context, path string, pid int) int {
	lines, e := runtimeLogLines(path)
	if e == nil {
		for _, line := range lines {
			if m := runtimePortLine.FindStringSubmatch(line); len(m) > 0 {
				if port, e := strconv.Atoi(m[1]); e == nil && port > 0 && port <= 65535 {
					return port
				}
			}
		}
	}
	return runtimeOwnedHTTPPort(ctx, pid)
}
func runtimeTryPort(ctx context.Context, port int) bool {
	c := newClient()
	defer c.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	t := target{Runtime: "movian-go", URL: "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}
	_, err := c.probe(ctx, "owned session", t)
	return err == nil
}
