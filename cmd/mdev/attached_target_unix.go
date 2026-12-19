//go:build unix

package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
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
		PreviewHelper: state.PreviewHelper, PreviewStage: state.PreviewStage, Profile: state.Profile, sessionWitness: state.Witness,
		previewLock: func() (io.Closer, error) {
			if err := check(); err != nil {
				return nil, err
			}
			if err := runtimeValidatePreviewStage(state.Profile, state.PreviewStage); err != nil {
				return nil, err
			}
			return runtimeLockPreviewStage(state.PreviewStage)
		},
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

func runtimeLockPreviewStage(stage string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(stage, "preview.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			err = errors.New("another preview is running in this session; retry after it finishes")
		}
		return nil, err
	}
	return f, nil
}
