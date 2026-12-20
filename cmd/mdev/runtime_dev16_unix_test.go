//go:build unix

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNamedReadyTimeoutRejectsOverTwoMinutes(t *testing.T) {
	// An invalid relative --binary is rejected before any detachment,
	// even if the deadline validation regresses.
	var errs bytes.Buffer
	for _, timeout := range []string{"2m1ns", "3m"} {
		rc := runRuntimeSession(context.Background(), []string{"run", "--name", "budget",
			"--binary", "invalid-relative-fixture", "--ready-timeout", timeout}, io.Discard, &errs)
		if rc != 2 || !strings.Contains(errs.String(), "--ready-timeout must be >0 and <=2m") {
			t.Fatalf("accepted readiness budget %s: rc=%d %s", timeout, rc, errs.String())
		}
		errs.Reset()
	}
}

const dev16SlowReceipt = "MDEV_TEST_DEV16_SLOW_RECEIPT"

func TestNamedHandshakeDiagnosticFixture(t *testing.T) {
	if os.Getenv(dev16SlowReceipt) != "1" {
		return
	}
	receipt := os.NewFile(3, "test receipt")
	if receipt == nil {
		t.Fatal("missing fixture receipt fd")
	}
	defer receipt.Close()
	// Require nearly the full five-second receipt margin. Keep the
	// offset independent of the production margin so shrinking it to one
	// second cannot silently make this fixture quicker as well.
	time.Sleep(collectorUnackedGrace + 4*time.Second)
	fmt.Fprintln(receipt, "mdev: GDB did not establish an owned inferior; fixture startup deadline exceeded")
}

func TestNamedHandshakePreservesLateGDBDiagnostic(t *testing.T) {
	ops := runtimeCollectorFixtureOps{supervisor: func(path string, _ []string) *exec.Cmd {
		c := exec.Command(path, "-test.run=^TestNamedHandshakeDiagnosticFixture$")
		c.Env = append(os.Environ(), dev16SlowReceipt+"=1")
		t.Cleanup(func() {
			if c.Process != nil {
				_ = c.Process.Kill()
				if c.ProcessState == nil {
					_ = c.Wait()
				}
			}
		})
		return c
	}}
	ctx := context.WithValue(context.Background(), runtimeCollectorFixtureKey{}, ops)
	var errs bytes.Buffer
	err := runtimeNamedDetach(ctx, []string{"run", "--name", "shim"}, io.Discard, &errs, 100*time.Millisecond, nil)
	if err == nil || !strings.Contains(err.Error(), "GDB did not establish an owned inferior") {
		t.Fatalf("lost the supervisor diagnostic: %v, %s", err, errs.String())
	}
}

func TestSmokeNamedExistingFailureSendsNoDiagnosticHTTP(t *testing.T) {
	// Model a real held named lease and private receipt, using a pinned
	// in-process transport instead of creating another detached process.
	const name, witness = "preexisting", "fixture-witness"
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("MOVIAN_SMOKES_PATH", "")
	dir, err := runtimeNamedDir(name, true)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := runtimeNamedAcquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	var requestCount, diagnosticCount atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestCount.Add(1)
		if strings.HasSuffix(r.URL.Path, "/model/loading") || r.URL.Path == "/api/prop/global/glw/width" {
			diagnosticCount.Add(1)
		}
		fixture(w, r)
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	log := lspTestFile(t, filepath.Join(dir, "movian.log"), "unrelated existing log line\n", 0600)
	state := runtimeNamedState{Name: name, Witness: witness, Port: port, Log: log,
		Started: true, Ready: true, Socket: filepath.Join(dir, "control.json")}
	if err := runtimeNamedSave(dir, state); err != nil {
		t.Fatal(err)
	}
	verify := smokeNamedDiagnostic(state, "").verify
	if err := verify(); err != nil {
		t.Fatal(err)
	}
	a := attachedTarget{Name: name, Log: log, sessionWitness: witness,
		target: target{URL: srv.URL, Runtime: "movian-go"},
		dial:   (&net.Dialer{}).DialContext, check: verify}
	ctx := a.pin(context.Background())
	lspTestFile(t, filepath.Join(root, "fail.json"), `{"name":"fail","describe":"witnessed existing fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"assert_prop","path":"global/navigators/current/currentpage/model/type","equals":"not-home"}]}`, 0600)
	var out, stderr bytes.Buffer
	code, _ := runSmokeCommand(ctx, []string{"smoke", "run", "fail", "--name", name,
		"--dir", root, "--out-dir", root}, &out, &stderr)
	bundle := smokeReadFixtureBundle(t, stderr.String())
	if code != 1 || requestCount.Load() == 0 || bundle.OwnedByRun || len(bundle.Steps) != 1 ||
		bundle.Steps[0].OK || !strings.Contains(bundle.Capture.Detail, "existing session") {
		t.Fatalf("never reached a witnessed existing smoke failure: rc=%d requests=%d bundle=%+v stderr=%s",
			code, requestCount.Load(), bundle, stderr.String())
	}
	if got := diagnosticCount.Load(); got != 0 || len(bundle.State) != 0 {
		t.Fatalf("queried existing session after failure: diagnostic HTTP=%d state=%v", got, bundle.State)
	}
	if err := verify(); err != nil {
		t.Fatal(err)
	}
}
