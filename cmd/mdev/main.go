package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"time"
)

const version = "0.2.0-dev.28"

const usage = `mdev ` + version + `
Usage:
  mdev doctor --config FILE --target NAME
  mdev probe (--name NAME | --config FILE --target NAME)
  mdev prop --config FILE --target NAME [--allow-unverified] global/PATH
  mdev legacy --config FILE --target NAME [--allow-desktop] -- [ARG...]
  mdev core [--core DIR]
  mdev core-doctor [--core DIR]
  mdev run|stop|session [options]
  mdev open|key|shot|props|log|reload|watch|preview [options]
  mdev viewdoc|types|typefloor [options]
  mdev check views|js [options] [FILES...]
  mdev agent|diag|stpp|smoke|lsp|metadata [command/options]
  mdev gdb capture|analyze|scenario [options]
  mdev x11 key|move|drag|wheel [options]
  mdev --version

Runtime controls use an owned --name session or an explicit configured target. doctor validates
configuration without connecting; probe checks read-only HTTP properties.
prop requires a configured property witness unless --allow-unverified is
explicitly supplied. Use -h for command options.

An agent may start a player only on a private Xvfb display (--display :N or
DISPLAY); --allow-desktop lifts this. Nothing changes for a person.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	usageError := func(err error) int { fmt.Fprintln(stderr, "mdev:", err); return 2 }
	fail := func(err error) int { fmt.Fprintln(stderr, "mdev:", err); return 1 }
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	for _, dispatch := range []func(context.Context, []string, io.Writer, io.Writer) (int, bool){
		runSDKCommand, runProtocolCommand, runSmokeCommand, runMetadataCommand,
	} {
		if code, handled := dispatch(ctx, args, stdout, stderr); handled {
			return code
		}
	}
	if code, handled := runLSPCommand(ctx, args, stdin, stdout, stderr); handled {
		return code
	}
	switch args[0] {
	case "gdb":
		return runGDBCommand(ctx, args[1:], stdout, stderr)
	case "check":
		return runCheck(ctx, args[1:], stdout, stderr)
	case "run", "stop", "session":
		return runRuntimeSession(ctx, args, stdout, stderr)
	case "open", "key", "shot", "props", "log", "reload":
		return runRuntime(ctx, args, stdout, stderr)
	case "watch", "preview":
		return runRuntimeViews(ctx, args, stdout, stderr)
	case "x11":
		return runX11(ctx, args, stdout, stderr)
	case "core", "core-doctor":
		return runCoreCommand(args, stdout, stderr)
	case "-h", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	case "--version", "version":
		if len(args) != 1 {
			return usageError(errors.New("version takes no arguments"))
		}
		fmt.Fprintln(stdout, version)
		return 0
	case "doctor", "probe", "prop", "legacy":
	default:
		return usageError(fmt.Errorf("unknown command %q; see mdev --help", args[0]))
	}
	cmd := args[0]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	var selection attachOptions
	selection.flags(fs, cmd == "probe")
	timeout := 5 * time.Second
	unverified, allowDesktop := false, false
	if cmd == "legacy" {
		fs.BoolVar(&allowDesktop, "allow-desktop", false, "let an agent's legacy executable open windows on the desktop")
	}
	if cmd == "probe" || cmd == "prop" {
		fs.DurationVar(&timeout, "timeout", timeout, "total HTTP operation deadline (maximum 30s)")
	}
	if cmd == "prop" {
		fs.BoolVar(&unverified, "allow-unverified", false, "allow read without a configured matching property witness")
	}
	parse, delegateArgs := args[1:], []string(nil)
	if cmd == "legacy" {
		for i, arg := range parse {
			if arg == "--" {
				parse, delegateArgs = parse[:i], parse[i+1:]
				break
			}
		}
	}
	if err := fs.Parse(parse); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if err := namedSelectorConflict(fs); err != nil {
		return usageError(err)
	}
	if timeout <= 0 || timeout > 30*time.Second {
		return usageError(errors.New("--timeout must be greater than 0 and no more than 30s"))
	}
	if cmd == "prop" {
		if fs.NArg() != 1 || !validPropPath(fs.Arg(0)) {
			return usageError(errors.New("prop requires a valid global/... property path"))
		}
	} else if fs.NArg() != 0 {
		return usageError(errors.New("unexpected arguments; legacy arguments must follow --"))
	}
	if cmd == "legacy" && delegateArgs == nil {
		return usageError(errors.New("legacy requires -- before delegated arguments"))
	}
	t, err := selection.resolve(ctx)
	if err != nil {
		return usageError(err)
	}
	if cmd == "legacy" {
		if t.LegacyExecutable == "" {
			return usageError(errors.New("target does not configure legacy_executable"))
		}
		self, err := os.Executable()
		if err == nil {
			selfInfo, selfErr := os.Stat(self)
			exeInfo, exeErr := os.Stat(t.LegacyExecutable)
			if selfErr == nil && exeErr == nil && os.SameFile(selfInfo, exeInfo) {
				return usageError(errors.New("legacy_executable points to this mdev"))
			}
		}
		// Pass the original spelling so a shim that uses argv[0] for its
		// own location can retain its normal behavior.
		// A terminal interrupt is delivered to the child as well. Do not
		// turn cancellation of the parent context into SIGKILL of the child:
		// the delegated executable is responsible for its own cleanup.
		p := exec.Command(t.LegacyExecutable, delegateArgs...)
		p.Stdin, p.Stdout, p.Stderr = stdin, stdout, stderr
		// mdev cannot tell an attach from a start here, so it takes the
		// desktop away instead of refusing the command.
		if agentVariable() != "" && !allowDesktop {
			display, err := playerDisplay("", false)
			if err != nil {
				fmt.Fprintln(stderr, "mdev: an agent runs mdev, so the legacy executable gets no desktop display. If it starts a player:\n"+privateDisplayHint())
			}
			p.Env = runtimeX11Environment(p.Environ(), display)
		}
		if err := p.Run(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code := exit.ExitCode()
				// Windows may report Ctrl-C as STATUS_CONTROL_C_EXIT, not
				// as a signal. On Unix a signaled child is not a normal exit.
				if !exit.Exited() || (runtime.GOOS == "windows" && uint32(code) == 0xc000013a) {
					return 130
				}
				return code
			}
			return fail(fmt.Errorf("legacy executable: %w", err))
		}
		return 0
	}
	if cmd == "doctor" {
		return encode(stdout, stderr, map[string]any{
			"target": t.Name, "runtime": t.Runtime, "configured_url": t.URL,
			"property_witness_configured": t.hasWitness(),
			"legacy_configured":           t.LegacyExecutable != "",
			"native_http_candidate":       t.URL != "",
			"connection_attempted":        false,
		})
	}
	if t.URL == "" {
		return usageError(errors.New("native commands require a configured url"))
	}
	if cmd == "prop" && !t.hasWitness() && !unverified {
		return usageError(errors.New("configure expected_properties or expected_system_name, or explicitly pass --allow-unverified"))
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c := t.client()
	defer c.CloseIdleConnections()
	status, err := c.probe(ctx, t.Name, t.target)
	if err != nil {
		return fail(err)
	}
	if cmd == "probe" {
		return encode(stdout, stderr, status)
	}
	p, err := c.prop(ctx, t.URL, fs.Arg(0))
	if err != nil {
		return fail(err)
	}
	if !p.hasValue() && !p.isDirectory() {
		return fail(fmt.Errorf("property %q is empty or has no readable value", fs.Arg(0)))
	}
	p.Path = fs.Arg(0)
	if !status.RuntimeAttested {
		fmt.Fprintln(stderr, "mdev: property returned by the configured endpoint; physical device and Movian runtime are not authenticated")
	}
	return encode(stdout, stderr, p)
}

func encode(stdout, stderr io.Writer, result any) int {
	e := json.NewEncoder(stdout)
	e.SetEscapeHTML(false)
	if err := e.Encode(result); err != nil {
		fmt.Fprintln(stderr, "mdev: write result:", err)
		return 1
	}
	return 0
}
