package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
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

func isolateMdevTests(root string) error {
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME", "TMPDIR"} {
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
	for _, key := range []string{
		"MOVIAN_CORE", "MOVIAN_DEVKIT", "MOVIAN_SDK_CONFIG", "MOVIAN_SDK_ROOT",
		"MOVIAN_TYPES_PATH", "MOVIAN_SMOKES_PATH", "MOVIAN_VIEWDOC_PATH",
		"DISPLAY", "WAYLAND_DISPLAY", "GLFW_PLATFORM", testFixtureMarker,
	} {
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
