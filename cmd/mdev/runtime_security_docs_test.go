package main

import (
	"os"
	"strings"
	"testing"
)

func TestDev6NonLinuxWitnessWarning(t *testing.T) {
	b, err := os.ReadFile("../../README.md")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.Join(strings.Fields(string(b)), " ")
	for _, warning := range []string{
		"Any local process with access to Movian's loopback API can read this System name.",
		"not an authentication secret",
		"do not prevent deliberate local impersonation",
	} {
		if !strings.Contains(doc, warning) {
			t.Errorf("README missing non-Linux witness warning: %s", warning)
		}
	}
}
