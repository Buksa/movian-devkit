//go:build !unix

package main

import "os"

func lspOpenInput(path string) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, &os.PathError{Op: "open regular file", Path: path, Err: os.ErrInvalid}
	}
	return os.Open(path)
}
