//go:build unix

package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
)

func resolveNamedTarget(name string) (attachedTarget, error) {
	dir, err := runtimeNamedDir(name, false)
	if err != nil {
		return attachedTarget{}, err
	}
	read := func() (runtimeNamedState, error) {
		held, err := runtimeNamedLeaseHeld(dir)
		if err != nil {
			return runtimeNamedState{}, err
		}
		if !held {
			return runtimeNamedState{}, fmt.Errorf("named session %q no longer holds its lease", name)
		}
		return runtimeNamedRead(dir)
	}
	state, err := read()
	if err != nil {
		return attachedTarget{}, err
	}
	token, err := hex.DecodeString(state.Witness)
	if err != nil || len(token) != 16 || state.Name != name || !state.Started || state.Log != filepath.Join(dir, "movian.log") {
		return attachedTarget{}, errors.New("no valid identity witness; restart this named session with this mdev")
	}
	if state.Port < 1 || state.Port > 65535 {
		return attachedTarget{}, errors.New("named session has no verified port yet; retry after Movian starts")
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(state.Port))
	check := func() error {
		now, err := read()
		if err != nil {
			return err
		}
		if now.Witness != state.Witness || now.Port != state.Port || now.Name != name || now.PID != state.PID || now.ProcStart != state.ProcStart {
			return errors.New("named session changed; rerun the command for the new session")
		}
		return nil
	}
	expect := ""
	if namedUsesSystemName {
		expect = "mdev-" + state.Witness
	}
	runtime := ""
	if state.MovianGo {
		runtime = "movian-go"
	}
	return attachedTarget{
		PreviewHelper: state.PreviewHelper, PreviewStage: state.PreviewStage, Profile: state.Profile,
		Name: name, Log: state.Log, Plugins: state.Plugins,
		target: target{Runtime: runtime, URL: "http://" + address, ExpectedSystemName: expect},
		check:  check,
		dial: func(ctx context.Context, network, dest string) (net.Conn, error) {
			if network != "tcp" || dest != address {
				return nil, errors.New("named sessions only dial their own loopback endpoint")
			}
			return dialNamedRuntime(ctx, address, state, check)
		},
	}, nil
}
