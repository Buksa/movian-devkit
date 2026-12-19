package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimePreviewDeltaAfterLargeLog(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "movian.log")
	f, err := os.Create(log)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := f.Truncate(16 << 20); err != nil {
		t.Fatal(err)
	}
	before, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	want := "GLW fresh render\n"
	if _, err := f.WriteAt([]byte(want), before.Size()); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := smokeLogDelta(log, before); err != nil || got != want {
		t.Fatalf("delta=%q, %v", got, err)
	}
	if err := os.Rename(log, log+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, []byte(want), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := smokeLogDelta(log, before); err == nil {
		t.Fatal("accepted rotated log")
	}
}
