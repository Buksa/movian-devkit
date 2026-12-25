//go:build unix

package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Tests may model a PID reuse or pin failure without provoking either on
// the real host. The CLI never supplies these in-process fixture operations.
type runtimeCollectorFixtureKey struct{}
type runtimeCollectorFixtureOps struct {
	supervisor func(string, []string) *exec.Cmd
	start      func(int) string
	pin        func(int) (func(syscall.Signal) error, func(), error)
	ready      func(context.Context, string, string, int) (collectorIdentity, error)
	ack        func(string, collectorIdentity, ...bool) error
}

const (
	collectorDefaultReadyTimeout = 90 * time.Second
	collectorUnackedGrace        = 10 * time.Second
)

type runtimeControl struct {
	Address string `json:"address"`
	Token   string `json:"token"`
}

func (c runtimeControl) request() string { return "mdev-stop-v1 " + c.Token + "\n" }

func runtimeX11Environment(env []string, display string) []string {
	result := make([]string, 0, len(env)+2)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "DISPLAY", "WAYLAND_DISPLAY", "GLFW_PLATFORM":
			continue
		}
		result = append(result, entry)
	}
	return append(result, "DISPLAY="+display, "GLFW_PLATFORM=x11")
}

// A foreground supervisor can signal only its own exec.Cmd. The stop client
// never reads a PID file or sends a signal.
func runRuntimeSession(ctx context.Context, args []string, out, errs io.Writer) int {
	return runRuntimeSessionWithReceipt(ctx, args, out, errs, nil)
}

func runRuntimeSessionWithReceipt(ctx context.Context, args []string, out, errs io.Writer, receiptOut *runtimeNamedReceipt) int {
	fail := func(e error) int { fmt.Fprintln(errs, "mdev:", e); return 1 }
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	f.SetOutput(errs)
	if args[0] == "stop" || args[0] == "session" {
		socket := f.String("socket", "", "control descriptor printed by mdev run")
		name := f.String("name", "", "named session")
		if e := parseRuntimeFlags(f, args[1:]); e != nil {
			if errors.Is(e, flag.ErrHelp) {
				return 0
			}
			return 2
		}
		if f.NArg() != 0 || (*name != "" && *socket != "") || (args[0] == "session" && *name == "") {
			if args[0] == "session" {
				fmt.Fprintln(errs, "Usage: mdev session --name NAME (no positional arguments)")
			} else {
				fmt.Fprintln(errs, "Usage: mdev stop (--name NAME | --socket /absolute/path/control.json) (no positional arguments)")
			}
			return 2
		}
		if args[0] == "session" {
			state, err := runtimeNamedLookup(*name)
			if err != nil {
				return fail(err)
			}
			return encode(out, errs, state)
		}
		dir := ""
		if *name != "" {
			var err error
			dir, err = runtimeNamedDir(*name, false)
			if err != nil {
				return fail(err)
			}
			*socket = filepath.Join(dir, "control.json")
		}
		unreachable := func(err error) int {
			code := fail(err)
			if dir != "" {
				runtimeNamedStopHint(errs, dir)
			}
			return code
		}
		if !filepath.IsAbs(*socket) || filepath.Base(*socket) != "control.json" {
			fmt.Fprintln(errs, "Usage: mdev stop --name NAME or --socket with an absolute path to control.json")
			return 2
		}
		info, e := os.Stat(filepath.Dir(*socket))
		if e != nil {
			return fail(e)
		}
		if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
			return fail(errors.New("control socket must be in a private session directory"))
		}
		raw, e := runtimeReadBounded(*socket, 1024)
		if e != nil {
			return unreachable(e)
		}
		var descriptor runtimeControl
		if e = json.Unmarshal(raw, &descriptor); e != nil {
			return fail(e)
		}
		if e = runtimeStopControl(ctx, descriptor); e != nil {
			return unreachable(e)
		}
		return encode(out, errs, map[string]any{"stopped": true})
	}
	ctx, stopSignals := signal.NotifyContext(ctx, syscall.SIGTERM, syscall.SIGHUP)
	defer stopSignals()
	binary := f.String("binary", "", "absolute Movian executable (overrides discovery)")
	config := f.String("config", "", "target registry (default with --target: mdev.json)")
	selected := f.String("target", "", "target whose configured runtime and binary may be used")
	launchRuntime := f.String("runtime", "", "runtime for an owned launch: c or movian-go (default: selected target, or c)")
	core := f.String("core", "", "C Movian checkout root, or none for a standalone runtime")
	display := f.String("display", "", "explicit local X11 display for the owned child (e.g. :98)")
	name := f.String("name", "", "named background session")
	useCollector := f.Bool("gdb-collector", false, "launch the owned named C runtime under optional Linux GDB; inventory: "+lifecycleLocations(lifecycleInventory))
	gdbPath := f.String("gdb", "", "explicit GDB executable for --gdb-collector")
	gdbCategories := f.String("gdb-categories", "", "comma-separated lifecycle probe categories")
	allowMissingProbes := f.Bool("allow-missing-probes", false, "allow a partial GDB probe inventory for exploration")
	readyTimeout := f.Duration("ready-timeout", 20*time.Second, "named session readiness budget (default 90s with GDB; up to 2m)")
	bypassACL := f.Bool("bypass-ecmascript-acl", false, "explicitly disable ECMAScript ACL checks for this owned Movian launch only")
	noPreviewHelper := f.Bool("no-preview-helper", false, "do not load the embedded viewpreview helper")
	wipe := f.Bool("wipe", false, "discard the named session profile before starting")
	parse := args[1:]
	namedOwner := len(parse) > 0 && parse[0] == "--named-owner"
	var receipt *os.File
	if namedOwner {
		parse = parse[1:]
		receipt = os.NewFile(3, "named supervisor receipt")
		if receipt == nil {
			return fail(errors.New("missing named supervisor receipt pipe"))
		}
		defer receipt.Close()
		info, err := receipt.Stat()
		if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
			return fail(errors.New("invalid named supervisor receipt pipe"))
		}
		syscall.CloseOnExec(3)
		errs = receipt
	}
	skin := f.String("skin", "", "skin directory")
	libav := f.Bool("libav-log", false, "pass --libav-log")
	language := f.String("language", "", "core UI language (English: en)")
	langDir := f.String("lang-dir", "", "directory used only to validate --language; not passed to the runtime")
	dev := f.String("dev-flags", "", "comma-separated core development settings")
	var plugins, specs protocolList
	f.Var(&specs, "plugin-setting", "PLUGIN:GROUP:KEY=VALUE (repeatable)")
	f.Var(&plugins, "plugin", "plugin dev directory (repeatable)")
	f.Var(&plugins, "p", "plugin dev directory (repeatable)")
	if e := parseRuntimeFlags(f, parse); e != nil {
		if errors.Is(e, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if f.NArg() > 1 || (f.NArg() == 1 && strings.HasPrefix(f.Arg(0), "-")) {
		fmt.Fprintln(errs, "Usage: mdev run [flags] [URL] (put flags before URL)")
		return 2
	}
	if *name != "" && !namePattern.MatchString(*name) {
		fmt.Fprintln(errs, "mdev: --name must be 1 to 64 ASCII letters, digits, dots, underscores or hyphens, starting with a letter or digit")
		return 2
	}
	if *name == "" && (*wipe || namedOwner) {
		fmt.Fprintln(errs, "mdev: --wipe requires --name (named supervisor runs also require --name)")
		return 2
	}
	explicitReadyTimeout, explicitRuntime := false, false
	f.Visit(func(v *flag.Flag) {
		explicitReadyTimeout = explicitReadyTimeout || v.Name == "ready-timeout"
		explicitRuntime = explicitRuntime || v.Name == "runtime"
	})
	if *useCollector && !explicitReadyTimeout {
		*readyTimeout = collectorDefaultReadyTimeout
	}
	if *readyTimeout <= 0 || *readyTimeout > 2*time.Minute {
		fmt.Fprintln(errs, "mdev: --ready-timeout must be >0 and <=2m")
		return 2
	}
	if *name == "" && explicitReadyTimeout {
		fmt.Fprintln(errs, "mdev: --ready-timeout requires --name")
		return 2
	}
	if *display != "" && !x11Display.MatchString(*display) {
		fmt.Fprintln(errs, "mdev: --display must name a local X11 display (e.g. :98)")
		return 2
	}
	if explicitRuntime {
		if *launchRuntime != "c" && *launchRuntime != "movian-go" {
			fmt.Fprintln(errs, "mdev: --runtime must be c or movian-go")
			return 2
		}
		if *binary == "" && *selected == "" {
			fmt.Fprintln(errs, "mdev: --runtime requires --binary or --target")
			return 2
		}
	}
	resolved, standaloneGo, e := runtimeLaunchBinary(*binary, *config, *selected, *core)
	if e != nil {
		return fail(e)
	}
	if explicitRuntime {
		goRuntime := *launchRuntime == "movian-go"
		if *selected != "" && standaloneGo != goRuntime {
			fmt.Fprintln(errs, "mdev: --runtime conflicts with selected target runtime")
			return 2
		}
		standaloneGo = goRuntime
	}
	*binary = resolved
	if *useCollector {
		if runtime.GOOS != "linux" || *name == "" || standaloneGo || *core == "none" {
			return fail(errors.New("--gdb-collector requires Linux and a named, owned C Movian session"))
		}
	} else if *gdbPath != "" || *gdbCategories != "" || *allowMissingProbes {
		return fail(errors.New("--gdb, --gdb-categories and --allow-missing-probes require --gdb-collector"))
	}
	warnings := errs
	if namedOwner {
		// The parent has already reported warnings; this pipe only carries
		// the startup receipt or a startup error.
		warnings = nil
	}
	workdirCore := *core
	if standaloneGo {
		if workdirCore != "" && workdirCore != "none" {
			return fail(errors.New("a movian-go binary does not use a C checkout; omit --core or use --core none"))
		}
		workdirCore = "none"
	}
	workdir, e := runtimeWorkDir(*binary, workdirCore, warnings)
	if e != nil {
		return fail(e)
	}
	if *name != "" && !namedOwner {
		if e := runtimeNamedDetach(ctx, args, out, errs, *readyTimeout, receiptOut); e != nil {
			return fail(e)
		}
		return 0
	}
	for i, p := range plugins {
		absolute, e := filepath.Abs(p)
		if e != nil {
			return fail(e)
		}
		absolute, e = filepath.EvalSymlinks(absolute)
		if e != nil {
			return fail(e)
		}
		st, e := os.Stat(absolute)
		if e != nil {
			return fail(e)
		}
		if !st.IsDir() {
			return fail(errors.New("plugin must be a directory"))
		}
		plugins[i] = absolute
	}
	helper, autoHelper := "", false
	if namedOwner {
		helper = runtimeFindPreviewHelper(plugins)
		autoHelper = helper == "" && !*noPreviewHelper
	}
	if *skin != "" {
		absolute, e := filepath.Abs(*skin)
		if e != nil {
			return fail(e)
		}
		st, e := os.Stat(absolute)
		if e != nil {
			return fail(e)
		}
		if !st.IsDir() {
			return fail(errors.New("skin must be a directory"))
		}
		*skin = absolute
	}
	if *langDir == "" && workdir != "" {
		*langDir = filepath.Join(workdir, "lang")
	}
	plans, e := runtimeSeedPlan(*binary, *language, *langDir, *dev, plugins, specs)
	if e != nil {
		return fail(e)
	}
	var stopConn net.Conn
	stopOK := false
	defer func() {
		if stopConn == nil {
			return
		}
		defer stopConn.Close()
		if stopOK {
			_ = stopConn.SetWriteDeadline(time.Now().Add(time.Second))
			_, _ = io.WriteString(stopConn, "stopped\n")
		}
	}()
	var root string
	var lock *os.File
	if namedOwner {
		root, e = runtimeNamedDir(*name, true)
		if e != nil {
			return fail(e)
		}
		lock, e = runtimeNamedAcquire(root)
		if e != nil {
			return fail(e)
		}
		defer lock.Close()
	} else {
		root, e = os.MkdirTemp("", "mdev-session-")
		if e != nil {
			return fail(e)
		}
	}
	persistent, cache, socket, log := filepath.Join(root, "persistent"), filepath.Join(root, "cache"), filepath.Join(root, "control.json"), filepath.Join(root, "movian.log")
	published := false
	defer func() {
		cleanup := cache
		if !published && !namedOwner {
			cleanup = root
		}
		if err := os.RemoveAll(cleanup); err != nil {
			fmt.Fprintln(errs, "mdev: could not clean session:", err)
		}
	}()
	if namedOwner {
		for _, p := range []string{cache, socket, log, filepath.Join(root, "session.json")} {
			if err := os.RemoveAll(p); err != nil {
				return fail(err)
			}
		}
		if *wipe {
			if err := os.RemoveAll(persistent); err != nil {
				return fail(err)
			}
		}
	}
	for _, d := range []string{persistent, cache} {
		if e = runtimePrivateDir(d); e != nil {
			return fail(e)
		}
	}
	if autoHelper {
		helper, e = runtimeWritePreviewHelper(cache)
		if e != nil {
			return fail(fmt.Errorf("prepare embedded viewpreview helper: %w", e))
		}
	}
	previewStage := ""
	if helper != "" {
		previewStage, e = runtimeMakePreviewStage(persistent)
		if e != nil {
			return fail(fmt.Errorf("prepare viewpreview storage: %w", e))
		}
		defer os.RemoveAll(previewStage)
	}
	var witness string
	if namedOwner {
		var sessionEntropy [16]byte
		if _, e = rand.Read(sessionEntropy[:]); e != nil {
			return fail(e)
		}
		witness = hex.EncodeToString(sessionEntropy[:])
		if namedUsesSystemName {
			plans["settings/netinfo"] = map[string]any{"sysname": "mdev-" + witness}
		}
	}
	if e = runtimeWriteSeeds(persistent, plans); e != nil {
		return fail(e)
	}
	listener, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		return fail(e)
	}
	defer listener.Close()
	var entropy [32]byte
	if _, e = rand.Read(entropy[:]); e != nil {
		return fail(e)
	}
	descriptor := runtimeControl{Address: listener.Addr().String(), Token: hex.EncodeToString(entropy[:])}
	data, e := json.Marshal(descriptor)
	if e != nil {
		return fail(e)
	}
	if e = os.WriteFile(socket, data, 0600); e != nil {
		return fail(e)
	}
	defer os.Remove(socket)
	expectedRequest := []byte(descriptor.request())
	logFile, e := os.OpenFile(log, os.O_WRONLY|os.O_EXCL|os.O_CREATE, 0600)
	if e != nil {
		return fail(e)
	}
	defer logFile.Close()
	// Both the C launcher and Movian Go 8.4.6 parse these options.
	argv := []string{"-d", "--disable-upgrades", "--persistent", persistent, "--cache", cache}
	for _, plugin := range plugins {
		argv = append(argv, "-p", plugin)
	}
	if autoHelper {
		argv = append(argv, "-p", helper)
	}
	if *skin != "" {
		argv = append(argv, "--skin", *skin)
	}
	if *libav {
		argv = append(argv, "--libav-log")
	}
	if *bypassACL {
		argv = append(argv, "--bypass-ecmascript-acl")
	}
	if f.NArg() == 1 {
		argv = append(argv, f.Arg(0))
	}
	process := exec.Command(*binary, argv...)
	var collectorDir, debuggerStart string
	var debuggerPID int
	if *useCollector {
		reference, _, err := resolveCore(workdir)
		if err != nil {
			return fail(fmt.Errorf("--gdb-collector requires a C checkout with %s: %w", lifecycleLocations(lifecycleInventory), err))
		}
		if _, err = resolveLifecycleArtifact(reference, lifecycleInventory); err != nil {
			return fail(fmt.Errorf("--gdb-collector: %w", err))
		}
		collectorDir, err = os.MkdirTemp(root, "collector-")
		if err != nil {
			return fail(err)
		}
		process, err = collectorCommand(*gdbPath, reference, collectorDir, witness,
			append([]string{*binary}, argv...), *gdbCategories)
		if err != nil {
			_ = os.RemoveAll(collectorDir) // fresh private directory; no debugger has run yet
			return fail(fmt.Errorf("lifecycle collector: %w", err))
		}
	}
	process.Dir = workdir
	if *display != "" {
		// Explicitly selected Xvfb must win over an ambient Wayland socket.
		// Set GLFW's selector even for --binary, whose runtime is unknown.
		process.Env = runtimeX11Environment(process.Environ(), *display)
	}
	// Both runtimes' Linux development hooks are process-local. Do not
	// change the host ptrace policy or the environment of attached targets.
	if runtime.GOOS == "linux" {
		process.Env = append(process.Environ(), "MOVIAN_MDEV_ALLOW_GDB=1")
	}
	process.Stdout, process.Stderr = logFile, logFile
	// Separate group so terminal Ctrl-C reaches this supervisor once, which
	// then directs shutdown to its own child process.
	process.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if lock != nil {
		// If this supervisor is killed unexpectedly, the child still holds
		// the same flock until it exits. It must not close this inherited
		// descriptor or pass it to a helper that outlives the process.
		process.ExtraFiles = []*os.File{lock}
	}
	if e = ctx.Err(); e != nil {
		if collectorDir != "" {
			_ = os.RemoveAll(collectorDir)
		}
		return fail(e)
	}
	if e = process.Start(); e != nil {
		if collectorDir != "" {
			_ = os.RemoveAll(collectorDir) // fresh and still unstarted
		}
		return fail(e)
	}
	var procStart string
	pid := process.Process.Pid
	processStart, pinInferior, awaitCollector, acknowledge := namedProcessStart, gdbPinOwnedPID, collectorReady, collectorAcknowledge
	if ops, ok := ctx.Value(runtimeCollectorFixtureKey{}).(runtimeCollectorFixtureOps); ok {
		if ops.start != nil {
			processStart = ops.start
		}
		if ops.pin != nil {
			pinInferior = ops.pin
		}
		if ops.ready != nil {
			awaitCollector = ops.ready
		}
		if ops.ack != nil {
			acknowledge = ops.ack
		}
	}
	if namedOwner {
		// Sample our still-unreaped child; Linux cannot reuse its PID yet.
		procStart = processStart(pid)
	}
	var launchReadyCtx context.Context
	startupBegan := time.Now()
	if namedOwner {
		var cancel context.CancelFunc
		launchReadyCtx, cancel = context.WithTimeout(ctx, *readyTimeout)
		defer cancel()
	}
	// Track the exact GDB child separately from the inferior it launched.
	// The ordinary path still signals only exec.Cmd's direct child.
	wait := make(chan error, 1)
	waitDone := make(chan struct{})
	go func() {
		err := process.Wait()
		if collectorDir != "" {
			exitCode, debuggerSignal := -1, ""
			if process.ProcessState != nil {
				exitCode = process.ProcessState.ExitCode()
				if ws, ok := process.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
					debuggerSignal = ws.Signal().String()
				}
			}
			if e := collectorRecordExit(collectorDir, witness, exitCode, debuggerSignal); e != nil && err == nil {
				err = fmt.Errorf("retain GDB exit evidence: %w", e)
			}
		}
		close(waitDone)
		wait <- err
	}()
	var inferiorSignal func(syscall.Signal) error
	var closeInferior func()
	signalInferior := func(sig syscall.Signal) error {
		if inferiorSignal == nil {
			if collectorDir != "" {
				return errors.New("collector did not establish inferior ownership")
			}
			return process.Process.Signal(sig)
		}
		if procStart == "" || processStart(pid) != procStart {
			return os.ErrProcessDone
		}
		return inferiorSignal(sig)
	}
	if collectorDir != "" {
		defer func() {
			// Error returns and interrupted startup clean up the witnessed
			// inferior (if known), and only this GDB exec.Cmd. Never signal
			// a PID learned solely from an unverified control file.
			delay := collectorUnackedGrace // allow unacknowledged pre-main bridge to reap its own inferior
			if inferiorSignal != nil {
				_ = signalInferior(syscall.SIGKILL)
				closeInferior()
				delay = time.Second
			}
			select {
			case <-waitDone:
			case <-time.After(delay):
				_ = process.Process.Kill()
				<-waitDone
			}
			if err := collectorPrune(root, collectorDir); err != nil {
				fmt.Fprintln(errs, "mdev: prune collector artifacts:", err)
			}
		}()
		identity, err := awaitCollector(launchReadyCtx, collectorDir, witness, pid)
		if err != nil {
			return fail(fmt.Errorf("GDB did not establish an owned inferior; inspect %s: %w", log, err))
		}
		wantStart := strconv.FormatUint(identity.InferiorStart, 10)
		send, closeFD, err := pinInferior(identity.InferiorPID)
		if err != nil {
			return fail(fmt.Errorf("GDB collector needs a working Linux pidfd for its inferior: %w", err))
		}
		if identity.GDBPID != pid || identity.InferiorStart == 0 || identity.GDBStart == 0 ||
			processStart(identity.InferiorPID) != wantStart || strconv.FormatUint(identity.GDBStart, 10) != procStart {
			closeFD()
			return fail(errors.New("GDB/inferior identity changed after readiness"))
		}
		debuggerPID, debuggerStart = pid, procStart
		inferiorSignal, closeInferior, pid, procStart = send, closeFD, identity.InferiorPID, wantStart
		if err := acknowledge(collectorDir, identity, *allowMissingProbes); err != nil {
			return fail(fmt.Errorf("acknowledge pinned GDB inferior: %w", err))
		}
	}
	request := make(chan net.Conn, 1)
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		for {
			conn, e := listener.Accept()
			if e != nil {
				return
			}
			conn.SetReadDeadline(time.Now().Add(time.Second))
			b := make([]byte, len(expectedRequest))
			_, e = io.ReadFull(conn, b)
			if e != nil || subtle.ConstantTimeCompare(b, expectedRequest) != 1 {
				conn.Close()
				continue
			}
			select {
			case request <- conn:
			case <-closed:
				conn.Close()
			}
			return
		}
	}()
	status := 0
	if namedOwner {
		s := runtimeNamedState{CollectorDir: collectorDir, GDBPID: debuggerPID, GDBStart: debuggerStart, ProcStart: procStart, Witness: witness, Plugins: plugins, PreviewHelper: helper, PreviewStage: previewStage, MovianGo: standaloneGo, Name: *name, Profile: persistent, Log: log, Socket: socket, PID: pid, Started: true, LeaseHeld: true}
		readyCtx, cancel := context.WithCancel(launchReadyCtx)
		defer cancel()
		tick := time.NewTicker(100 * time.Millisecond)
		readinessFailure := "HTTP port discovery: no port in runtime log or owned listener probe"
	waitPort:
		for {
			s.Port = runtimeNamedPort(readyCtx, log, pid)
			if s.Port > 0 {
				break
			}
			select {
			case e = <-wait:
				tick.Stop()
				return fail(fmt.Errorf("Movian exited before named session was ready: %v", e))
			case <-ctx.Done():
				status = 1
				break waitPort
			case stopConn = <-request:
				fmt.Fprintln(errs, "mdev: named startup stopped")
				break waitPort
			case <-readyCtx.Done():
				if ctx.Err() != nil {
					status = 1
				}
				break waitPort
			case <-tick.C:
			}
		}
		tick.Stop()
		if status == 0 && stopConn == nil {
			// Publish private identity first so readiness uses exactly the
			// same witnessed HTTP path as subsequent named commands.
			if e = runtimeNamedSave(root, s); e != nil {
				status = fail(e)
			} else if s.Port > 0 && readyCtx.Err() != nil {
				readinessFailure = "HTTP port discovered, but no time left for the UI probe"
			} else if s.Port > 0 {
				route := "page:home"
				if f.NArg() == 1 {
					route = f.Arg(0)
				}
				result := make(chan string, 1)
				go func() { result <- runtimeWaitNamedReady(readyCtx, *name, route) }()
				select {
				case readinessFailure = <-result:
					s.Ready = readinessFailure == ""
				case e = <-wait:
					cancel()
					<-result
					return fail(fmt.Errorf("Movian exited before named session was ready: %v", e))
				case <-ctx.Done():
					status = 1
					cancel()
					<-result
				case stopConn = <-request:
					fmt.Fprintln(errs, "mdev: named startup stopped")
					cancel()
					<-result
				}
				if s.Ready {
					if e = runtimeNamedSave(root, s); e != nil {
						status = fail(e)
					}
				}
			}
			if status == 0 && stopConn == nil {
				// A vanished caller must not tear down the owned runtime.
				private := s
				private.Plugins, private.PreviewStage = nil, ""
				_ = encode(receipt, io.Discard, runtimeNamedReceipt{
					runtimeNamedState: private, Control: descriptor,
					ReadinessFailure: readinessFailure, StartupElapsed: time.Since(startupBegan),
				})
			}
		}
		cancel()
		if status == 0 {
			_ = receipt.Close()
			errs = io.Discard
			if stopConn == nil && s.Port == 0 {
				// Return a started session even if UI initialization was slow.
				// Keep discovering under the same owned-child lifetime; a
				// subsequent lookup can then pick up a late listener.
				portCtx, cancelPort := context.WithTimeout(ctx, 30*time.Second)
				done := make(chan struct{})
				defer func() { cancelPort(); <-done }()
				go func(state runtimeNamedState) {
					defer close(done)
					for runtimeSleep(portCtx, 500*time.Millisecond) == nil {
						state.Port = runtimeNamedPort(portCtx, log, state.PID)
						if state.Port > 0 {
							_ = runtimeNamedSave(root, state)
							return
						}
					}
				}(s)
			}
		}
	} else {
		status = encode(out, errs, map[string]any{"started": true, "ready_verified": false, "log": log, "socket": socket, "profile": persistent})
	}
	published = status == 0
	if published && stopConn == nil {
		select {
		case e = <-wait:
			if collectorDir != "" && processStart(pid) == procStart {
				_ = signalInferior(syscall.SIGKILL)
				return fail(errors.New("GDB exited before its owned inferior was confirmed gone"))
			}
			if e != nil {
				return fail(e)
			}
			return 0
		case <-ctx.Done():
		case stopConn = <-request:
		}
	}
	if e = signalInferior(syscall.SIGINT); e != nil && !errors.Is(e, os.ErrProcessDone) {
		status = fail(e)
	}
	select {
	case <-wait:
		if collectorDir != "" && processStart(pid) == procStart {
			_ = signalInferior(syscall.SIGKILL)
			return fail(errors.New("GDB exited before its owned inferior was confirmed gone"))
		}
		stopOK = status == 0
		return status
	case <-time.After(5 * time.Second):
		_ = signalInferior(syscall.SIGKILL)
		if collectorDir != "" {
			select {
			case <-waitDone:
			case <-time.After(2 * time.Second):
				_ = process.Process.Kill()
			}
		}
		<-wait
		if collectorDir != "" && processStart(pid) == procStart {
			return fail(errors.New("GDB stopped but its owned inferior was not confirmed gone"))
		}
		stopOK = status == 0
		return status
	}
}

// Reuse stop's token protocol. A receipt captured from the launching
// supervisor can never stop a different session that later reuses a name.
func runtimeStopControl(ctx context.Context, descriptor runtimeControl) error {
	host, port, err := net.SplitHostPort(descriptor.Address)
	token, tokenErr := hex.DecodeString(descriptor.Token)
	if err != nil || host != "127.0.0.1" || port == "" || tokenErr != nil || len(token) != 32 {
		return errors.New("invalid private loopback control descriptor")
	}
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", descriptor.Address)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(16 * time.Second))
	if _, err = io.WriteString(conn, descriptor.request()); err != nil {
		return err
	}
	reply, err := io.ReadAll(io.LimitReader(conn, 128))
	if err != nil {
		return err
	}
	if string(reply) != "stopped\n" {
		return errors.New("supervisor did not confirm stop")
	}
	return nil
}
