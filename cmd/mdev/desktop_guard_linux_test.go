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
	ambient, isolated := setAmbientDisplay(t, desktop), isolatedDisplay(private)
	t.Setenv("AI_AGENT", "fixture")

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

	// mdev cannot know what a legacy executable does, and never changes its arguments.
	legacy := []string{"legacy", "--config", config, "--target", "old", "--", "run", "--display", ":0", "--plugin-setting", "a:b:c=d"}
	env, out, err := start(t, "legacy", legacy...)
	if err == nil || env != "" || !strings.Contains(out, "refusing to start a player on the desktop: AI_AGENT") ||
		!strings.Contains(out, " -- run --display :0 --plugin-setting a:b:c=d\n") {
		t.Fatalf("legacy not refused: env=%q err=%v %s", env, err, out)
	}
	if env, out, err := start(t, "legacy", append([]string{"legacy", "--allow-desktop"}, legacy[1:]...)...); err != nil || env != ambient {
		t.Fatalf("legacy allowed: env=%q err=%v %s", env, err, out)
	}
	for _, tc := range []struct{ agent, display, want string }{{"fixture", private, isolated}, {"", desktop, ambient}} {
		t.Setenv("AI_AGENT", tc.agent)
		t.Setenv("DISPLAY", tc.display)
		if env, out, err := start(t, "legacy", legacy...); err != nil || env != tc.want || out != "" {
			t.Fatalf("legacy agent=%q: env=%q err=%v %s", tc.agent, env, err, out)
		}
	}
	t.Setenv("AI_AGENT", "fixture")
	t.Setenv("DISPLAY", desktop)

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

// hintCommand runs the printed command with the arguments' program replaced by printf.
func hintCommand(t *testing.T, private map[string]string, args ...string) (display, output, hint string) {
	t.Helper()
	saved := os.Args
	defer func() { os.Args = saved }()
	os.Args = append([]string{"printf", "%s\\n"}, args...)
	hint = privateDisplayHint(private)
	for _, line := range strings.Split(hint, "\n") {
		if strings.HasPrefix(line, "  DISPLAY=:") {
			display, _, _ = strings.Cut(strings.TrimPrefix(line, "  DISPLAY="), " ")
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, "sh", "-c", line).Output()
			if err != nil {
				t.Fatalf("%v: %s", err, line)
			}
			return display, string(out), hint
		}
	}
	t.Fatalf("no command: %s", hint)
	return
}

func TestPrivateDisplayHint(t *testing.T) {
	display, got, _ := hintCommand(t, nil, "run", "--display", ":0", "it's a $(false)", "--display=:0", "--", "--display", ":0")
	if want := "run\n--display\n" + display + "\nit's a $(false)\n--display=" + display + "\n--\n--display\n:0\n"; got != want || display == ":0" {
		t.Errorf("got %q\nwant %q", got, want)
	}

	const secret = "https://user:token@example.invalid/?key=1"
	private := map[string]string{secret: "START_URL", "p:g:password=hidden": "PLUGIN:GROUP:KEY=VALUE", "": "START_URL"}
	_, got, hint := hintCommand(t, private, "run", "--plugin-setting", "p:g:password=hidden", "-plugin-setting=p:g:password=hidden", "--name", "dev", secret)
	if want := "run\n--plugin-setting\nPLUGIN:GROUP:KEY=VALUE\n-plugin-setting=PLUGIN:GROUP:KEY=VALUE\n--name\ndev\nSTART_URL\n"; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if strings.Contains(hint, "hidden") || strings.Contains(hint, "token") || !strings.Contains(hint, "First fill in") {
		t.Errorf("private arguments: %s", hint)
	}
	if _, _, hint := hintCommand(t, nil, "run", "--name", "dev"); strings.Contains(hint, "fill in") {
		t.Errorf("nothing to fill in: %s", hint)
	}

	// A display that has a socket but no lock file is taken.
	l, err := net.Listen("unix", "@/tmp/.X11-unix/X"+display[1:])
	if err != nil {
		t.Skip("the suggested display was taken meanwhile:", err)
	}
	defer l.Close()
	if next, _, _ := hintCommand(t, nil, "run"); next == display {
		t.Errorf("%s has a socket and was suggested again", display)
	}
}

func TestServedByXvfbDisplayForms(t *testing.T) {
	private, desktop := fakeXvfb(t), fakeDesktop(t)
	for display, want := range map[string]bool{
		private: true, private + ".0": true, ":0" + private[1:]: true, ":00" + private[1:] + ".0": true,
		desktop: false, ":0" + desktop[1:]: false, "127.0.0.1" + private: false, ":": false,
	} {
		if got := servedByXvfb(display); got != want {
			t.Errorf("%s: %v, want %v", display, got, want)
		}
	}
}

// The start URL and plugin settings of a refused run stay out of its output,
// also when a flag's value looks like another flag or like "--".
func TestRefusedRunHidesPrivateArguments(t *testing.T) {
	mdev := buildTestMdev(t)
	t.Setenv("DISPLAY", fakeDesktop(t))
	t.Setenv("AI_AGENT", "fixture")
	const setting, url, hidden = "p:g:k=private-setting", "https://example.invalid/private-url", "PLUGIN:GROUP:KEY=VALUE"
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--name", "x", "--plugin-setting", setting, url}, "--name x --plugin-setting " + hidden + " START_URL"},
		{[]string{"--binary", "--plugin-setting", "--plugin-setting", setting, url}, "--binary --plugin-setting --plugin-setting " + hidden + " START_URL"},
		{[]string{"--binary", "--", "--plugin-setting=" + setting, url}, "--binary -- --plugin-setting=" + hidden + " START_URL"},
		// Here the --display rewrite hits a flag name; only the secrecy matters.
		{[]string{"--binary", "--display", "--plugin-setting", setting, "--", url}, ""},
	} {
		out, err := execNamedFixture(t, mdev, append([]string{"run"}, tc.args...)...)
		if err == nil || strings.Contains(string(out), "private-") || !strings.Contains(string(out), "\n  DISPLAY=:") ||
			(tc.want != "" && !strings.Contains(string(out), " run "+tc.want+"\n")) {
			t.Errorf("%q: %v %s", tc.args, err, out)
		}
	}
}
