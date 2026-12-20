//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestRuntimeOwnedStopCompletesCleanup(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "movian-fixture")
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"id":"sample","type":"ecmascript"}`), 0600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
while [ "$#" -gt 0 ]; do
 if [ "$1" = "--persistent" ]; then shift; p="$1"; fi
 shift
done
[ -n "$p" ] || exit 2
[ "$(cat "$p/settings/i18n")" = '{"language":"none"}' ] || exit 3
[ "$(cat "$p/settings/dev")" = '{"smbdebug":1}' ] || exit 4
[ "$(cat "$p/plugins/sample@dev/settings/ui")" = '{"enabled":1,"label":"2160"}' ] || exit 5
trap 'printf cleaned >"$p/cleaned"; exit 0' INT
printf ready >"$p/ready"
while :; do :; done
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	result := make(chan int, 1)
	var errs bytes.Buffer
	go func() {
		defer w.Close()
		result <- runRuntimeSession(ctx, []string{"run", "--binary", binary, "--language", "en", "--dev-flags", "smbdebug=1", "--plugin", dir, "--plugin-setting", "sample:ui:enabled=true", "--plugin-setting", `sample:ui:label="2160"`}, w, &errs)
	}()
	var run struct{ Profile, Socket string }
	if err := json.NewDecoder(r).Decode(&run); err != nil {
		t.Logf("supervisor rc %d: %s", <-result, errs.String())
		t.Fatal(err)
	}
	defer os.RemoveAll(filepath.Dir(run.Profile))
	for {
		if _, err := os.Stat(filepath.Join(run.Profile, "ready")); err == nil {
			break
		}
		if err := runtimeSleep(ctx, 10*time.Millisecond); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	if rc := runRuntimeSession(ctx, []string{"stop", "--socket", run.Socket}, &output, &output); rc != 0 {
		t.Fatalf("stop: %d %s", rc, output.String())
	}
	select {
	case rc := <-result:
		if rc != 0 {
			t.Fatalf("run: %d %s", rc, errs.String())
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	got, err := os.ReadFile(filepath.Join(run.Profile, "cleaned"))
	if err != nil || string(got) != "cleaned" {
		t.Fatalf("fixture did not handle shutdown: %q, %v", got, err)
	}
}

func TestRuntimeSupervisorUnixSignals(t *testing.T) {
	mdev := buildTestMdev(t)
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("TMPDIR", dir)
			binary := filepath.Join(dir, "movian-fixture")
			const script = `#!/bin/sh
while [ "$#" -gt 0 ]; do
 if [ "$1" = "--persistent" ]; then shift; p="$1"; fi
 shift
done
[ -n "$p" ] || exit 2
trap 'printf cleaned >"$p/cleaned"; exit 0' INT
printf ready >"$p/ready"
while :; do :; done
`
			if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, mdev, "run", "--binary", binary)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waited := false
			t.Cleanup(func() {
				if !waited {
					_ = cmd.Process.Signal(os.Interrupt)
					_ = cmd.Wait() // the command context also bounds a failed interrupt
				}
			})
			var reported struct{ Profile, Log, Socket string }
			if err := json.NewDecoder(stdout).Decode(&reported); err != nil {
				t.Fatal(err)
			}
			for {
				if _, err := os.Stat(filepath.Join(reported.Profile, "ready")); err == nil {
					break
				}
				if err := runtimeSleep(ctx, 10*time.Millisecond); err != nil {
					t.Fatal(err)
				}
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			waited = true
			if err != nil {
				t.Fatalf("run: %v: %s", err, stderr.String())
			}
			if got, err := os.ReadFile(filepath.Join(reported.Profile, "cleaned")); err != nil || string(got) != "cleaned" {
				t.Fatalf("missing graceful cleanup marker: %q, %v", got, err)
			}
			if _, err := os.Stat(reported.Log); err != nil {
				t.Fatalf("log was not preserved: %v", err)
			}
			for _, gone := range []string{reported.Socket, filepath.Join(filepath.Dir(reported.Profile), "cache")} {
				if _, err := os.Stat(gone); !os.IsNotExist(err) {
					t.Fatalf("expected %s to be gone: %v", gone, err)
				}
			}
		})
	}
}

func TestRuntimeFailedStartRemovesUnpublishedSession(t *testing.T) {
	mdev := buildTestMdev(t)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	cmd := exec.Command(mdev, "run", "--binary", filepath.Join(dir, "does-not-exist"))
	out, err := cmd.CombinedOutput()
	if err == nil || !bytes.Contains(out, []byte("does-not-exist")) {
		t.Fatalf("expected fixture launch failure: %v, %s", err, out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unpublished session remained: %v, %v", entries, err)
	}
}
