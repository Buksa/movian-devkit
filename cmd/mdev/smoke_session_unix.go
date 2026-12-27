//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func smokeNamedLive(name string) (bool, error) {
	dir, err := runtimeNamedDir(name, false)
	if err == nil {
		var held bool
		held, err = runtimeNamedLeaseHeld(dir)
		if err == nil {
			return held, nil
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func smokeNamedSession(ctx context.Context, a attachOptions, options smokeLaunch, plugins []string, diagnosis *smokeDiagnosticTarget) (attachedTarget, func() error, error) {
	live, err := smokeNamedLive(a.session)
	if err != nil {
		return attachedTarget{}, nil, err
	}
	var goRuntime bool
	if !live || (options.runtime != "" && options.target != "") {
		// A C checkout can supply smoke definitions/assets for Go without
		// becoming its cwd. Resolve the target even on reuse when an
		// explicit label could conflict with it.
		_, goRuntime, err = runtimeLaunchBinary(options.binary, options.config, options.target, options.core)
		if err != nil {
			return attachedTarget{}, nil, err
		}
		if options.runtime != "" {
			explicitGo := options.runtime == "movian-go"
			if options.target != "" && goRuntime != explicitGo {
				return attachedTarget{}, nil, errors.New("--runtime conflicts with selected target runtime")
			}
			goRuntime = explicitGo
		}
	}
	if live {
		t, err := a.resolve(ctx)
		if err == nil {
			s, e := runtimeNamedPrivateLookup(a.session)
			if e == nil && s.Witness == t.sessionWitness {
				*diagnosis = smokeNamedDiagnostic(s, options.debugger)
				if options.collector && !diagnosis.gdb.Collector {
					return t, nil, errors.New("existing named session is not a collector; it was left running; use a fresh --name")
				}
			}
		}
		return t, nil, err
	}
	args := []string{"run", "--name", a.session}
	if options.runtime != "" {
		args = append(args, "--runtime", options.runtime)
	}
	if options.display != "" {
		args = append(args, "--display", options.display)
	}
	if options.allowDesktop {
		args = append(args, "--allow-desktop")
	}
	if options.collector {
		args = append(args, "--gdb-collector")
		if options.debugger != "" {
			args = append(args, "--gdb", options.debugger)
		}
	}
	if goRuntime {
		args = append(args, "--core", "none")
	} else if options.core != "" {
		args = append(args, "--core", options.core)
	}
	if options.binary != "" {
		args = append(args, "--binary", options.binary)
	}
	if options.target != "" {
		args = append(args, "--target", options.target)
	}
	if options.config != "" {
		args = append(args, "--config", options.config)
	}
	for _, plugin := range plugins {
		args = append(args, "-p", plugin)
	}

	var receipt runtimeNamedReceipt
	var diagnostics bytes.Buffer
	code := runRuntimeSessionWithReceipt(ctx, args, io.Discard, &diagnostics, &receipt)
	var cleanup func() error
	if receipt.Witness != "" {
		*diagnosis = smokeNamedDiagnostic(receipt.runtimeNamedState, options.debugger)
		cleanup = func() error {
			// Never stop by looking up a live name. If it now refers to a
			// different session, leave it alone; if ours remains, the
			// original private control token is the only authority used.
			state, err := runtimeNamedRead(filepath.Dir(receipt.Socket))
			if err == nil && state.Witness != receipt.Witness {
				return nil
			}
			stopCtx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
			defer cancel()
			err = runtimeStopControl(stopCtx, receipt.Control)
			if err != nil {
				if live, probeErr := smokeNamedLive(a.session); probeErr == nil && !live {
					return nil
				}
			}
			return err
		}
	}
	if code != 0 {
		return attachedTarget{}, cleanup, fmt.Errorf("auto-start session %q: %s", a.session, strings.TrimSpace(diagnostics.String()))
	}
	if !receipt.Ready {
		return attachedTarget{}, cleanup, fmt.Errorf("auto-start session %q did not verify UI readiness; see %s", a.session, receipt.Log)
	}
	t, err := a.resolve(ctx)
	if err == nil && t.sessionWitness != receipt.Witness {
		err = errors.New("smoke session changed after startup; refusing to use the replacement")
	}
	return t, cleanup, err
}

func smokeNamedDiagnostic(s runtimeNamedState, debugger string) smokeDiagnosticTarget {
	marked := s.CollectorDir != "" || s.GDBPID != 0 || s.GDBStart != ""
	controlDir := filepath.Dir(s.Socket)
	if marked {
		controlDir = s.CollectorDir
	}
	return smokeDiagnosticTarget{
		stateDir: controlDir, logPath: s.Log,
		gdb: gdbWedgeTarget{
			PID: s.PID, Start: s.ProcStart, Collector: marked, SessionID: s.Witness,
			GDBPID: s.GDBPID, GDBStart: s.GDBStart, Debugger: debugger,
		},
		verify: func() error {
			now, err := runtimeNamedPrivateLookup(s.Name)
			if err != nil {
				return err
			}
			if !now.LeaseHeld || !now.Started || s.Witness == "" || now.Witness != s.Witness ||
				now.PID != s.PID || now.ProcStart != s.ProcStart || now.CollectorDir != s.CollectorDir ||
				now.GDBPID != s.GDBPID || now.GDBStart != s.GDBStart {
				return errors.New("named diagnostic session has lost its original ownership witness")
			}
			return nil
		},
	}
}
