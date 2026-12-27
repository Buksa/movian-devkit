package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
)

// Coding agents set these for the commands they run: Claude Code, OMP and
// opencode (the first two), Codex, and Orca chat sessions.
var agentVariables = []string{"AI_AGENT", "CLAUDECODE", "CODEX_THREAD_ID", "ORCA_STRUCTURED_SESSION"}

func agentVariable() string {
	for _, key := range agentVariables {
		if os.Getenv(key) != "" {
			return key
		}
	}
	return ""
}

// playerDisplay returns the X11 display to force on a player, or "" to leave
// the environment alone. A player started by an agent gets only a display
// served by a process named Xvfb: display numbers do not tell a desktop from
// a private one. This stops accidents; it does not authenticate the server.
// startURL is the caller's start URL, if any: the refusal must not print it.
func playerDisplay(display string, allowDesktop bool, startURL string) (string, error) {
	agent := agentVariable()
	if agent == "" || allowDesktop {
		return display, nil
	}
	if display == "" {
		display = os.Getenv("DISPLAY")
	}
	if x11Display.MatchString(display) && servedByXvfb(display) {
		return display, nil
	}
	return "", errors.New("refusing to start a player on the desktop: " + agent +
		" shows that an agent runs mdev, and no private Xvfb display is selected.\n" + privateDisplayHint(startURL))
}

func x11Socket(number int) string { return fmt.Sprintf("/tmp/.X11-unix/X%d", number) }

func x11NumberTaken(number int) bool {
	for _, path := range []string{fmt.Sprintf("/tmp/.X%d-lock", number), x11Socket(number)} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			return true
		}
	}
	conn, err := net.DialTimeout("unix", "@"+x11Socket(number), time.Second)
	if err == nil {
		conn.Close()
	}
	return err == nil
}

// privateDisplayHint repeats this command line on another Xvfb display.
// Like parseRuntimeFlags, it does not print plugin settings or the start URL.
func privateDisplayHint(startURL string) string {
	const allow = "If the user asked for a window on their desktop, add --allow-desktop to the mdev command."
	if runtime.GOOS != "linux" {
		return "A private display can be verified only on Linux. " + allow
	}
	number := 99
	for number < 1000 && x11NumberTaken(number) {
		number++
	}
	display := fmt.Sprintf(":%d", number)
	replace := map[string]string{"display": display, "plugin-setting": "PLUGIN:GROUP:KEY=VALUE"}
	args, redacted := slices.Clone(os.Args), false
	for i := 1; i < len(args) && args[i] != "--"; i++ {
		name, _, inline := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(args[i], "-"), "-"), "=")
		value, ok := replace[name]
		if !ok || !strings.HasPrefix(args[i], "-") {
			continue
		}
		redacted = redacted || name == "plugin-setting"
		if inline {
			args[i] = "--" + name + "=" + value
		} else if i++; i < len(args) {
			args[i] = value
		}
	}
	if last := len(args) - 1; startURL != "" && args[last] == startURL {
		args[last], redacted = "START_URL", true
	}
	for i, arg := range args {
		args[i] = shellWord(arg)
	}
	hint := "Start a private display, then run the same command on it:\n" +
		"  nohup Xvfb " + display + " -screen 0 1280x720x24 -nolisten tcp >/dev/null 2>&1 & echo \"Xvfb PID: $!\"; sleep 1\n" +
		"  DISPLAY=" + display + " " + strings.Join(args, " ") + "\n"
	if redacted {
		hint += "First fill in the placeholders: mdev does not print plugin settings or start URLs.\n"
	}
	return hint + "Use another number if Xvfb fails. Stop that Xvfb by its PID after the session ends. " + allow
}

var plainShellWord = regexp.MustCompile(`^[a-zA-Z0-9_@%+=:,./-]+$`)

func shellWord(s string) string {
	if plainShellWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// XDG_RUNTIME_DIR stays: audio needs it. A toolkit can still find the default
// Wayland socket there, so the selectors of both toolkits in the players'
// sources, GLFW and GTK, are pinned to X11.
func runtimeX11Environment(env []string, display string) []string {
	result := make([]string, 0, len(env)+2)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "GLFW_PLATFORM", "GDK_BACKEND":
			continue
		}
		result = append(result, entry)
	}
	return append(result, "DISPLAY="+display, "GLFW_PLATFORM=x11", "GDK_BACKEND=x11")
}
