package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strings"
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
// served by Xvfb: display numbers do not tell a desktop from a private one.
func playerDisplay(display string, allowDesktop bool) (string, error) {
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
		" shows that an agent runs mdev, and no private Xvfb display is selected.\n" + privateDisplayHint())
}

// privateDisplayHint repeats this command line on an unused Xvfb display.
func privateDisplayHint() string {
	const allow = "If the user asked for a window on their desktop, add --allow-desktop to the mdev command."
	if runtime.GOOS != "linux" {
		return "A private display can be verified only on Linux. " + allow
	}
	number := 99
	for ; number < 1000; number++ {
		if _, err := os.Lstat(fmt.Sprintf("/tmp/.X%d-lock", number)); os.IsNotExist(err) {
			break
		}
	}
	display := fmt.Sprintf(":%d", number)
	args := slices.Clone(os.Args)
	for i, arg := range args {
		switch {
		case (arg == "--display" || arg == "-display") && i+1 < len(args):
			args[i+1] = display
		case strings.HasPrefix(arg, "--display=") || strings.HasPrefix(arg, "-display="):
			args[i] = "--display=" + display
		}
	}
	for i, arg := range args {
		args[i] = shellWord(arg)
	}
	return "Start a private display, then run the same command on it:\n" +
		"  nohup Xvfb " + display + " -screen 0 1280x720x24 -nolisten tcp >/dev/null 2>&1 & echo \"Xvfb PID: $!\"; sleep 1\n" +
		"  DISPLAY=" + display + " " + strings.Join(args, " ") + "\n" +
		"Stop that Xvfb by its PID after the session ends. " + allow
}

var plainShellWord = regexp.MustCompile(`^[a-zA-Z0-9_@%+=:,./-]+$`)

func shellWord(s string) string {
	if plainShellWord.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func runtimeX11Environment(env []string, display string) []string {
	result := make([]string, 0, len(env)+2)
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "GLFW_PLATFORM":
			continue
		}
		result = append(result, entry)
	}
	return append(result, "DISPLAY="+display, "GLFW_PLATFORM=x11")
}
