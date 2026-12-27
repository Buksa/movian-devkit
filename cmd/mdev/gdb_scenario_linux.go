package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func runGDBScenario(ctx context.Context, args []string, out, errs io.Writer) int {
	usage := "Usage: mdev gdb scenario s3|s4 --name NEW [--core DIR] [--binary FILE] [--gdb FILE] [--display :N] [--allow-desktop] [--timeout DURATION]" +
		"\nCore inventory: " + lifecycleLocations(lifecycleInventory) + "\nS3 plugin: " + lifecycleLocations(lifecycleTestPlugin)
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprintln(out, usage)
		if len(args) == 0 {
			return 2
		}
		return 0
	}
	scenario := args[0]
	f := flag.NewFlagSet("gdb scenario", flag.ContinueOnError)
	f.SetOutput(errs)
	f.Usage = func() { fmt.Fprintln(errs, usage); f.PrintDefaults() }
	name := f.String("name", "", "new owned named session")
	core := f.String("core", "", "C Movian checkout")
	binary := f.String("binary", "", "optional absolute Movian binary")
	gdb := f.String("gdb", "", "optional absolute Python-enabled GDB")
	display := f.String("display", "", "explicit local X11 display for the owned child (e.g. :98)")
	allowDesktop := f.Bool("allow-desktop", false, "let an agent start the player on the desktop instead of a private Xvfb")
	timeout := f.Duration("timeout", 2*time.Minute, "scenario deadline, including startup (up to 2m)")
	if err := f.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	bad := func(err error) int { fmt.Fprintln(errs, "mdev gdb scenario:", err); return 2 }
	if (scenario != "s3" && scenario != "s4") || !namePattern.MatchString(*name) || *timeout <= 0 ||
		*timeout > 2*time.Minute || f.NArg() != 0 ||
		(*binary != "" && !filepath.IsAbs(*binary)) || (*gdb != "" && !filepath.IsAbs(*gdb)) {
		return bad(errors.New(usage))
	}
	root, _, err := resolveCore(*core)
	if err != nil {
		return bad(err)
	}
	live, err := smokeNamedLive(*name)
	if err != nil {
		return bad(err)
	}
	if live {
		return bad(errors.New("named session already running; use a new name (existing session left untouched)"))
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	launch := []string{"run", "--name", *name, "--core", root, "--gdb-collector", "--gdb-categories", gdbScenarioCategories,
		"--no-preview-helper", "--ready-timeout", min(90*time.Second, *timeout).String()}
	if *binary != "" {
		launch = append(launch, "--binary", *binary)
	}
	if *gdb != "" {
		launch = append(launch, "--gdb", *gdb)
	}
	if *display != "" {
		launch = append(launch, "--display", *display)
	}
	if *allowDesktop {
		launch = append(launch, "--allow-desktop")
	}
	var plugin string
	if scenario == "s3" {
		plugin, err = resolveLifecycleArtifact(root, lifecycleTestPlugin)
		if err != nil {
			return bad(err)
		}
		launch = append(launch, "-p", plugin)
	}
	var receipt runtimeNamedReceipt
	code := runRuntimeSessionWithReceipt(ctx, launch, io.Discard, errs, &receipt)
	cleanup := func() error { return gdbScenarioCleanup(receipt) }
	if code != 0 || !receipt.Ready || !gdbScenarioPrivateReceipt(receipt) {
		if receipt.Witness != "" && receipt.Control.Token != "" {
			if err := cleanup(); err != nil {
				fmt.Fprintln(errs, "mdev gdb scenario: cleanup:", err)
			}
		}
		if code != 0 {
			return bad(errors.New("collector-owned launch failed before startup could be verified"))
		}
		if !receipt.Ready {
			return bad(errors.New("collector-owned session did not reach verified UI readiness"))
		}
		return bad(errors.New("collector-owned startup receipt did not verify ownership"))
	}
	target, err := resolveNamedTarget(*name)
	if err != nil || target.sessionWitness != receipt.Witness {
		_ = cleanup()
		return bad(errors.New("collector session changed during startup; refusing to use replacement"))
	}
	c := target.client()
	defer c.CloseIdleConnections()
	check := func() error {
		if err := target.check(); err != nil {
			return err
		}
		state, err := runtimeNamedRead(filepath.Dir(receipt.Socket))
		if err != nil || !gdbScenarioSameIdentity(receipt.runtimeNamedState, state) ||
			namedProcessStart(receipt.PID) != receipt.ProcStart || namedProcessStart(receipt.GDBPID) != receipt.GDBStart ||
			gdbScenarioTracer(receipt.PID) != receipt.GDBPID {
			return errors.New("collector's exact debugger/inferior/tracer relationship no longer witnessed")
		}
		return nil
	}
	quit := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, err := runtimeRequest(ctx, c, target.URL, http.MethodGet, "/api/input/action/Quit", 4096, false)
		return err
	}
	reload := func(ctx context.Context) error {
		// Size/inode baseline before the action; stale startup plugin logs
		// can never satisfy the resource marker or fixture reload evidence.
		info, err := os.Stat(target.Log)
		if err != nil || !info.Mode().IsRegular() {
			return errors.New("missing regular current-session log")
		}
		if rc := runtimeReload(ctx, c, target.target, target.Log, "ReloadData", []string{plugin}, 15*time.Second, io.Discard, errs); rc != 0 {
			return errors.New("no verified reload result for the lifecycle fixture")
		}
		delta, err := smokeLogDelta(target.Log, info)
		if err != nil {
			return err
		}
		if !gdbScenarioHasFixtureMarker(delta) {
			return errors.New("fresh reload log lacks expected lifecycle fixture resource marker")
		}
		return nil
	}
	report := gdbScenarioWorkflow(ctx, scenario, *name, gdbScenarioRun{
		session: receipt.Witness, directory: receipt.CollectorDir, pid: receipt.PID, gdbPID: receipt.GDBPID, check: check, reload: reload, quit: quit,
		gone: func() bool { return gdbScenarioOwnershipGone(receipt) }, cleanup: cleanup,
	}, time.Second)
	if r := encode(out, errs, report); r != 0 {
		return r
	}
	if !report.OK || !report.OriginalGone {
		fmt.Fprintln(errs, "mdev gdb scenario:", report.Failure)
		return 1
	}
	return 0
}

func gdbScenarioPrivateReceipt(r runtimeNamedReceipt) bool {
	if r.Witness == "" || r.Control.Token == "" || r.PID < 2 || r.GDBPID < 2 || r.PID == r.GDBPID ||
		r.ProcStart == "" || r.GDBStart == "" || filepath.Base(r.Socket) != "control.json" ||
		!filepath.IsAbs(r.CollectorDir) || filepath.Dir(r.CollectorDir) != filepath.Dir(r.Socket) ||
		!strings.HasPrefix(filepath.Base(r.CollectorDir), "collector-") {
		return false
	}
	info, err := os.Lstat(r.CollectorDir)
	return err == nil && info.IsDir() && info.Mode().Perm() == 0700
}

func gdbScenarioSameIdentity(a, b runtimeNamedState) bool {
	return a.Witness != "" && a.Witness == b.Witness && a.Socket == b.Socket &&
		a.PID == b.PID && a.ProcStart == b.ProcStart && a.GDBPID == b.GDBPID &&
		a.GDBStart == b.GDBStart && a.CollectorDir == b.CollectorDir
}

func gdbScenarioTracer(pid int) int {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "status"))
	if err != nil {
		return -1
	}
	_, tracer := parseLinuxProcessStatus(raw)
	return tracer
}

func gdbScenarioOriginalGone(pid int, birth string) bool {
	if pid < 2 || birth == "" {
		return false
	}
	if now := namedProcessStart(pid); now != "" {
		return birth != now
	}
	_, err := os.Stat(filepath.Join("/proc", strconv.Itoa(pid)))
	return os.IsNotExist(err)
}

func gdbScenarioOwnershipGone(r runtimeNamedReceipt) bool {
	if !gdbScenarioOriginalGone(r.PID, r.ProcStart) || !gdbScenarioOriginalGone(r.GDBPID, r.GDBStart) {
		return false
	}
	dir := filepath.Dir(r.Socket)
	s, err := runtimeNamedRead(dir)
	if err == nil && s.Witness != r.Witness {
		// A replacement isn't ours and its held lease must be left alone.
		return true
	}
	held, err := runtimeNamedLeaseHeld(dir)
	return err == nil && !held
}

func gdbScenarioCleanup(r runtimeNamedReceipt) error {
	if gdbScenarioOwnershipGone(r) {
		return nil
	}
	state, err := runtimeNamedRead(filepath.Dir(r.Socket))
	if err != nil || state.Witness != r.Witness || r.Witness == "" || r.Control.Token == "" {
		return errors.New("original owner unavailable or replaced; no stop sent")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	defer cancel()
	// Only the original private token/address; never stop by relooking up name.
	return runtimeStopControl(ctx, r.Control)
}
