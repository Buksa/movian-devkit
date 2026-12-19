package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// For Go builds with no HTTP port log, Linux identifies local LISTEN sockets
// by matching their inodes against descriptors of the exact child.
func runtimeOwnedHTTPPort(ctx context.Context, pid int) int {
	root := fmt.Sprintf("/proc/%d", pid)
	files, e := os.ReadDir(filepath.Join(root, "fd"))
	if e != nil {
		return 0
	}
	owns := map[string]bool{}
	for _, f := range files {
		link, e := os.Readlink(filepath.Join(root, "fd", f.Name()))
		if e == nil && strings.HasPrefix(link, "socket:[") && strings.HasSuffix(link, "]") {
			owns[link[8:len(link)-1]] = true
		}
	}
	for _, table := range []string{"tcp", "tcp6"} {
		b, e := os.ReadFile(filepath.Join(root, "net", table))
		if e != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			row := strings.Fields(line)
			if len(row) < 10 || row[3] != "0A" || !owns[row[9]] {
				continue
			}
			_, s, ok := strings.Cut(row[1], ":")
			if !ok {
				continue
			}
			if n, e := strconv.ParseUint(s, 16, 16); e == nil && n > 0 && runtimeTryPort(ctx, int(n)) {
				return int(n)
			}
		}
	}
	return 0
}
