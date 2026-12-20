//go:build unix

package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSmokeNamedAutoStart(t *testing.T) {
	mdev := buildTestMdev(t)
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("MOVIAN_CORE", "")
	t.Setenv("MOVIAN_SMOKES_PATH", "")
	t.Setenv("MDEV_TEST_SMOKE_MARK", "1")
	t.Setenv("MDEV_TEST_PREVIEW", "1") // enumerate loaded -p arguments in fake log
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	core := makeCore(t, "c")
	for _, path := range []string{"build.debug", "glwskins", "res", "support/devtools/smokes", "support/devtools/demo"} {
		if err := os.MkdirAll(filepath.Join(core, path), 0700); err != nil {
			t.Fatal(err)
		}
	}
	core, err = filepath.EvalSymlinks(core)
	if err != nil {
		t.Fatal(err)
	}
	worker := filepath.Join(core, "build.debug", "movian")
	write := func(path, value string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(core, path), []byte(value), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("build.debug/movian", "#!/bin/sh\nMDEV_TEST_ATTACHED=1 exec "+strconv.Quote(self)+" -test.run=^TestDev5NamedFixture$ -- \"$@\"\n", 0700)
	write("support/devtools/smokes/pass.json", `{"name":"pass","describe":"fixture","needs":{"plugin":"support/devtools/demo","binary":"build.debug/movian"},"steps":[{"do":"assert_prop","path":"global/navigators/current/currentpage/model/type","equals":"home"}]}`, 0600)
	write("support/devtools/smokes/fail.json", `{"name":"fail","describe":"fixture","needs":{"plugin":null,"binary":"build.debug/movian"},"steps":[{"do":"sleep","seconds":0},{"do":"assert_log","must_match":"must-not-occur"}]}`, 0600)
	write("support/devtools/smokes/hold.json", `{"name":"hold","describe":"fixture","needs":{"plugin":null,"binary":"build.debug/movian"},"steps":[{"do":"action","name":"Back","count":1},{"do":"sleep","seconds":4},{"do":"assert_prop","path":"global/navigators/current/currentpage/model/type","equals":"home"}]}`, 0600)
	good := func(args ...string) []byte {
		t.Helper()
		out, e := execNamedFixture(t, mdev, args...)
		if e != nil {
			t.Fatalf("%v: %v: %s", args, e, out)
		}
		return out
	}
	state := func(name string) runtimeNamedState {
		t.Helper()
		dir, e := runtimeNamedDir(name, false)
		if e != nil {
			t.Fatal(e)
		}
		s, e := runtimeNamedRead(dir)
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	t.Cleanup(func() {
		for _, name := range []string{"owned", "failing", "live", "replacement"} {
			_, _ = execNamedFixture(t, mdev, "stop", "--name", name)
		}
	})
	good("smoke", "run", "pass", "--name", "owned", "--core", core)
	s := state("owned")
	if live, err := smokeNamedLive("owned"); err != nil || live {
		t.Fatalf("auto-started instance still holds lease: %v %v", live, err)
	}
	log, err := os.ReadFile(s.Log)
	if err != nil || !strings.Contains(string(log), "fixture loaded -p "+filepath.Join(core, "support", "devtools", "demo")) ||
		!strings.Contains(string(log), "cache/viewpreview") {
		t.Fatalf("needs.plugin or embedded helper missing: %s %v", log, err)
	}
	if out, err := execNamedFixture(t, mdev, "smoke", "run", "fail", "--name", "failing", "--core", core); err == nil || !strings.Contains(string(out), "required log pattern absent") {
		t.Fatalf("failing scenario: %v %s", err, out)
	}
	_ = state("failing")
	if live, err := smokeNamedLive("failing"); err != nil || live {
		t.Fatalf("failed smoke did not stop its session: %v %v", live, err)
	}

	receipt := good("run", "--name", "live", "--binary", worker)
	var public map[string]any
	if err := json.Unmarshal(receipt, &public); err != nil || public["control"] != nil || public["witness"] != nil {
		t.Fatalf("public receipt exposes private fields: %s", receipt)
	}
	witness := state("live").Witness
	if out, err := execNamedFixture(t, mdev, "smoke", "run", "pass", "--name", "live", "--core", core); err == nil || !strings.Contains(string(out), "lacks smoke plugin") {
		t.Fatalf("existing wrong plugin set: %v %s", err, out)
	}
	good("smoke", "run", "hold", "--name", "live", "--core", core, "--allow-ui-actions")
	if live, err := smokeNamedLive("live"); err != nil || !live || state("live").Witness != witness {
		t.Fatalf("smoke replaced or stopped preexisting session: %v %v", live, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	cmd := exec.CommandContext(ctx, mdev, "smoke", "run", "hold", "--name", "replacement", "--core", core, "--allow-ui-actions")
	if err := cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	var result error
	done := make(chan struct{})
	go func() { result = cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	deadline := time.Now().Add(6 * time.Second)
	for {
		dir, err := runtimeNamedDir("replacement", false)
		if err == nil {
			s, err := runtimeNamedRead(dir)
			if err == nil && s.Ready {
				log, readErr := os.ReadFile(s.Log)
				if readErr == nil && strings.Contains(string(log), "smoke fixture action entered") {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("auto-start smoke did not enter its action step")
		}
		time.Sleep(30 * time.Millisecond)
	}
	good("stop", "--name", "replacement")
	good("run", "--name", "replacement", "--binary", worker)
	witness = state("replacement").Witness
	<-done
	if result == nil {
		t.Fatal("smoke did not notice that its instance was replaced")
	}
	if live, err := smokeNamedLive("replacement"); err != nil || !live || state("replacement").Witness != witness {
		t.Fatalf("cleanup touched replacement: %v %v", live, err)
	}
}
