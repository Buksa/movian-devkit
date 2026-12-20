//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestLSPNonregularInputDoesNotBlock(t *testing.T) {
	mkfifo, err := exec.LookPath("mkfifo")
	if err != nil {
		t.Skip("mkfifo is unavailable")
	}
	p := filepath.Join(t.TempDir(), "not-regular")
	if b, err := exec.Command(mkfifo, p).CombinedOutput(); err != nil {
		t.Fatalf("could not create nonregular fixture: %v: %s", err, b)
	}
	ch := make(chan error, 1)
	go func() {
		f, err := lspOpenInput(p)
		if err == nil {
			f.Close()
		}
		ch <- err
	}()
	select {
	case err := <-ch:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("opening a nonregular input with no writer blocked")
	}
	if f, err := lspOpenRegular(p, 1024); err == nil {
		f.Close()
		t.Fatal("regular-file reader accepted a nonregular input")
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	lspTestFile(t, p, "ok", 0600)
	if b, err := lspReadRegular(p, 1024); err != nil || string(b) != "ok" {
		t.Fatalf("regular input not accepted: %q, %v", b, err)
	}
}
