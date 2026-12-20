package main

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"testing"
)

func TestVersionMatchesPortLedger(t *testing.T) {
	ledger, err := os.ReadFile("../../docs/PYTHON-PORT.md")
	if err != nil {
		t.Fatal(err)
	}
	headings := regexp.MustCompile(`(?m)^## Changes \((0\.2\.0-dev\.[0-9]+)\)\r?$`).FindAllSubmatch(ledger, -1)
	if len(headings) == 0 {
		t.Fatal("port ledger has no dev release headings")
	}
	// New rounds are appended to the port ledger.
	want := string(headings[len(headings)-1][1])
	if version != want {
		t.Errorf("version constant = %q; latest port ledger round = %q", version, want)
	}
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--version"}, nil, &stdout, &stderr); code != 0 || stderr.Len() != 0 || stdout.String() != want+"\n" {
		t.Errorf("mdev --version: exit %d, stdout %q, stderr %q; want only %q on stdout", code, &stdout, &stderr, want+"\n")
	}
}
