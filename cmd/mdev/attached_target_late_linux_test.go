package main

import (
	"context"
	"net"
	"os"
	"testing"
	"time"
)

func TestNamedWitnessWaitsForLateAccept(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	// Connect is complete, but the exact server fd does not exist yet.
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", l.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	state := runtimeNamedState{PID: os.Getpid(), ProcStart: namedProcessStart(os.Getpid())}
	if state.ProcStart == "" {
		t.Fatal("process starttime unavailable")
	}
	if namedOwnsPeer(state.PID, conn.RemoteAddr().(*net.TCPAddr), conn.LocalAddr().(*net.TCPAddr)) {
		t.Fatal("unaccepted connection already witnessed")
	}
	result := make(chan error, 1)
	go func() {
		result <- waitNamedRuntimePeer(ctx, conn, state, func() error { return nil })
	}()
	select {
	case err := <-result:
		t.Fatalf("witness completed before the late accept: %v", err)
	case <-time.After(1100 * time.Millisecond):
	}
	peer, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	if err := <-result; err != nil {
		t.Fatalf("accepted socket never became visible: %v", err)
	}
}
