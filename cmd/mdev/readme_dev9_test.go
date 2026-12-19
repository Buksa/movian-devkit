package main

import (
	"os"
	"strings"
	"testing"
)

func TestDev9READMEQuickStart(t *testing.T) {
	raw, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, ok := strings.Cut(string(raw), "## Quick start\n")
	quick, _, end := strings.Cut(after, "\n## Targets and witnesses")
	if !ok || !end || strings.Contains(string(raw), "Version 0.1 implements a read-only") {
		t.Fatal("README does not describe the native DevKit")
	}
	for _, want := range []string{"movian-plugin-sdk", "movian-devkit/releases", "run --name", "preview --name", "reload --name", "watch --name", "movian-go"} {
		if !strings.Contains(quick, want) {
			t.Errorf("quick start omits %q", want)
		}
	}
}
