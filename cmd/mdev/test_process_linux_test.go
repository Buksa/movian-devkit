//go:build linux

package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func testProcessSetup() error {
	// Adopt our fixture orphans, not the rest of the system's processes.
	const prSetChildSubreaper = 36
	_, _, err := syscall.Syscall6(syscall.SYS_PRCTL, prSetChildSubreaper, 1, 0, 0, 0, 0)
	if err != 0 {
		return err
	}
	return nil
}

func reapTestProcesses() error {
	// All explicit exec.Cmd.Wait calls have completed before this final
	// sweep. A killed fixture can lose its environ before reaching zombie
	// state, so allow the kernel time to finish and make it waitable.
	deadline := time.Now().Add(2 * time.Second)
	for {
		pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil)
		switch {
		case errors.Is(err, syscall.ECHILD):
			return nil
		case errors.Is(err, syscall.EINTR):
			continue
		case err != nil:
			return err
		case pid > 0:
			continue
		case time.Now().After(deadline):
			return errors.New("test runner still has an unreaped fixture descendant")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Match a complete initial environment entry, not a command-line substring.
// Start-time + pidfd revalidation prevents PID reuse between scan and kill.
func markedTestProcesses(key, value string) (map[int]string, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	type procInfo struct {
		ppid  int
		birth string
	}
	procs := make(map[int]procInfo)
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 || pid == os.Getpid() {
			continue
		}
		path := filepath.Join("/proc", entry.Name(), "stat")
		stat, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// The escaped comm ends at the last closing paren; only use
		// state/parent/birth metadata before proving ownership.
		fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
		if len(fields) < 20 || fields[0] == "Z" {
			continue
		}
		if ppid, err := strconv.Atoi(fields[1]); err == nil {
			procs[pid] = procInfo{ppid, fields[19]}
		}
	}
	var descendant func(int, int) bool
	descendant = func(pid, remaining int) bool {
		if pid == os.Getpid() {
			return true
		}
		p, ok := procs[pid]
		return ok && remaining > 0 && descendant(p.ppid, remaining-1)
	}
	alive := make(map[int]string)
	marker := []byte("\x00" + key + "=" + value + "\x00")
	for pid, info := range procs {
		if descendant(pid, len(procs)) && fixtureEnvironmentMatches(pid, info.birth, marker) {
			alive[pid] = info.birth
		}
	}
	return alive, nil
}

func fixtureEnvironmentMatches(pid int, birth string, marker []byte) bool {
	// Pin the proc directory before opening environ. A reused numeric
	// PID cannot substitute an unrelated process's environment.
	dir, err := os.Open(filepath.Join("/proc", strconv.Itoa(pid)))
	if err != nil {
		return false
	}
	defer dir.Close()
	st, err := dir.Stat()
	if err != nil {
		return false
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !ok || sys.Uid != uint32(os.Geteuid()) {
		return false
	}
	read := func(name string) ([]byte, error) {
		fd, err := syscall.Openat(int(dir.Fd()), name, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		f := os.NewFile(uintptr(fd), name)
		defer f.Close()
		return io.ReadAll(f)
	}
	stat, err := read("stat")
	_, got := parseLinuxProcessStat(stat)
	if err != nil || got != birth {
		return false
	}
	env, err := read("environ")
	return err == nil && bytes.Contains(append([]byte{0}, env...), marker)
}

func checkTestProcesses(key, value string) error {
	var failure error
	deadline := time.Now().Add(2 * time.Second)
	for {
		alive, err := markedTestProcesses(key, value)
		if err != nil || len(alive) == 0 {
			return errors.Join(failure, err)
		}
		if time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if failure != nil {
			return errors.Join(failure, fmt.Errorf("fixtures did not exit after cleanup: %v", alive))
		}
		failure = fmt.Errorf("still running after cleanup: mdev fixture PIDs %v", alive)
		for pid, birth := range alive {
			send, closeFD, err := gdbPinOwnedPID(pid)
			if err != nil {
				continue
			}
			if namedProcessStart(pid) == birth {
				_ = send(syscall.SIGKILL)
			}
			closeFD()
		}
		deadline = time.Now().Add(2 * time.Second)
	}
}
