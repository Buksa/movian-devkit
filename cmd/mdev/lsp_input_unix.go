//go:build unix

package main

import (
	"os"
	"syscall"
)

func lspOpenInput(path string) (*os.File, error) {
	// A FIFO that replaces a regular file between stat and open must not block.
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}
