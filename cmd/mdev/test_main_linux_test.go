//go:build linux

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const mainRegressionCase = "MDEV_TEST_MAIN_CASE"
const mainRegressionPath = "MDEV_TEST_MAIN_PATH"

func nestedMdevTest(t *testing.T, mode, path string, extra ...string) ([]byte, error) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, self, "-test.run=^TestMdevMainFixture$")
	cmd.Env = append(os.Environ(), testRunMarker+"=", mainRegressionCase+"="+mode, mainRegressionPath+"="+path)
	cmd.Env = append(cmd.Env, extra...)
	return cmd.CombinedOutput()
}

func TestMdevMainIsolatesDeveloperEnvironment(t *testing.T) {
	root, core := t.TempDir(), makeCore(t, "c")
	xdg := filepath.Join(root, ".config")
	config := filepath.Join(xdg, "movian-sdk", "config.json")
	marker := filepath.Join(root, "unexpected-launch")
	lspTestFile(t, config, fmt.Sprintf(`{"core":%q}`, core), 0600)
	lspTestFile(t, filepath.Join(core, "build.debug", "movian"),
		"#!/bin/sh\nprintf 'launched\\n' >\"$MDEV_TEST_MAIN_PATH\"\nexit 0\n", 0700)
	for _, dir := range []string{"res", "glwskins"} {
		if err := os.Mkdir(filepath.Join(core, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, from := range []string{"sdk config", "environment"} {
		t.Run(from, func(t *testing.T) {
			coreEnv := ""
			if from == "environment" {
				coreEnv = core
			}
			out, err := nestedMdevTest(t, "isolation", marker,
				"HOME="+root, "XDG_CONFIG_HOME="+xdg, "XDG_DATA_HOME="+root, "XDG_CACHE_HOME="+root,
				"XDG_STATE_HOME="+root, "TMPDIR="+root, "MOVIAN_CORE="+coreEnv, "MOVIAN_DEVKIT="+core,
				"DISPLAY=:999", "WAYLAND_DISPLAY=fixture-wayland", "GLFW_PLATFORM=wayland",
				"MOVIAN_SDK_CONFIG="+config, "XDG_RUNTIME_DIR="+root,
				"WAYLAND_SOCKET=9", "XDG_SESSION_TYPE=wayland", "XAUTHORITY="+filepath.Join(root, "xauth"),
				"AI_AGENT=fixture", "CLAUDECODE=1", "CODEX_THREAD_ID=fixture", "ORCA_STRUCTURED_SESSION=1")
			if _, e := os.Stat(marker); !os.IsNotExist(e) {
				t.Fatalf("fake developer core was launched: %v, %s", e, out)
			}
			if err != nil {
				t.Fatalf("nested TestMain did not isolate developer environment: %v: %s", err, out)
			}
		})
	}
}

func TestMdevMainPreservesGoBuildPaths(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("Go unavailable")
	}
	for _, override := range []bool{false, true} {
		t.Run(fmt.Sprintf("explicit=%t", override), func(t *testing.T) {
			root := t.TempDir()
			// Go's default GOENV lives under the original XDG_CONFIG_HOME.
			values := map[string]string{
				"GOCACHE":    filepath.Join(root, "build-cache"),
				"GOMODCACHE": filepath.Join(root, "module-cache"),
				"GOPATH":     filepath.Join(root, "gopath"),
			}
			config := ""
			env := []string{"GOENV=", "HOME=" + root, "XDG_CONFIG_HOME=" + root}
			for _, key := range []string{"GOCACHE", "GOMODCACHE", "GOPATH"} {
				config += key + "=" + values[key] + "\n"
				value := ""
				if override {
					value = values[key] + "-override"
				}
				env = append(env, key+"="+value)
			}
			lspTestFile(t, filepath.Join(root, "go", "env"), config, 0600)
			mode := "go-paths"
			if override {
				mode = "go-override"
			}
			if out, err := nestedMdevTest(t, mode, root, env...); err != nil {
				t.Fatalf("Go paths changed after isolation: %v: %s", err, out)
			}
		})
	}
}

func TestMdevMainReportsAndCleansLeakedMarkers(t *testing.T) {
	pidfile := filepath.Join(t.TempDir(), "pid")
	t.Cleanup(func() {
		// Bound a deliberate mutation of the cleanup scanner, too.
		data, err := os.ReadFile(pidfile)
		fields := strings.Fields(string(data))
		if err != nil || len(fields) != 2 {
			return
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil || namedProcessStart(pid) != fields[1] {
			return
		}
		send, closeFD, err := gdbPinOwnedPID(pid)
		if err == nil {
			defer closeFD()
			if namedProcessStart(pid) == fields[1] {
				_ = send(syscall.SIGKILL)
			}
		}
	})
	out, err := nestedMdevTest(t, "leak", pidfile)
	if err == nil || !strings.Contains(string(out), "mdev package cleanup: still running after cleanup: mdev fixture PIDs") {
		t.Fatalf("package did not detect the deliberately leaked marker: %v: %s", err, out)
	}
	data, err := os.ReadFile(pidfile)
	fields := strings.Fields(string(data))
	if err != nil || len(fields) != 2 {
		t.Fatalf("missing leak fixture identity: %q: %v", data, err)
	}
	pid, _ := strconv.Atoi(fields[0])
	if namedProcessStart(pid) == fields[1] {
		t.Fatal("leak fixture still exists after the nested package runner exits")
	}
}

func TestMdevMainFixture(t *testing.T) {
	switch os.Getenv(mainRegressionCase) {
	case "isolation":
		for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "TMPDIR"} {
			root := os.Getenv(testRunMarker)
			if root == "" || filepath.Dir(os.Getenv(key)) != root {
				t.Errorf("%s not private to this test run", key)
			}
		}
		for _, key := range append([]string{"MOVIAN_CORE", "MOVIAN_DEVKIT", "MOVIAN_SDK_CONFIG", "DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "XDG_SESSION_TYPE", "XAUTHORITY", "GLFW_PLATFORM"}, agentVariables...) {
			if _, ok := os.LookupEnv(key); ok {
				t.Errorf("%s inherited", key)
			}
		}
		// No binary is expected; if TestMain regresses, discovery can only
		// find the harmless fake configured above, not a developer binary.
		if _, _, err := resolveCore(""); err == nil {
			_ = runRuntimeSession(context.Background(), []string{"run"}, io.Discard, io.Discard)
			t.Error("resolved the developer-configured core")
		}
	case "go-paths", "go-override":
		root := os.Getenv(mainRegressionPath)
		for key, dir := range map[string]string{"GOCACHE": "build-cache", "GOMODCACHE": "module-cache", "GOPATH": "gopath"} {
			want := filepath.Join(root, dir)
			if os.Getenv(mainRegressionCase) == "go-override" {
				want += "-override"
			}
			if got := os.Getenv(key); got != want {
				t.Errorf("%s=%q, want %q", key, got, want)
			}
		}
	case "leak":
		// This sub-run intentionally omits t.Cleanup for a single short
		// command to exercise the package's last-resort leak detection.
		cmd := exec.Command("sleep", "30")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		pid := cmd.Process.Pid
		if err := os.WriteFile(os.Getenv(mainRegressionPath), []byte(fmt.Sprintf("%d %s", pid, namedProcessStart(pid))), 0600); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatal(err)
		}
	}
}
