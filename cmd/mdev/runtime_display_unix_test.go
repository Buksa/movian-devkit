//go:build unix

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

const runtimeFixtureDisplayReport = `printf '%s\n' "${DISPLAY-unset}" "${WAYLAND_DISPLAY-unset}" "${GLFW_PLATFORM-unset}" >"$MDEV_TEST_DISPLAY_REPORT"
`

func TestRuntimeExplicitDisplayEnvironment(t *testing.T) {
	dir := t.TempDir()
	binary, report := filepath.Join(dir, "fixture"), filepath.Join(dir, "env")
	t.Setenv("TMPDIR", dir)
	t.Setenv("MDEV_TEST_DISPLAY_REPORT", report)
	t.Setenv("DISPLAY", ":0")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("GLFW_PLATFORM", "wayland")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\n"+runtimeFixtureDisplayReport), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, display, want string
	}{
		{"explicit", ":191", ":191\nunset\nx11\n"},
		{"ambient", "", ":0\nwayland-0\nwayland\n"},
		{"remote-rejected", "remote:10", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.Remove(report); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			var out, errs bytes.Buffer
			args := []string{"run", "--binary", binary, "--core", "none"}
			if tc.display != "" {
				args = append(args, "--display", tc.display)
			}
			code := runRuntimeSession(ctx, args, &out, &errs)
			got, err := os.ReadFile(report)
			if tc.want == "" {
				if code != 2 || !os.IsNotExist(err) {
					t.Fatalf("invalid display reached launch: rc=%d env=%q err=%v stderr=%s", code, got, err, &errs)
				}
				return
			}
			if code != 0 || err != nil || string(got) != tc.want {
				t.Fatalf("rc=%d env=%q want=%q err=%v stderr=%s", code, got, tc.want, err, &errs)
			}
		})
	}
}

func TestSmokeNamedAutoStartExplicitDisplay(t *testing.T) {
	mdev := buildTestMdev(t)
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("MOVIAN_CORE", "")
	t.Setenv("MOVIAN_SMOKES_PATH", "")
	t.Setenv("DISPLAY", ":0")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	t.Setenv("GLFW_PLATFORM", "wayland")
	report := filepath.Join(root, "env")
	t.Setenv("MDEV_TEST_DISPLAY_REPORT", report)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(root, "fixture")
	script := "#!/bin/sh\n" + runtimeFixtureDisplayReport +
		"MDEV_TEST_ATTACHED=1 exec " + strconv.Quote(self) + " -test.run=^TestDev5NamedFixture$ -- \"$@\"\n"
	if err := os.WriteFile(worker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "display.json"), []byte(`{"name":"display","describe":"fixture","needs":{"plugin":null,"binary":"fixture"},"steps":[{"do":"assert_prop","path":"global/navigators/current/currentpage/model/type","equals":"home"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	const name = "display-fixture"
	t.Cleanup(func() {
		// The session name is private to this test. The token-based stop
		// only reaches the fixture we started, including on test failure.
		if live, _ := smokeNamedLive(name); live {
			if out, err := execNamedFixture(t, mdev, "stop", "--name", name); err != nil {
				t.Errorf("stop display fixture: %v %s", err, out)
			}
		}
	})
	out, err := execNamedFixture(t, mdev, "smoke", "run", "display", "--name", name, "--binary", worker, "--dir", root, "--display", ":191")
	if err != nil {
		t.Fatalf("smoke: %v %s", err, out)
	}
	got, err := os.ReadFile(report)
	if err != nil || string(got) != ":191\nunset\nx11\n" {
		t.Fatalf("named child env: %q, %v", got, err)
	}
}
