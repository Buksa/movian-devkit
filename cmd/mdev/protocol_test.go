package main

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProtocolDuplicateCommandsRemoved(t *testing.T) {
	for _, verb := range []string{"open", "action", "prop"} {
		_, errOut := cli(t, 2, "agent", verb, "page:home")
		if !strings.Contains(errOut, "unknown agent command") {
			t.Fatal(errOut)
		}
	}
}

func TestProtocolMutationsRequireVerifiedNamedTarget(t *testing.T) {
	var calls, debug, gc, ws atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case systemPath:
			if r.Method == http.MethodPost {
				debug.Add(1)
				if err := r.ParseForm(); err != nil || r.Form.Get("debug") != "on" {
					t.Error("wrong debug form", err)
				}
				w.WriteHeader(200)
				return
			}
			fixtureValue(w, "systemname", "verified")
		case "/api/ecmascript/stats":
			fmt.Fprint(w, "--- plugin ---\nMemory usage, current: 5 bytes, peak: 15\n")
		case "/api/ecmascript/gc":
			gc.Add(1)
			w.WriteHeader(200)
		case "/api/stpp":
			ws.Add(1)
			w.WriteHeader(403)
		default:
			fixture(w, r)
		}
	}))
	defer server.Close()
	p := "global/app/systemname"
	for _, a := range [][]string{
		{"agent", "prop-debug", p, "on", "--base-url", server.URL},
		{"diag", "--gc", "--base-url", server.URL},
		{"stpp", "--set", p + "=new", "--base-url", server.URL},
	} {
		cli(t, 2, a...)
	}
	if calls.Load() != 0 {
		t.Fatal("a raw address was contacted for a mutation")
	}
	for _, tc := range []struct {
		witness string
		code    int
	}{{"", 2}, {"wrong", 1}, {"verified", 0}} {
		cfg := configFile(t, target{Runtime: "movian-go", URL: server.URL, ExpectedSystemName: tc.witness})
		flags := []string{"--config", cfg, "--target", "tv"}
		cli(t, tc.code, append([]string{"agent", "prop-debug", p, "on"}, flags...)...)
		cli(t, tc.code, append([]string{"diag", "--gc"}, flags...)...)
		stppCode := tc.code
		if stppCode == 0 {
			stppCode = 1
		} // fixture deliberately refuses WebSocket upgrade
		cli(t, stppCode, append([]string{"stpp", "--set", p + "=new"}, flags...)...)
		if tc.code != 0 && (debug.Load() != 0 || gc.Load() != 0 || ws.Load() != 0) {
			t.Fatal("unverified target was sent a mutation or WebSocket connection")
		}
	}
	if debug.Load() != 1 || gc.Load() != 1 || ws.Load() != 1 {
		t.Fatalf("positive targets absent: debug=%d gc=%d ws=%d", debug.Load(), gc.Load(), ws.Load())
	}
}
func TestProtocolStatDiff(t *testing.T) {
	before := protocolStats("--- plugin ---\nLoaded from /private\nMemory usage, current: 10 bytes, peak: 15\nwidget: 2 active", false)
	after := protocolStats("--- plugin ---\nMemory usage, current: 5 bytes, peak: 15\nwidget: 1 active", false)
	if _, ok := before["plugin"]["loaded_from"]; ok {
		t.Fatal("private path included")
	}
	delta := protocolDelta(before, after)["plugin"].(map[string]any)
	if delta["memory_current_delta"] != int64(-5) || delta["native_instance_deltas"].(map[string]int64)["widget"] != -1 {
		t.Fatal(delta)
	}
}
func TestProtocolSTPPHello(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, rw, e := w.(http.Hijacker).Hijack()
		if e != nil {
			return
		}
		defer c.Close()
		key := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(key[:]))
		_ = rw.Flush()
		frame := make([]byte, 9)
		for i := range frame {
			frame[i], e = rw.ReadByte()
			if e != nil {
				return
			}
		}
		if frame[0] != 130 || frame[1] != 131 || frame[6]^frame[2] != 0 || frame[7]^frame[3] != 3 || frame[8]^frame[4] != 0 {
			return
		}
		_, _ = rw.Write(append([]byte{130, 19, 0, 3}, make([]byte, 17)...))
		_ = rw.Flush()
	}))
	defer server.Close()
	var out, errors bytes.Buffer
	code, handled := runProtocolCommand(context.Background(), []string{"stpp", "--base-url", server.URL, "--binary-hello"}, &out, &errors)
	if code != 0 || !handled || !strings.Contains(out.String(), `"version":3`) {
		t.Fatalf("code=%d handled=%v output=%q error=%q", code, handled, out.String(), errors.String())
	}
}
