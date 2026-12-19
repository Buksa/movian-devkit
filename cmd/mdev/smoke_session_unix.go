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

func smokeNamedSession(ctx context.Context, a attachOptions, options smokeLaunch, plugins []string) (attachedTarget, func() error, error) {
	live, err := smokeNamedLive(a.session)
	if err != nil {
		return attachedTarget{}, nil, err
	}
	if live {
		t, err := a.resolve(ctx)
		return t, nil, err
	}
	// Resolve the launcher using the same rules as run. A C checkout can
	// supply smoke definitions/assets for Go without becoming its cwd.
	_, goRuntime, err := runtimeLaunchBinary(options.binary, options.config, options.target, options.core)
	if err != nil {
		return attachedTarget{}, nil, err
	}
	args := []string{"run", "--name", a.session}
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
