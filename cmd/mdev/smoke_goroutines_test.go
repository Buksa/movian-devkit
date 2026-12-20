package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSmokeGoroutineFailureEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, status                          string
		owned, matching, witnessed, goRuntime bool
	}{
		{"captured", "captured", true, true, true, true},
		{"truncated", "truncated", true, true, true, true},
		{"timeout", "timeout", true, true, true, true},
		{"http-error", "http-error", true, true, true, true},
		{"redirect", "http-error", true, true, true, true},
		{"reused", "not-applicable", false, true, true, true},
		{"attached", "not-applicable", false, false, false, true},
		{"c-runtime", "not-applicable", true, true, true, false},
		{"replaced", "not-applicable", true, false, true, true},
		{"lost-witness", "not-applicable", true, true, false, true},
		{"dial-rejected", "http-error", true, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests, redirects atomic.Int32
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/not-authorized":
					redirects.Add(1)
					return
				case smokeGoroutineDumpPath:
					if r.Method != http.MethodGet {
						t.Errorf("method = %s; want GET", r.Method)
					}
					requests.Add(1)
				default:
					fixture(w, r)
					return
				}
				switch tc.name {
				case "truncated":
					_, _ = io.WriteString(w, strings.Repeat("G", smokeGoroutineLimit+1))
				case "timeout":
					_, _ = io.WriteString(w, "partial stack\n")
					w.(http.Flusher).Flush()
					<-r.Context().Done()
				case "http-error":
					http.Error(w, "should not retain this body", http.StatusServiceUnavailable)
				case "redirect":
					http.Redirect(w, r, "/not-authorized", http.StatusFound)
				default:
					_, _ = io.WriteString(w, "goroutine 1 [running]:\nfixture.stack()\n")
				}
			}))
			defer ts.Close()
			session := attachedTarget{sessionWitness: "original", target: target{URL: ts.URL, Runtime: "movian-go"}}
			if !tc.goRuntime {
				session.Runtime = "m7"
			}
			var d net.Dialer
			if tc.name != "attached" {
				session.check = func() error { return nil }
				session.dial = func(ctx context.Context, network, addr string) (net.Conn, error) {
					if tc.name == "dial-rejected" {
						return nil, errors.New("fixture denied the exact socket")
					}
					if addr != ts.Listener.Addr().String() || network != "tcp" {
						return nil, errors.New("unexpected diagnostic address")
					}
					return d.DialContext(ctx, network, addr)
				}
			}
			diag := smokeDiagnosticTarget{gdb: gdbWedgeTarget{SessionID: "original"}}
			if !tc.matching {
				diag.gdb.SessionID = "replacement"
			}
			if tc.witnessed {
				diag.verify = func() error { return nil }
			}
			if tc.name == "lost-witness" {
				diag.verify = func() error { return errors.New("lease lost") }
			}
			var stderr bytes.Buffer
			var debuggerCalls int
			result := smokeCollectFailure(&stderr, session, diag, tc.owned, t.TempDir(), "", nil, "fixture failed", func(context.Context, string, string, gdbWedgeTarget) gdbWedgeResult {
				debuggerCalls++
				return gdbWedgeResult{Status: "fixture"}
			})
			if result == nil || result.Goroutines.Status != tc.status {
				t.Fatalf("want %q, bundle=%+v stderr=%s", tc.status, result, &stderr)
			}
			if tc.owned && tc.witnessed && (debuggerCalls != 1 || result.Capture.Status != "fixture") {
				t.Fatalf("goroutine evidence displaced GDB: %+v, calls=%d", result, debuggerCalls)
			}
			wantRequests := int32(1)
			if tc.status == "not-applicable" || tc.name == "dial-rejected" {
				wantRequests = 0
			}
			if requests.Load() != wantRequests || redirects.Load() != 0 {
				t.Fatalf("unexpected goroutine requests=%d, want %d; redirects=%d", requests.Load(), wantRequests, redirects.Load())
			}
			dump := filepath.Join(result.Dir, "goroutines.txt")
			switch tc.status {
			case "captured", "truncated":
				info, err := os.Stat(dump)
				if err != nil || info.Mode().Perm() != 0600 || result.Goroutines.DumpPath != dump {
					t.Fatalf("not a private bundle artifact: %+v, %v", result.Goroutines, err)
				}
				raw, err := os.ReadFile(dump)
				if err != nil {
					t.Fatal(err)
				}
				if tc.status == "captured" && string(raw) != "goroutine 1 [running]:\nfixture.stack()\n" {
					t.Fatalf("bad captured evidence: %q", raw)
				}
				if tc.status == "truncated" && (len(raw) != smokeGoroutineLimit || !bytes.HasSuffix(raw, []byte(smokeGoroutineTruncation))) {
					t.Fatalf("bad truncated evidence: %d bytes or missing truncation marker", len(raw))
				}
			default:
				if _, err := os.Stat(dump); !os.IsNotExist(err) || result.Goroutines.DumpPath != "" || result.Goroutines.Reason == "" {
					t.Fatalf("failure retained data or lacks a reason: %+v, stat=%v", result.Goroutines, err)
				}
			}
		})
	}
}
