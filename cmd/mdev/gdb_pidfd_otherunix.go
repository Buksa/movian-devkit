//go:build unix && !linux

package main

import (
	"errors"
	"syscall"
)

func gdbPinOwnedPID(int) (func(syscall.Signal) error, func(), error) {
	return nil, nil, errors.New("GDB pidfd ownership requires Linux")
}
