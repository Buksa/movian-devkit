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
	"testing"
)

func TestProtocolAgentProp(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(fixture))
	defer server.Close()
	var out, errors bytes.Buffer
	code, handled := runProtocolCommand(context.Background(), []string{"agent", "prop", "global/navigators/current/currentpage/url", "--base-url", server.URL}, &out, &errors)
	if code != 0 || !handled || !strings.Contains(out.String(), "page:home") {
		t.Fatalf("code=%d handled=%v output=%q error=%q", code, handled, out.String(), errors.String())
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
