//go:build unix

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDev5NamedAttachedCLI(t *testing.T) {
	mdev := buildTestMdev(t)
	d := t.TempDir()
	t.Setenv("HOME", d)
	t.Setenv("XDG_CONFIG_HOME", d)
	worker := filepath.Join(d, "fixture")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// fixture must exec so the supervisor owns the program itself.
	if err = os.WriteFile(worker, []byte("#!/bin/sh\nMDEV_TEST_ATTACHED=1 exec "+strconv.Quote(self)+" -test.run=^TestDev5NamedFixture$ -- \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) ([]byte, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, mdev, args...).CombinedOutput()
	}
	good := func(args ...string) []byte {
		t.Helper()
		out, err := cmd(args...)
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return out
	}
	bad := func(t *testing.T, msg string, args ...string) {
		t.Helper()
		out, err := cmd(args...)
		if err == nil || !strings.Contains(string(out), msg) {
			t.Fatalf("%v wanted failure %q, got %v: %s", args, msg, err, out)
		}
	}
	t.Cleanup(func() { _, _ = cmd("stop", "--name", "devtest") })
	out := good("run", "--name", "devtest", "--binary", worker, "-p", d)
	var receipt runtimeNamedState
	if err := json.Unmarshal(out, &receipt); err != nil || receipt.Witness != "" || receipt.Port == 0 || !receipt.Ready {
		t.Fatalf("start receipt: %v %s", err, out)
	}
	dir := filepath.Dir(receipt.Log)
	state, err := runtimeNamedRead(dir)
	if err != nil || state.Witness == "" || len(state.Plugins) != 1 || state.Plugins[0] != d {
		t.Fatalf("missing private state: %+v %v", state, err)
	}
	good("probe", "--name", "devtest")
	good("open", "--name", "devtest", "settings:")
	good("key", "--name", "devtest", "Back")
	good("props", "--name", "devtest", "global/navigators/current/currentpage/model/type")
	var shot struct{ Path string }
	if err := json.Unmarshal(good("shot", "--name", "devtest"), &shot); err != nil || filepath.Dir(shot.Path) != dir {
		t.Fatalf("default shot: %+v %v", shot, err)
	}
	good("log", "--name", "devtest")
	good("agent", "snapshot", "--name", "devtest")
	good("agent", "prop-debug", "--name", "devtest", "global/app/systemname", "on")
	if out := good("reload", "--name", "devtest", "--js", "--settle", "150ms"); !strings.Contains(string(out), `"status":"reloaded"`) {
		t.Fatalf("reload outcome: %s", out)
	}
	b := `{"name":"test","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"assert_prop","path":"global/navigators/current/currentpage/model/type","one_of":["home",null]}]}`
	if err := os.WriteFile(filepath.Join(d, "test.json"), []byte(b), 0600); err != nil {
		t.Fatal(err)
	}
	good("smoke", "run", "test", "--dir", d, "--name", "devtest")
	b = `{"name":"reload-js","describe":"fixture","needs":{"plugin":null,"binary":"movian"},"steps":[{"do":"reload","js":true}]}`
	if err := os.WriteFile(filepath.Join(d, "reload-js.json"), []byte(b), 0600); err != nil {
		t.Fatal(err)
	}
	out = good("smoke", "run", "reload-js", "--dir", d, "--name", "devtest", "--allow-ui-actions", "--json")
	if !strings.Contains(string(out), state.PreviewHelper+": reloaded") || !strings.Contains(string(out), d+": reloaded") {
		t.Fatalf("missing verified smoke reload outcomes: %s", out)
	}
	bad(t, "mutually exclusive", "key", "--name", "devtest", "--config=", "Back")
	bad(t, "mutually exclusive", "agent", "watch", "--name", "devtest", "--port", "42000", "global/app")

	t.Run("reused-port-no-request", func(t *testing.T) {
		var checks, other atomic.Int32
		foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/prop/"+namedWitnessProp {
				checks.Add(1)
				w.Header().Set("Content-Type", "text/plain")
				fmt.Fprintln(w, "systemname (ref:1 xref:0) is a unrelated-session")
				return
			}
			other.Add(1)
			fixture(w, r)
		}))
		defer foreign.Close()
		address, _ := url.Parse(foreign.URL)
		wrong := state
		wrong.Port, _ = strconv.Atoi(address.Port())
		if err := runtimeNamedSave(dir, wrong); err != nil {
			t.Fatal(err)
		}
		bad(t, "witness did not match", "key", "--name", "devtest", "Back")
		bad(t, "witness did not match", "agent", "watch", "--name", "devtest", "global/app")
		var expected int32
		if namedUsesSystemName {
			expected = 2
		}
		if checks.Load() != expected || other.Load() != 0 {
			t.Fatalf("reused endpoint: witness checks %d, other requests %d", checks.Load(), other.Load())
		}
		if err := runtimeNamedSave(dir, state); err != nil {
			t.Fatal(err)
		}
	})
	good("stop", "--name", "devtest")
	bad(t, "no longer holds its lease", "log", "--name", "devtest")
	good("run", "--name", "devtest", "--binary", worker)
	next, err := runtimeNamedRead(dir)
	if err != nil || next.Witness == state.Witness {
		t.Fatalf("relaunch did not rotate witness: %v", err)
	}
}

func TestDev5NamedFixture(t *testing.T) {
	if os.Getenv("MDEV_TEST_ATTACHED") != "1" {
		return
	}
	var persistent string
	var loaded []string
	for i := 1; i+1 < len(os.Args); i++ {
		switch os.Args[i] {
		case "--persistent":
			persistent = os.Args[i+1]
		case "-p":
			loaded = append(loaded, os.Args[i+1])
		}
	}
	var settings map[string]string
	if namedUsesSystemName {
		raw, err := os.ReadFile(filepath.Join(persistent, "settings", "netinfo"))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &settings); err != nil {
			t.Fatal(err)
		}
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	gate := os.Getenv("MDEV_TEST_FRAME_GATE")
	current := "page:home"
	currentView := ""
	preview := os.Getenv("MDEV_TEST_PREVIEW") == "1"
	if preview {
		for _, path := range loaded {
			fmt.Println("fixture loaded -p", path)
		}
		for _, arg := range os.Args {
			if arg == "--bypass-ecmascript-acl" {
				t.Fatal("must not bypass ACL")
			}
		}
	}
	if gate != "" {
		current = "page:boot"
	}
	present := func(path string) bool {
		_, err := os.Stat(path)
		return err == nil
	}
	var mu sync.Mutex
	fmt.Printf("http-server: Listening on port %d\n", l.Addr().(*net.TCPAddr).Port)
	err = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/api/prop/" + namedWitnessProp:
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintln(w, "systemname (ref:1 xref:0) is a", settings["sysname"])
		case "/api/prop/global/userinterfaces":
			fixtureValue(w, "userinterfaces", "directory\n  ui")
		case "/api/prop/global/userinterfaces/ui":
			fixtureValue(w, "ui", "directory\n  width")
		case "/api/prop/global/userinterfaces/ui/width":
			width := "1280"
			if gate != "" && !present(gate+".frame") {
				width = "0"
				_ = os.WriteFile(gate+".frame-polled", nil, 0600)
			}
			fixtureValue(w, "width", width)
		case "/api/prop/global/navigators/current/currentpage/url":
			if gate != "" && current == "page:boot" {
				_ = os.WriteFile(gate+".url-polled", nil, 0600)
				if present(gate + ".home") {
					current = "page:home"
				}
			}
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintln(w, "url (ref:1 xref:0) is a", current)
		case "/api/prop/" + currentPagePath + "model/metadata/title":
			if os.Getenv("MDEV_TEST_SMOKE_GO_ROUTE") == "true" {
				fixtureValue(w, "title", "Go fixture")
			} else {
				fixture(w, r)
			}
		case "/api/prop/" + currentPagePath + "model/metadata/glwview":
			fixtureValue(w, "glwview", currentView)
		case "/api/input/action/ReloadUI":
			w.WriteHeader(http.StatusNoContent)
		case "/api/open":
			if preview && strings.HasPrefix(r.URL.Query().Get("url"), "viewpreview:show:") {
				current = r.URL.Query().Get("url")
				currentView = dev10FixtureRender(t, w, current, persistent)
				return
			}
			if gate == "" || (present(gate+".frame") && current == "page:home") {
				current = r.URL.Query().Get("url")
			}
			if os.Getenv("MDEV_TEST_SMOKE_GO_ROUTE") == "true" {
				w.WriteHeader(http.StatusFound)
			}
		case "/api/input/action/ReloadData":
			for _, plugin := range loaded {
				fmt.Println("plugins [INFO]: Reloaded dev plugin: file://" + plugin)
			}
		case "/api/input/action/Back":
			if os.Getenv("MDEV_TEST_SMOKE_MARK") == "1" {
				fmt.Println("smoke fixture action entered")
			}
		case "/api/screenshot/raw":
			_ = png.Encode(w, image.NewRGBA(image.Rect(0, 0, 1, 1)))
		case "/api/prop/global/navigators/current/currentpage/model/loading":
			w.Header().Set("Content-Type", "text/plain")
			fmt.Fprintln(w, "loading (ref:1 xref:0) is a 0")
		default:
			fixture(w, r)
		}
	}))
	t.Fatal(err)
}

func TestDev5NamedWitnessRequiresSameConnection(t *testing.T) {
	var foreignCalls atomic.Int32
	token := "012345678901234567890123456789aa"
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/prop/"+namedWitnessProp {
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Connection", "close")
			fmt.Fprintln(w, "systemname (ref:1 xref:0) is a mdev-"+token)
			return
		}
		foreignCalls.Add(1)
	}))
	defer s.Close()
	conn, err := dialNamedWitness(context.Background(), s.Listener.Addr().String(), token, func() error { return nil })
	if conn != nil {
		_ = conn.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "persistent connection") || foreignCalls.Load() != 0 {
		t.Fatalf("closed witness connection was accepted: %v", err)
	}
}
