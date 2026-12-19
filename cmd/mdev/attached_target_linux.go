package main

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const namedUsesSystemName = false

// PID is only a lookup key. A birth timestamp from the owned exec.Cmd
// distinguishes a recycled PID; it never grants authority to signal a process.
func namedProcessStart(pid int) string {
	if pid < 2 {
		return ""
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	// comm (field 2) may contain spaces or parentheses.
	i := strings.LastIndexByte(string(data), ')')
	if i < 0 {
		return ""
	}
	fields := strings.Fields(string(data[i+1:]))
	if len(fields) < 20 {
		return ""
	}
	return fields[19] // starttime, field 22
}

func dialNamedRuntime(ctx context.Context, address string, state runtimeNamedState, check func() error) (net.Conn, error) {
	if err := check(); err != nil {
		return nil, err
	}
	if state.ProcStart == "" || namedProcessStart(state.PID) != state.ProcStart {
		return nil, errors.New("named session process witness missing or stale; restart the session")
	}
	conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp4", address)
	if err != nil {
		return nil, err
	}
	if err := waitNamedRuntimePeer(ctx, conn, state, check); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func waitNamedRuntimePeer(ctx context.Context, conn net.Conn, state runtimeNamedState, check func() error) error {
	// The kernel can complete connect while the child has yet to call
	// accept. Give the accept/visibility check its own budget, bounded by
	// the caller's deadline. The C runtime can pause for one second after
	// an accept error; allow a small margin for scheduling and procfs.
	timeout, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	// The exact accepted socket, not merely the listening port, must
	// be owned by the originally launched process. Do not send any bytes
	// to an unrelated service, even if it mimics Movian's properties.
	for {
		if err := timeout.Err(); err != nil {
			return fmt.Errorf("session identity witness did not match the connected socket; refusing to use this port: %w", err)
		}
		if namedProcessStart(state.PID) != state.ProcStart {
			return errors.New("named session process witness changed; refusing to use this port")
		}
		if namedOwnsPeer(state.PID, conn.RemoteAddr().(*net.TCPAddr), conn.LocalAddr().(*net.TCPAddr)) &&
			namedProcessStart(state.PID) == state.ProcStart {
			if err := timeout.Err(); err != nil {
				return err
			}
			return check()
		}
		_ = runtimeSleep(timeout, 15*time.Millisecond)
	}
}

func namedOwnsPeer(pid int, server, peer *net.TCPAddr) bool {
	root := "/proc/" + strconv.Itoa(pid)
	s4, p4 := server.IP.To4(), peer.IP.To4()
	if s4 == nil || p4 == nil {
		return false
	}
	socketFDs, err := os.ReadDir(filepath.Join(root, "fd"))
	if err != nil {
		return false
	}
	inodes := map[string]bool{}
	for _, file := range socketFDs {
		link, err := os.Readlink(filepath.Join(root, "fd", file.Name()))
		if err == nil {
			if inode, ok := strings.CutPrefix(link, "socket:["); ok {
				if inode, ok := strings.CutSuffix(inode, "]"); ok {
					inodes[inode] = true
				}
			}
		}
	}
	for _, table := range []string{"tcp", "tcp6"} {
		prefix := ""
		if table == "tcp6" {
			prefix = fmt.Sprintf("0000000000000000%08X", binary.NativeEndian.Uint32([]byte{0, 0, 0xff, 0xff})) // IPv4-mapped socket
		}
		local := fmt.Sprintf("%s%08X:%04X", prefix, binary.NativeEndian.Uint32(s4), server.Port)
		remote := fmt.Sprintf("%s%08X:%04X", prefix, binary.NativeEndian.Uint32(p4), peer.Port)
		data, err := os.ReadFile(filepath.Join(root, "net", table))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			row := strings.Fields(line)
			if len(row) >= 10 && row[1] == local && row[2] == remote && row[3] == "01" && inodes[row[9]] {
				return true
			}
		}
	}
	return false
}
