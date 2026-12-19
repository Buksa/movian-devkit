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
	"strconv"
	"strings"
	"syscall"
	"time"
)

type runtimeNamedState struct {
	Name      string `json:"name"`
	Profile   string `json:"profile"`
	Log       string `json:"log"`
	Socket    string `json:"socket"`
	Port      int    `json:"port"`
	Started   bool   `json:"started"`
	Ready     bool   `json:"ready_verified"`
	LeaseHeld bool   `json:"lease_held"`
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
func runtimeNamedSave(dir string, state runtimeNamedState) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return runtimeNamedAtomic(dir, "session.json", raw)
}
func runtimeNamedLookup(name string) (runtimeNamedState, error) {
	var state runtimeNamedState
	dir, err := runtimeNamedDir(name, false)
	if err != nil {
		return state, err
	}
	raw, err := runtimeReadBounded(filepath.Join(dir, "session.json"), 8192)
	if err != nil {
		return state, err
	}
	if err = json.Unmarshal(raw, &state); err != nil {
		return state, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "owner.lock"), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return state, err
	}
	defer lock.Close()
	state.LeaseHeld = false // A persisted receipt describes startup, not current ownership.
	err = syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		state.LeaseHeld = true
		err = nil
	}
	return state, err
}

func runtimeNamedDetach(ctx context.Context, args []string, out io.Writer) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	arg := append([]string{"run", "--named-owner"}, args[1:]...)
	proc := exec.Command(self, arg...)
	proc.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return runtimeNamedHandshake(ctx, proc, out, 25*time.Second)
}

// Use a private fd (not stdout/stderr): Go does not terminate on EPIPE
// there if the caller disappears before the receipt is ready.
func runtimeNamedHandshake(ctx context.Context, proc *exec.Cmd, out io.Writer, timeout time.Duration) error {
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
		var state runtimeNamedState
		if a.err != nil || json.Unmarshal([]byte(a.msg), &state) != nil || !state.Started {
			cancelStart()
			return fmt.Errorf("named supervisor did not start: %s", strings.TrimSpace(a.msg))
		}
		if err = proc.Process.Release(); err != nil {
			return err
		}
		_, err = io.WriteString(out, a.msg)
		return err
	case <-ctx.Done():
		cancelStart()
		return ctx.Err()
	}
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
