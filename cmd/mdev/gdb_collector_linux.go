//go:build linux

package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

//go:embed gdb_collector_bridge.py
var gdbCollectorBridge []byte

type collectorProbe struct {
	Symbol   string `json:"symbol"`
	Category string `json:"category"`
}

type collectorPlan struct {
	Probes     []collectorProbe `json:"probes"`
	Categories []string         `json:"categories"`
}

var collectorSymbol = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,126}$`)
var collectorCategory = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)
var collectorMandatory = []string{"main_init", "app_shutdown", "shutdown_eject", "arch_exit"}

func collectorLoadPlan(inventory, categories string) (collectorPlan, error) {
	var plan collectorPlan
	data, err := lspReadRegular(inventory, 256<<10)
	if err != nil {
		return plan, fmt.Errorf("read GDB lifecycle inventory (use a configured Movian C --core): %w", err)
	}
	var parsed struct {
		SchemaVersion int              `json:"schemaVersion"`
		Entries       []collectorProbe `json:"entries"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil || parsed.SchemaVersion != 2 || len(parsed.Entries) == 0 || len(parsed.Entries) > 256 {
		return plan, errors.New("invalid lifecycle inventory; expected schemaVersion 2 with 1–256 probes")
	}
	known := map[string]bool{}
	seen := map[string]bool{}
	for _, entry := range parsed.Entries {
		if !collectorSymbol.MatchString(entry.Symbol) || !collectorCategory.MatchString(entry.Category) || seen[entry.Symbol] {
			return plan, errors.New("invalid or duplicated lifecycle inventory symbol/category")
		}
		seen[entry.Symbol] = true
		known[entry.Category] = true
	}
	for _, symbol := range collectorMandatory {
		if !seen[symbol] {
			return plan, fmt.Errorf("lifecycle inventory is missing mandatory probe %q", symbol)
		}
	}
	if categories != "" {
		for _, category := range strings.Split(categories, ",") {
			category = strings.TrimSpace(category)
			if !known[category] {
				return plan, fmt.Errorf("unknown lifecycle category %q", category)
			}
			if !slices.Contains(plan.Categories, category) {
				plan.Categories = append(plan.Categories, category)
			}
		}
		sort.Strings(plan.Categories)
	}
	for _, entry := range parsed.Entries {
		if len(plan.Categories) == 0 || slices.Contains(plan.Categories, entry.Category) || slices.Contains(collectorMandatory, entry.Symbol) {
			plan.Probes = append(plan.Probes, entry)
		}
	}
	return plan, nil
}

func collectorCommand(gdbPath, core, captureDir, sessionID string, runtimeArgv []string, categories string) (*exec.Cmd, error) {
	if len(runtimeArgv) == 0 || !filepath.IsAbs(runtimeArgv[0]) || core == "" || !filepath.IsAbs(core) ||
		sessionID == "" || hasControl(sessionID) || len(sessionID) > 128 {
		return nil, errors.New("GDB collector needs the owned runtime executable, a Movian C core and a launch session ID")
	}
	if gdbPath == "" {
		gdbPath = "gdb"
	}
	gdbPath, err := exec.LookPath(gdbPath)
	if err != nil {
		return nil, fmt.Errorf("GDB collector needs Python-enabled GDB (install gdb or pass --gdb): %w", err)
	}
	gdbPath, err = filepath.Abs(gdbPath)
	if err != nil {
		return nil, err
	}
	plan, err := collectorLoadPlan(filepath.Join(core, "support", "devtools", "gdb", "inventory.json"), categories)
	if err != nil {
		return nil, err
	}
	if err := runtimePrivateDir(captureDir); err != nil {
		return nil, err
	}
	canonical, err := filepath.EvalSymlinks(captureDir)
	if err != nil || canonical != captureDir || !filepath.IsAbs(captureDir) {
		return nil, errors.New("GDB collector state must be a canonical private directory")
	}
	dirEntries, err := os.ReadDir(captureDir)
	if err != nil || len(dirEntries) != 0 {
		return nil, errors.New("GDB collector state must be a fresh empty directory")
	}
	data, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	for _, item := range []struct {
		name string
		data []byte
	}{{"collector.json", data}, {"collector.py", gdbCollectorBridge}, {"wedge.py", gdbWedgeBridge}} {
		if len(item.data) == 0 {
			return nil, errors.New("embedded GDB bridge is unavailable")
		}
		p := filepath.Join(captureDir, item.name)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return nil, err
		}
		_, writeErr := f.Write(item.data)
		closeErr := f.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			return nil, err
		}
	}
	// No attached processes, user gdbinit, auto-loaded objfile scripts or
	// shell command construction. Python instructions below are constants.
	argv := []string{"--nx", "--nh", "--batch", "--quiet", "--return-child-result",
		"-iex", "set auto-load off",
		"-ex", "set startup-with-shell off", "-ex", "set disable-randomization off",
		"-ex", "set pagination off", "-ex", "set confirm off",
		"-ex", "handle SIGINT nostop noprint pass", "-ex", "handle SIGTERM nostop noprint pass",
		"-ex", "handle SIGPIPE nostop noprint pass", "-ex", "handle SIGSTOP stop print pass",
		"-ex", "python import os; exec(compile(open(os.path.join(os.environ['MDEV_GDB_STATE'],'collector.py'),'rb').read(),'mdev-gdb-collector','exec'),{'__name__':'mdev_gdb_collector'})",
		"-ex", "python import os; exec(compile(open(os.path.join(os.environ['MDEV_GDB_STATE'],'wedge.py'),'rb').read(),'mdev-gdb-wedge','exec'),{'__name__':'mdev_gdb_wedge'})",
		"-ex", "mdev-collector-start", "-ex", "mdev-wedge-loop", "-ex", "mdev-collector-final",
		"--args"}
	cmd := exec.Command(gdbPath, append(argv, runtimeArgv...)...)
	cmd.Dir = core
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		switch key {
		case "PYTHONPATH", "PYTHONHOME", "PYTHONSTARTUP", "PYTHONINSPECT", "DEBUGINFOD_URLS", "MDEV_GDB_STATE", "MDEV_GDB_SESSION":
			continue
		}
		cmd.Env = append(cmd.Env, item)
	}
	cmd.Env = append(cmd.Env, "MDEV_GDB_STATE="+captureDir, "MDEV_GDB_SESSION="+sessionID, "DEBUGINFOD_URLS=")
	return cmd, nil
}

func collectorReady(ctx context.Context, captureDir, sessionID string, gdbPID int) (collectorIdentity, error) {
	gdbStart, _ := strconv.ParseUint(namedProcessStart(gdbPID), 10, 64)
	if gdbStart == 0 {
		return collectorIdentity{}, errors.New("collector GDB process exited before readiness; inspect its log and verify GDB has Python support")
	}
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		id, err := collectorReadIdentity(captureDir, sessionID, gdbPID, gdbStart)
		if err == nil {
			if err := ctx.Err(); err != nil {
				return collectorIdentity{}, err
			}
			if err := collectorAcknowledge(captureDir, id); err != nil {
				return collectorIdentity{}, fmt.Errorf("acknowledge owned stopped inferior: %w", err)
			}
			return id, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return collectorIdentity{}, err
		}
		start, _ := strconv.ParseUint(namedProcessStart(gdbPID), 10, 64)
		if start != gdbStart {
			return collectorIdentity{}, errors.New("collector GDB exited before readiness; inspect its log and verify Python-enabled GDB")
		}
		select {
		case <-ctx.Done():
			return collectorIdentity{}, fmt.Errorf("no pre-main collector readiness; inspect GDB log and Python support: %w", ctx.Err())
		case <-tick.C:
		}
	}
}

// The inferior remains at starti until the host witnesses and acknowledges
// this exact launch. On startup cancellation it can never run unowned.
func collectorAcknowledge(captureDir string, id collectorIdentity) error {
	data, err := json.Marshal(id)
	if err != nil {
		return err
	}
	tmp := filepath.Join(captureDir, "ready-ack.tmp")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(captureDir, "ready-ack.json"))
}

func collectorReadIdentity(captureDir, sessionID string, gdbPID int, gdbStart uint64) (collectorIdentity, error) {
	var id collectorIdentity
	readyPath := filepath.Join(captureDir, "ready.json")
	info, err := os.Lstat(readyPath)
	if err != nil {
		return id, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return id, errors.New("collector readiness is not a private regular file")
	}
	data, err := lspReadRegular(readyPath, 4096)
	if err != nil {
		return id, err
	}
	if json.Unmarshal(data, &id) != nil || id.Protocol != collectorProtocol || id.SessionID != sessionID ||
		id.GDBPID != gdbPID || id.GDBStart != gdbStart || gdbStart == 0 ||
		id.InferiorStart == 0 || id.InferiorPID < 2 || id.InferiorPID == gdbPID {
		return collectorIdentity{}, errors.New("collector readiness identity did not match this launch")
	}
	if err := collectorVerifyProc(id); err != nil {
		return collectorIdentity{}, err
	}
	return id, nil
}

func collectorVerifyProc(id collectorIdentity) error {
	if id.InferiorPID < 2 || id.GDBPID < 2 || id.InferiorPID == id.GDBPID || id.GDBStart == 0 || id.InferiorStart == 0 {
		return errors.New("invalid launch-attached collector identity")
	}
	readStart := func(pid int) uint64 {
		v, _ := strconv.ParseUint(namedProcessStart(pid), 10, 64)
		return v
	}
	if readStart(id.GDBPID) != id.GDBStart || readStart(id.InferiorPID) != id.InferiorStart {
		return errors.New("collector GDB or inferior PID was reused or exited")
	}
	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", id.InferiorPID))
	if err != nil {
		return err
	}
	var tracer, parent int
	for _, line := range strings.Split(string(status), "\n") {
		key, value, _ := strings.Cut(line, ":")
		switch key {
		case "TracerPid":
			tracer, _ = strconv.Atoi(strings.TrimSpace(value))
		case "PPid":
			parent, _ = strconv.Atoi(strings.TrimSpace(value))
		}
	}
	if tracer != id.GDBPID || parent != id.GDBPID || readStart(id.InferiorPID) != id.InferiorStart || readStart(id.GDBPID) != id.GDBStart {
		return errors.New("inferior is not the same owned child traced by launch-attached GDB")
	}
	return nil
}
