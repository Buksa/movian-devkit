package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testRunMarker = "MDEV_TEST_RUN_MARKER"
const testFixtureMarker = "MDEV_TEST_FIXTURE_MARKER"

// Fixture processes are re-execs of this binary. They use the already
// isolated environment set by the package runner, along with their fixture's
// own explicit settings. Never disable setup based on the marker alone.
func isMdevFixtureProcess() bool {
	if os.Getenv(testRunMarker) == "" {
		return false
	}
	for _, arg := range os.Args[1:] {
		switch arg {
		case "-test.run=^TestCollectorSupervisorProcess$",
			"-test.run=^TestCollectorInferiorFixture$",
			"-test.run=^TestDev5NamedFixture$",
			"-test.run=^TestNamedPortFixtureProcess$",
			"-test.run=^TestLegacySignalShim$",
			"-test.run=^TestXvfbFixture$",
			"-test.run=^TestNamedHandshakeDiagnosticFixture$":
			return true
		case "--":
			return false
		}
	}
	return false
}

func TestMain(m *testing.M) {
	if isMdevFixtureProcess() {
		os.Exit(m.Run())
	}
	root, err := os.MkdirTemp("", "mdev-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(func() int {
		defer os.RemoveAll(root)
		if err := preserveTestGoPaths(); err != nil {
			fmt.Fprintln(os.Stderr, "preserve Go build paths:", err)
			return 1
		}
		if err := isolateMdevTests(root); err != nil {
			fmt.Fprintln(os.Stderr, "isolate mdev tests:", err)
			return 1
		}
		if err := testProcessSetup(); err != nil {
			fmt.Fprintln(os.Stderr, "isolate mdev fixture processes:", err)
			return 1
		}
		code := m.Run()
		if err := checkTestProcesses(testRunMarker, root); err != nil {
			fmt.Fprintln(os.Stderr, "mdev package cleanup:", err)
			code = 1
		}
		if err := reapTestProcesses(); err != nil {
			fmt.Fprintln(os.Stderr, "mdev package cleanup:", err)
			code = 1
		}
		return code
	}())
}

// Capture Go's effective paths before changing the home and XDG directories.
// Keep explicit overrides, and don't use GOTOOLCHAIN auto-selection for this lookup.
func preserveTestGoPaths() error {
	var missing []string
	for _, key := range []string{"GOCACHE", "GOMODCACHE", "GOPATH"} {
		if os.Getenv(key) == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if _, err := exec.LookPath("go"); err != nil {
		return nil // Running a prebuilt test binary without Go remains supported.
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", append([]string{"env", "-json"}, missing...)...)
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	var paths map[string]string
	if err := json.Unmarshal(out, &paths); err != nil {
		return err
	}
	for _, key := range missing {
		if paths[key] != "" {
			if err := os.Setenv(key, paths[key]); err != nil {
				return err
			}
		}
	}
	return nil
}

func isolateMdevTests(root string) error {
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "TMPDIR"} {
		dir := filepath.Join(root, strings.ToLower(key))
		if err := os.Mkdir(dir, 0700); err != nil {
			return err
		}
		if err := os.Setenv(key, dir); err != nil {
			return err
		}
	}
	// Windows' os.UserHomeDir/UserConfigDir and os.TempDir use these
	// variables. Provide a run-private home on every supported host.
	for key, dir := range map[string]string{"USERPROFILE": "home", "APPDATA": "xdg_config_home", "LOCALAPPDATA": "xdg_cache_home", "TMP": "tmpdir", "TEMP": "tmpdir"} {
		if err := os.Setenv(key, filepath.Join(root, dir)); err != nil {
			return err
		}
	}
	// The suite itself is often run by an agent.
	for _, key := range append([]string{
		"MOVIAN_CORE", "MOVIAN_DEVKIT", "MOVIAN_SDK_CONFIG", "MOVIAN_SDK_ROOT",
		"MOVIAN_TYPES_PATH", "MOVIAN_SMOKES_PATH", "MOVIAN_VIEWDOC_PATH",
		"DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "XDG_SESSION_TYPE", "XAUTHORITY", "GLFW_PLATFORM", testFixtureMarker,
	}, agentVariables...) {
		if err := os.Unsetenv(key); err != nil {
			return err
		}
	}
	return os.Setenv(testRunMarker, root)
}

// Register before launching any detached test fixture; normal ownership
// cleanups run first. Any unexpected survivor is reported and safely drained.
func guardTestProcesses(t *testing.T) {
	t.Helper()
	marker := t.TempDir()
	t.Setenv(testFixtureMarker, marker)
	t.Cleanup(func() {
		if err := checkTestProcesses(testFixtureMarker, marker); err != nil {
			t.Error(err)
		}
	})
}
