package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var x11Display = regexp.MustCompile(`^(127\.0\.0\.1)?:[0-9]{1,5}(\.[0-9]{1,3})?$`)

var x11Keys = map[string]string{
	"Top": "Home", "Home": "Home", "Bottom": "End", "End": "End", "Up": "Up",
	"Down": "Down", "Left": "Left", "Right": "Right", "Activate": "Return",
	"Enter": "Return", "Return": "Return", "Back": "Escape", "Escape": "Escape",
}

func runX11(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	bad := func(e any) int { fmt.Fprintln(stderr, "mdev x11:", e); return 2 }
	fail := func(e any) int { fmt.Fprintln(stderr, "mdev x11:", e); return 1 }
	if len(args) < 2 {
		return bad("use x11 key, move, drag or wheel; requires xdotool and an explicitly selected local display")
	}
	action := args[1]
	fs := flag.NewFlagSet("x11 "+action, flag.ContinueOnError)
	fs.SetOutput(stderr)
	display := fs.String("display", "", "explicit local X11 display, e.g. :98 or 127.0.0.1:98")
	name := fs.String("window", "Movian", "exact title of a unique visible window")
	id := fs.Uint64("window-id", 0, "explicit X11 window ID")
	delay := fs.Float64("delay", 0.10, "seconds to wait after focusing")
	n := func(name string) *int { return fs.Int(name, -1, "window-relative "+name) }
	var x, y, x2, y2, steps, count, button *int
	var duration, interval *float64
	var direction *string
	switch action {
	case "key":
	case "move":
		x, y = n("x"), n("y")
	case "drag":
		x, y, x2, y2 = n("from-x"), n("from-y"), n("to-x"), n("to-y")
		steps = fs.Int("steps", 8, "number of motion events (1–100)")
		duration = fs.Float64("duration", 0.25, "seconds of drag motion")
		button = fs.Int("button", 1, "mouse button (1–3)")
	case "wheel":
		x, y = n("x"), n("y")
		direction = fs.String("direction", "", "up or down")
		count = fs.Int("count", 1, "number of wheel events (1–100)")
		interval = fs.Float64("interval", 0.08, "seconds between wheel events")
	default:
		return bad("unknown action")
	}
	if err := fs.Parse(args[2:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	seconds := func(x float64) bool { return x >= 0 && x <= 5 }
	coord := func(x int) bool { return x >= 0 && x <= 32767 }
	format := func(x float64) string { return strconv.FormatFloat(x, 'f', 4, 64) }
	if !x11Display.MatchString(*display) || *id > 0xffffffff || !seconds(*delay) ||
		(*id == 0 && (*name == "" || len(*name) > 128 || hasControl(*name))) {
		return bad("invalid display, window or delay")
	}
	var keyArgs []string
	if action == "key" {
		if fs.NArg() == 0 || fs.NArg() > 32 {
			return bad("expected 1–32 key names after flags")
		}
		for _, key := range fs.Args() {
			k, ok := x11Keys[key]
			if !ok {
				return bad("unknown key: " + key)
			}
			keyArgs = append(keyArgs, "key", k, "sleep", format(*delay))
		}
	} else if fs.NArg() != 0 {
		return bad("unexpected positional arguments")
	}
	if action == "move" && (!coord(*x) || !coord(*y)) ||
		action == "drag" && (!coord(*x) || !coord(*y) || !coord(*x2) || !coord(*y2) ||
			*steps < 1 || *steps > 100 || *button < 1 || *button > 3 || !seconds(*duration)) ||
		action == "wheel" && (((*x != -1 || *y != -1) && (!coord(*x) || !coord(*y))) ||
			(*direction != "up" && *direction != "down") || *count < 1 || *count > 100 ||
			!seconds(*interval) || float64(*count)*(*interval) > 20) {
		return bad("invalid coordinates, direction or gesture duration")
	}
	tool, err := exec.LookPath("xdotool")
	if err != nil {
		return fail("xdotool not found; it is the optional X11/XTEST backend")
	}
	env := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "DISPLAY=") {
			env = append(env, entry)
		}
	}
	env = append(env, "DISPLAY="+*display)
	invoke := func(c context.Context, a ...string) ([]byte, error) {
		cmd := exec.CommandContext(c, tool, a...)
		cmd.Env = env
		return cmd.Output()
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	win := strconv.FormatUint(*id, 10)
	if *id == 0 {
		result, err := invoke(ctx, "search", "--onlyvisible", "--name", "^"+regexp.QuoteMeta(*name)+"$")
		if err != nil {
			return fail("no matching visible window on the selected display")
		}
		ids := strings.Fields(string(result))
		if len(ids) != 1 {
			return fail("window title is ambiguous; pass --window-id")
		}
		id, err := strconv.ParseUint(ids[0], 10, 32)
		if err != nil || id == 0 {
			return fail("unexpected window ID")
		}
		win = ids[0]
	}
	move := func(x, y int) []string {
		return []string{"mousemove", "--window", win, strconv.Itoa(x), strconv.Itoa(y)}
	}
	cmd := []string{"windowraise", win, "windowfocus", "--sync", win, "sleep", format(*delay)}
	switch action {
	case "key":
		cmd = append(cmd, keyArgs...)
	case "move":
		cmd = append(cmd, move(*x, *y)...)
	case "drag":
		cmd = append(cmd, move(*x, *y)...)
		cmd = append(cmd, "mousedown", strconv.Itoa(*button))
		for i := 1; i <= *steps; i++ {
			f := float64(i) / float64(*steps)
			cmd = append(cmd, move(*x+int(math.Round(float64(*x2-*x)*f)), *y+int(math.Round(float64(*y2-*y)*f)))...)
			cmd = append(cmd, "sleep", format(*duration/float64(*steps)))
		}
		cmd = append(cmd, "mouseup", strconv.Itoa(*button))
	case "wheel":
		if *x == -1 {
			geometry, err := invoke(ctx, "getwindowgeometry", "--shell", win)
			if err != nil {
				return fail("could not read window geometry")
			}
			w, h := 0, 0
			for _, line := range strings.Split(string(geometry), "\n") {
				k, v, _ := strings.Cut(line, "=")
				switch k {
				case "WIDTH":
					w, _ = strconv.Atoi(v)
				case "HEIGHT":
					h, _ = strconv.Atoi(v)
				}
			}
			if w < 1 || h < 1 || !coord(w/2) || !coord(h/2) {
				return fail("invalid window geometry")
			}
			*x, *y = w/2, h/2
		}
		cmd = append(cmd, move(*x, *y)...)
		b := "4"
		if *direction == "down" {
			b = "5"
		}
		cmd = append(cmd, "click", "--repeat", strconv.Itoa(*count), "--delay", strconv.Itoa(int(*interval*1000)), b)
	}
	if _, err := invoke(ctx, cmd...); err != nil {
		if action == "drag" {
			release, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_, _ = invoke(release, "mouseup", strconv.Itoa(*button))
		}
		return fail(err)
	}
	return encode(stdout, stderr, map[string]any{"display": *display, "window_id": win, "input_sent": true, "application_effect_verified": false})
}
