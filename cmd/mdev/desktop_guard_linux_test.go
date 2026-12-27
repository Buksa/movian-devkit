package main

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const xvfbFixtureDisplay = "MDEV_TEST_XVFB_DISPLAY"

func listenTestDisplay(t *testing.T) (net.Listener, string) {
	t.Helper()
	for n := 20000 + os.Getpid()%10000; n < 40000; n++ {
		if l, err := net.Listen("unix", fmt.Sprintf("@/tmp/.X11-unix/X%d", n)); err == nil {
			return l, fmt.Sprintf(":%d", n)
		}
	}
	t.Fatal("no free test display")
	return nil, ""
}

// The test process owns this socket. It is not Xvfb, so it stands in for a desktop.
func fakeDesktop(t *testing.T) string {
	t.Helper()
	l, display := listenTestDisplay(t)
	t.Cleanup(func() { l.Close() })
	return display
}

// A re-exec of this binary under the name Xvfb owns the socket.
func fakeXvfb(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "Xvfb")
	if err := os.Symlink(self, path); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, "-test.run=^TestXvfbFixture$")
	cmd.Env = append(os.Environ(), xvfbFixtureDisplay+"=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, ":") {
		t.Fatalf("Xvfb fixture: %q %v", line, err)
	}
	return strings.TrimSpace(line)
}

func TestXvfbFixture(t *testing.T) {
	if os.Getenv(xvfbFixtureDisplay) == "" {
		t.Skip("helper process")
	}
	l, display := listenTestDisplay(t)
	defer l.Close()
	fmt.Println(display)
	time.Sleep(time.Minute)
}

func TestAgentVariables(t *testing.T) {
	if got := agentVariable(); got != "" {
		t.Fatalf("a person looks like an agent: %s", got)
	}
	// An Orca terminal used by a person has these.
	t.Setenv("ORCA_TERMINAL_HANDLE", "term_fixture")
	t.Setenv("TERM_PROGRAM", "Orca")
	if got := agentVariable(); got != "" {
		t.Fatalf("an Orca terminal looks like an agent: %s", got)
	}
	for _, key := range agentVariables {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "1")
			if got := agentVariable(); got != key {
				t.Fatalf("got %q", got)
			}
		})
	}
}

// Every way to start a player, through the real command line.
func TestAgentPlayerDisplay(t *testing.T) {
	mdev := buildTestMdev(t)
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	report := filepath.Join(root, "env")
	t.Setenv("MDEV_TEST_DISPLAY_REPORT", report)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	recorder := lspTestFile(t, filepath.Join(root, "short"), "#!/bin/sh\n"+runtimeFixtureDisplayReport, 0700)
	player := lspTestFile(t, filepath.Join(root, "player"), "#!/bin/sh\n"+runtimeFixtureDisplayReport+
		"MDEV_TEST_ATTACHED=1 exec "+strconv.Quote(self)+" -test.run=^TestDev5NamedFixture$ -- \"$@\"\n", 0700)
	config := lspTestFile(t, filepath.Join(t.TempDir(), "targets.json"), fmt.Sprintf(
		`{"version":1,"targets":{"go":{"runtime":"movian-go","binary":%q},"old":{"runtime":"m7","legacy_executable":%q}}}`, player, recorder), 0600)
	lspTestFile(t, filepath.Join(root, "guard.json"), `{"name":"guard","describe":"fixture","needs":{"plugin":null,"binary":"fixture"},"steps":[{"do":"assert_prop","path":"global/navigators/current/currentpage/model/type","equals":"home"}]}`, 0600)

	desktop, private := fakeDesktop(t), fakeXvfb(t)
	t.Setenv("DISPLAY", desktop)
	t.Setenv("WAYLAND_DISPLAY", "wayland-fixture")
	t.Setenv("WAYLAND_SOCKET", "99")
	t.Setenv("GLFW_PLATFORM", "wayland")
	t.Setenv("AI_AGENT", "fixture")
	isolated := private + "\nunset\nx11\n"
	ambient := desktop + "\nwayland-fixture\nwayland\n"

	start := func(t *testing.T, name string, args ...string) (string, string, error) {
		t.Helper()
		if err := os.Remove(report); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		out, err := execNamedFixture(t, mdev, args...)
		if live, _ := smokeNamedLive(name); live {
			if out, err := execNamedFixture(t, mdev, "stop", "--name", name); err != nil {
				t.Errorf("stop: %v %s", err, out)
			}
		}
		got, readErr := os.ReadFile(report)
		if readErr != nil && !os.IsNotExist(readErr) {
			t.Fatal(readErr)
		}
		return string(got), string(out), err
	}
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"foreground", []string{"run", "--binary", recorder, "--core", "none"}},
		{"named-c", []string{"run", "--name", "named-c", "--binary", player, "--core", "none"}},
		{"named-go", []string{"run", "--name", "named-go", "--config", config, "--target", "go"}},
		{"smoke", []string{"smoke", "run", "guard", "--name", "smoke", "--binary", player, "--dir", root}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			with := func(extra ...string) []string { return append(append([]string{}, tc.args...), extra...) }
			for _, args := range [][]string{tc.args, with("--display", desktop)} {
				env, out, err := start(t, tc.name, args...)
				if err == nil || env != "" || !strings.Contains(out, "refusing to start a player on the desktop: AI_AGENT") ||
					!strings.Contains(out, "\n  DISPLAY=:") || !strings.Contains(out, " "+tc.args[0]+" ") || strings.Contains(out, "--display "+desktop) {
					t.Fatalf("not refused: env=%q err=%v %s", env, err, out)
				}
			}
			if env, out, err := start(t, tc.name, with("--display", private)...); err != nil || env != isolated {
				t.Fatalf("private display: env=%q err=%v %s", env, err, out)
			}
			if env, out, err := start(t, tc.name, with("--allow-desktop")...); err != nil || env != ambient {
				t.Fatalf("allowed desktop: env=%q err=%v %s", env, err, out)
			}
			t.Run("inherited-private", func(t *testing.T) {
				t.Setenv("DISPLAY", private)
				if env, out, err := start(t, tc.name, tc.args...); err != nil || env != isolated {
					t.Fatalf("env=%q err=%v %s", env, err, out)
				}
			})
			t.Run("person", func(t *testing.T) {
				t.Setenv("AI_AGENT", "")
				if env, out, err := start(t, tc.name, tc.args...); err != nil || env != ambient || strings.Contains(out, "desktop") {
					t.Fatalf("env=%q err=%v %s", env, err, out)
				}
			})
		})
	}

	// mdev cannot know what a legacy executable does: it runs without the desktop.
	legacy := []string{"legacy", "--config", config, "--target", "old", "--", "run"}
	env, out, err := start(t, "legacy", legacy...)
	if err != nil || env != "\nunset\nx11\n" || !strings.Contains(out, "gets no desktop display") {
		t.Fatalf("legacy: env=%q err=%v %s", env, err, out)
	}
	if env, out, err := start(t, "legacy", append([]string{"legacy", "--allow-desktop"}, legacy[1:]...)...); err != nil || env != ambient {
		t.Fatalf("legacy allowed: env=%q err=%v %s", env, err, out)
	}

	// A running session is used as it is, on whatever display it has.
	t.Cleanup(func() {
		if live, _ := smokeNamedLive("running"); live {
			_, _ = execNamedFixture(t, mdev, "stop", "--name", "running")
		}
	})
	if out, err := execNamedFixture(t, mdev, "run", "--name", "running", "--binary", player, "--core", "none", "--allow-desktop"); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	for _, args := range [][]string{
		{"open", "--name", "running", "page:home"},
		{"smoke", "run", "guard", "--name", "running", "--dir", root},
		{"stop", "--name", "running"},
	} {
		if out, err := execNamedFixture(t, mdev, args...); strings.Contains(string(out), "desktop") || (args[0] != "open" && err != nil) {
			t.Fatalf("%v on a running session: %v %s", args, err, out)
		}
	}
}

// The printed command must work as it is, whatever the arguments contain.
func TestPrivateDisplayHintKeepsArguments(t *testing.T) {
	saved := os.Args
	t.Cleanup(func() { os.Args = saved })
	os.Args = []string{"printf", "%s\\n", "run", "--display", ":0", "it's a $(false)", "--display=:0", "page:home"}
	line := ""
	for _, l := range strings.Split(privateDisplayHint(), "\n") {
		if strings.HasPrefix(l, "  DISPLAY=:") {
			line = l
		}
	}
	display, _, _ := strings.Cut(strings.TrimPrefix(line, "  DISPLAY="), " ")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "sh", "-c", line).Output()
	want := "run\n--display\n" + display + "\nit's a $(false)\n--display=" + display + "\npage:home\n"
	if err != nil || display == ":0" || string(out) != want {
		t.Fatalf("%v\n%s\ngot %q\nwant %q", err, line, out, want)
	}
}
