package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const gdbScenarioEventLimit = 16 << 20

const gdbScenarioCategories = "core-init,shutdown-hook,init-system,init-helper,thread-create,plugin,es-plugin,es-context,es-resource,navigator,glw,backend,service,cache"
const gdbScenarioPluginMarker = "lscen145: plugin loaded, resources created: 5"

var gdbScenarioStartup = []string{"main_init", "nav_open0", "glw_init2", "glw_view_create"}
var gdbScenarioReload = []string{"plugins_reload_dev_plugin", "ecmascript_plugin_unload", "ecmascript_plugin_load"}

type gdbScenarioEvent struct {
	Seq              uint64   `json:"seq"`
	Type             string   `json:"type"`
	Event            string   `json:"event"`
	Symbol           string   `json:"symbol"`
	SessionID        string   `json:"sessionId"`
	ExitCode         *int     `json:"exitCode"`
	Signal           string   `json:"signal"`
	Armed            []string `json:"armed"`
	Unbound          []string `json:"unbound"`
	MandatoryMissing []string `json:"mandatoryMissing"`
	Errors           []string `json:"errors"`
	InferiorPID      int      `json:"inferiorPid"`
	GDBPID           int      `json:"gdbPid"`
	Eject            *struct {
		Fired bool `json:"fired"`
	} `json:"emergencyEject"`
}

func (e gdbScenarioEvent) kind() string {
	if e.Type != "" {
		return e.Type
	}
	return e.Event
}

func gdbScenarioEvents(path, session string) ([]gdbScenarioEvent, os.FileInfo, bool, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, nil, false, err
	}
	if !st.Mode().IsRegular() {
		return nil, nil, false, errors.New("collector evidence must be a regular file")
	}
	f, err := lspOpenRegular(path, gdbScenarioEventLimit)
	if err != nil {
		return nil, nil, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(st, info) {
		return nil, nil, false, errors.New("collector evidence changed while opening")
	}
	raw, err := io.ReadAll(io.LimitReader(f, gdbScenarioEventLimit+1))
	if err != nil || len(raw) > gdbScenarioEventLimit {
		return nil, nil, false, errors.New("collector evidence read failed or exceeded the limit")
	}
	partial := len(raw) > 0 && raw[len(raw)-1] != '\n'
	rows := bytes.Split(raw, []byte("\n"))
	rows = rows[:len(rows)-1] // a collector may append a partial final record
	events := make([]gdbScenarioEvent, 0, len(rows))
	for i, row := range rows {
		var e gdbScenarioEvent
		if len(row) == 0 || len(row) > 1<<20 || json.Unmarshal(row, &e) != nil || e.kind() == "" ||
			e.SessionID != session || e.Seq != uint64(i)+1 || (i == 0 && e.kind() != "collector-installed") {
			return nil, nil, false, fmt.Errorf("invalid collector event or session/sequence mismatch at line %d", i+1)
		}
		events = append(events, e)
	}
	return events, info, partial, nil
}

func gdbScenarioBound(events []gdbScenarioEvent, label string, run gdbScenarioRun) error {
	if len(events) == 0 {
		return nil
	}
	installed := events[0]
	required := append(append([]string{}, gdbScenarioStartup...), "app_shutdown", "main_fini", "shutdown_eject", "arch_exit")
	if label == "s3" {
		required = append(required, gdbScenarioReload...)
	}
	if installed.Armed == nil || installed.Unbound == nil || installed.MandatoryMissing == nil || len(installed.MandatoryMissing) != 0 {
		return errors.New("collector has missing mandatory probes or incomplete binding evidence")
	}
	bound := map[string]bool{}
	for _, s := range installed.Armed {
		bound[s] = true
	}
	for _, s := range installed.Unbound {
		bound[s] = false
	}
	for _, s := range required {
		if !bound[s] {
			return fmt.Errorf("scenario probe %s is unbound", s)
		}
	}
	started := 0
	for _, e := range events {
		if e.kind() == "inferior-started" {
			started++
			if e.InferiorPID != run.pid || e.GDBPID != run.gdbPID {
				return errors.New("collector startup event does not identify the same inferior and debugger")
			}
		}
		if e.kind() == "probe-error" {
			return errors.New("collector reported a probe error")
		}
	}
	if started != 1 {
		return errors.New("missing or repeated collector inferior identity")
	}
	return nil
}

func gdbScenarioHasFixtureMarker(delta string) bool {
	for _, line := range strings.Split(delta, "\n") {
		if strings.HasSuffix(strings.TrimSpace(line), gdbScenarioPluginMarker) {
			return true
		}
	}
	return false
}

func gdbScenarioHasStartup(events []gdbScenarioEvent) bool {
	seen := map[string]bool{}
	for _, e := range events {
		if e.kind() == "enter" {
			seen[e.Symbol] = true
		}
	}
	for _, want := range gdbScenarioStartup {
		if !seen[want] {
			return false
		}
	}
	return true
}

func gdbScenarioOrdered(events []gdbScenarioEvent, required ...string) bool {
	next := 0
	for _, e := range events {
		if next == len(required) {
			break
		}
		if e.kind() == "enter" && e.Symbol == required[next] {
			next++
		}
	}
	return next == len(required)
}

func gdbScenarioCleanExit(events []gdbScenarioEvent) error {
	count, index, finals := 0, -1, 0
	for i, e := range events {
		switch e.kind() {
		case "collector-final":
			finals++
			if count != 1 || i != len(events)-1 || e.Eject == nil || e.Eject.Fired || e.Errors == nil || len(e.Errors) != 0 {
				return errors.New("collector final evidence is missing, partial, or indicates forced eject/errors")
			}
		case "exit", "inferior-exited":
			if e.ExitCode == nil || *e.ExitCode != 0 || e.Signal != "" {
				return errors.New("inferior did not have an observed clean exit")
			}
			count++
			index = i
		}
	}
	if count != 1 || finals != 1 || !gdbScenarioOrdered(events[:index], "app_shutdown", "main_fini") {
		return errors.New("missing ordered shutdown/finalization probes before the observed inferior exit")
	}
	return nil
}

type gdbScenarioExit struct {
	Code      *int   `json:"exitCode"`
	Signal    string `json:"signal"`
	SessionID string `json:"sessionId"`
}

type gdbScenarioResult struct {
	OK           bool   `json:"ok"`
	Name         string `json:"name"`
	Scenario     string `json:"scenario"`
	Events       string `json:"events,omitempty"`
	Reload       bool   `json:"reload_verified"`
	CleanExit    bool   `json:"clean_exit_verified"`
	OriginalGone bool   `json:"original_ownership_gone"`
	Cleanup      string `json:"cleanup,omitempty"`
	Failure      string `json:"failure,omitempty"`
}

type gdbScenarioRun struct {
	session, directory string
	pid, gdbPID        int
	check              func() error
	reload             func(context.Context) error
	quit               func(context.Context) error
	gone               func() bool
	cleanup            func() error
}

func gdbScenarioWorkflow(ctx context.Context, label, name string, run gdbScenarioRun, quiet time.Duration) (report gdbScenarioResult) {
	report.Name, report.Scenario = name, label
	report.Events = filepath.Join(run.directory, "events.jsonl")
	defer func() {
		if !report.OK && run.cleanup != nil {
			report.Cleanup = "owned cleanup requested"
			if err := run.cleanup(); err != nil {
				report.Cleanup = "owned cleanup failed: " + err.Error()
			}
		}
		report.OriginalGone = run.gone()
	}()
	fail := func(err error) gdbScenarioResult { report.Failure = err.Error(); return report }
	var pinned os.FileInfo
	read := func() ([]gdbScenarioEvent, bool, error) {
		events, got, partial, err := gdbScenarioEvents(report.Events, run.session)
		if err != nil {
			return nil, false, err
		}
		if pinned == nil {
			pinned = got
		} else if !os.SameFile(pinned, got) {
			return nil, false, errors.New("collector evidence file was replaced")
		}
		return events, partial, nil
	}
	var events []gdbScenarioEvent
	lastCount := -1
	var stableSince time.Time
	for {
		if err := run.check(); err != nil {
			return fail(err)
		}
		rows, partial, err := read()
		if err != nil && !os.IsNotExist(err) {
			return fail(err)
		}
		if err == nil && !partial && gdbScenarioHasStartup(rows) {
			if err := gdbScenarioBound(rows, label, run); err != nil {
				return fail(err)
			}
			if len(rows) != lastCount {
				lastCount, stableSince = len(rows), time.Now()
			}
			if time.Since(stableSince) >= quiet {
				events = rows
				break
			}
		}
		if err := runtimeSleep(ctx, 100*time.Millisecond); err != nil {
			return fail(fmt.Errorf("collector startup evidence: %w", err))
		}
	}
	baseline := len(events)
	if label == "s3" {
		if err := run.check(); err != nil {
			return fail(err)
		}
		if err := run.reload(ctx); err != nil {
			return fail(fmt.Errorf("fixture reload evidence: %w", err))
		}
		for {
			rows, _, err := read()
			if err != nil {
				return fail(err)
			}
			if len(rows) < baseline {
				return fail(errors.New("collector evidence was truncated"))
			}
			if gdbScenarioOrdered(rows[baseline:], gdbScenarioReload...) {
				report.Reload = true
				events = rows
				break
			}
			if err := run.check(); err != nil {
				return fail(err)
			}
			if err := runtimeSleep(ctx, 100*time.Millisecond); err != nil {
				return fail(fmt.Errorf("missing ordered post-reload probes: %w", err))
			}
		}
	}
	if err := run.check(); err != nil {
		return fail(err)
	}
	// Re-read immediately before Quit so earlier shutdown cannot count.
	events, _, err := read()
	if err != nil {
		return fail(err)
	}
	baseline = len(events)
	if err := run.quit(ctx); err != nil {
		return fail(fmt.Errorf("sending witnessed Quit: %w", err))
	}
	for {
		if run.gone() {
			rows, partial, err := read()
			if err != nil {
				return fail(err)
			}
			if partial || len(rows) < baseline {
				return fail(errors.New("collector exit evidence is incomplete or truncated"))
			}
			if err := gdbScenarioBound(rows, label, run); err != nil {
				return fail(err)
			}
			if err := gdbScenarioCleanExit(rows[baseline:]); err != nil {
				return fail(err)
			}
			exit, err := gdbScenarioReadExit(filepath.Join(run.directory, "collector-exit.json"), run.session)
			if err != nil {
				return fail(err)
			}
			if exit.Signal != "" || exit.Code == nil || *exit.Code != 0 {
				return fail(errors.New("debugger did not have an observed clean exit"))
			}
			report.OK, report.CleanExit = true, true
			return report
		}
		if err := runtimeSleep(ctx, 100*time.Millisecond); err != nil {
			return fail(fmt.Errorf("waiting for natural inferior/debugger exit: %w", err))
		}
	}
}

func gdbScenarioReadExit(path, session string) (gdbScenarioExit, error) {
	var exit gdbScenarioExit
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() {
		return exit, errors.New("missing regular debugger exit receipt")
	}
	raw, err := lspReadRegular(path, 4096)
	if err != nil || json.Unmarshal(raw, &exit) != nil || exit.SessionID != session {
		return exit, errors.New("invalid or foreign debugger exit receipt")
	}
	return exit, nil
}
