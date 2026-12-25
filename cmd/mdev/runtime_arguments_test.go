package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func runtimeArgumentTestsUnix() bool {
	return strings.Contains(" aix android darwin dragonfly freebsd hurd illumos ios linux netbsd openbsd solaris ", " "+runtime.GOOS+" ")
}

func TestRuntimeArgumentErrors(t *testing.T) {
	const private = "PRIVATE_ARGUMENT_CONTENT"
	root := t.TempDir()
	config := filepath.Join(root, "mdev.json")
	if err := os.WriteFile(config, []byte(`{"version":1,"targets":{"tv":{"runtime":"movian-go","url":"http://127.0.0.1:42000"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	keys := append([]string{"key"}, make([]string, 33)...)
	for i := 1; i < len(keys); i++ {
		keys[i] = private
	}
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"open-flag-after-url", []string{"open", "--name", "d", "x:" + private, "--timeout", "45s"}, "flags before URL"},
		{"open-missing-url", []string{"open", "--name", "d"}, "URL"},
		{"timeout-high", []string{"open", "--name", "d", "--timeout", "45s", "x:" + private}, "--timeout"},
		{"timeout-zero", []string{"open", "--timeout", "0s", "x:" + private}, "--timeout"},
		{"timeout-negative", []string{"shot", "--timeout=-1s"}, "--timeout"},
		{"depth-high", []string{"props", "--depth", "9", "global/" + private}, "--depth"},
		{"depth-negative", []string{"props", "--depth=-1", "global/" + private}, "--depth"},
		{"props-missing-path", []string{"props"}, "global/PATH"},
		{"props-extra", []string{"props", "global/" + private, "extra"}, "global/PATH"},
		{"tail-negative", []string{"log", "--tail=-1"}, "--tail"},
		{"key-empty", []string{"key"}, "1 to 32"},
		{"key-too-many", keys, "1 to 32"},
		{"shot-extra", []string{"shot", private}, "Usage: mdev shot"},
		{"reload-extra", []string{"reload", private}, "Usage: mdev reload"},
		{"log-extra", []string{"log", private}, "Usage: mdev log"},
		{"watch-extra", []string{"watch", "--name", "d", private}, "Usage: mdev watch"},
		{"stop-missing-selector", []string{"stop"}, "--name"},
		{"stop-extra", []string{"stop", "--name", "d", private}, "Usage: mdev stop"},
		{"stop-conflicting-selectors", []string{"stop", "--name", "d", "--socket", private}, "Usage: mdev stop"},
		{"stop-relative-socket", []string{"stop", "--socket", private + "/control.json"}, "absolute"},
		{"stop-misnamed-socket", []string{"stop", "--socket", filepath.Join(root, private)}, "control.json"},
		{"session-missing-name", []string{"session"}, "Usage: mdev session"},
		{"session-extra", []string{"session", private}, "Usage: mdev session"},
		{"session-conflicting-selectors", []string{"session", "--name", "d", "--socket", private}, "Usage: mdev session"},
		{"run-extra", []string{"run", "a", private}, "flags before URL"},
		{"run-flag-after-url", []string{"run", "--name", "d", "page:home", "--wipe"}, "flags before URL"},
		{"run-option-as-url", []string{"run", "--", "-" + private}, "flags before URL"},
		{"run-invalid-name", []string{"run", "--name", "../" + private}, "--name"},
		{"run-wipe-without-name", []string{"run", "--wipe"}, "--wipe requires --name"},
		{"run-ready-timeout-high", []string{"run", "--name", "d", "--ready-timeout", "121s"}, "--ready-timeout"},
		{"run-ready-timeout-zero", []string{"run", "--name", "d", "--ready-timeout", "0s"}, "--ready-timeout"},
		{"run-ready-timeout-without-name", []string{"run", "--ready-timeout", "1s"}, "--ready-timeout requires --name"},
		{"run-invalid-display", []string{"run", "--display", private}, "--display"},
		{"run-invalid-runtime", []string{"run", "--runtime", private}, "--runtime must be"},
		{"run-runtime-without-selector", []string{"run", "--runtime", "c"}, "--runtime requires"},
		{"run-runtime-conflict", []string{"run", "--runtime", "c", "--config", config, "--target", "tv", "--binary", filepath.Join(root, "unused")}, "--runtime conflicts"},
		{"open-malformed-duration", []string{"open", "--timeout", private, "x:y"}, "invalid flag"},
		{"props-malformed-depth", []string{"props", "--depth", private, "global/x"}, "invalid flag"},
		{"watch-unknown-flag", []string{"watch", "--" + private}, "invalid flag"},
		{"run-malformed-duration", []string{"run", "--ready-timeout", private}, "invalid flag"},
		{"stop-missing-flag-value", []string{"stop", "--socket"}, "invalid flag"},
	}
	// Keep the unsupported-platform behavior instead of expecting Unix
	// argument parsing from the !unix implementation.
	unix := runtimeArgumentTestsUnix()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := tc.want
			if !unix && (tc.args[0] == "run" || tc.args[0] == "stop" || tc.args[0] == "session") {
				want = "owned runtime sessions currently require Unix"
			}
			var out, errs bytes.Buffer
			rc := run(context.Background(), tc.args, strings.NewReader(""), &out, &errs)
			diagnostic := errs.String()
			if rc != 2 || out.Len() != 0 || !strings.Contains(diagnostic, want) ||
				strings.Count(diagnostic, "\n") != 1 || strings.Contains(diagnostic, private) {
				t.Fatalf("rc=%d stdout=%q stderr=%q; want one safe diagnostic containing %q", rc, out.String(), diagnostic, want)
			}
		})
	}
}

// Help retains the regular option listing and successful exit.
func TestRuntimeArgumentHelp(t *testing.T) {
	for _, cmd := range []string{"open", "props", "key", "shot", "log", "reload", "watch", "run", "stop", "session"} {
		if !runtimeArgumentTestsUnix() && (cmd == "run" || cmd == "stop" || cmd == "session") {
			continue
		}
		var errs bytes.Buffer
		rc := run(context.Background(), []string{cmd, "--help"}, strings.NewReader(""), io.Discard, &errs)
		if rc != 0 || !strings.Contains(errs.String(), "Usage of "+cmd) {
			t.Fatalf("%s help rc=%d stderr=%q", cmd, rc, errs.String())
		}
	}
}
