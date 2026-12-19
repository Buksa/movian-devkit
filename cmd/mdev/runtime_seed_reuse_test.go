//go:build unix

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeSeedsPreserveExistingProfile(t *testing.T) {
	d := t.TempDir()
	if err := os.Mkdir(filepath.Join(d, "settings"), 0700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(d, "settings", "dev")
	if err := os.WriteFile(p, []byte(`{"keep":9007199254740993,"selected":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	plan := map[string]map[string]any{"settings/dev": {"selected": 1}}
	if err := runtimeWriteSeeds(d, plan); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(p)
	if err != nil || string(got) != `{"keep":9007199254740993,"selected":1}` {
		t.Fatalf("expected only the specified override, got %q (%v)", got, err)
	}
	outside := filepath.Join(t.TempDir(), "unrelated")
	if err := os.WriteFile(outside, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, p); err != nil {
		t.Fatal(err)
	}
	if err := runtimeWriteSeeds(d, plan); err == nil {
		t.Fatal("followed seed symlink")
	}
	if b, err := os.ReadFile(outside); err != nil || string(b) != "{}" {
		t.Fatalf("changed outside profile: %q (%v)", b, err)
	}
}
