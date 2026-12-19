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
	timeout, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(timeout, "tcp4", address)
	if err != nil {
		return nil, err
	}
	// The exact accepted socket, not merely the listening port, must
	// be owned by the originally launched process. Do not send any bytes
	// to an unrelated service, even if it mimics Movian's properties.
	for {
		if namedOwnsPeer(state.PID, conn.RemoteAddr().(*net.TCPAddr), conn.LocalAddr().(*net.TCPAddr)) &&
			namedProcessStart(state.PID) == state.ProcStart {
			if err = check(); err == nil {
				return conn, nil
			}
			break
		}
		if err = runtimeSleep(timeout, 15*time.Millisecond); err != nil {
			err = errors.New("session identity witness did not match the connected socket; refusing to use this port")
			break
		}
	}
	_ = conn.Close()
	return nil, err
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
