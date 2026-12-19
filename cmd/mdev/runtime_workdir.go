package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// C Movian development builds resolve dataroot:// relative to their
// checkout. Distributable Movian Go builds use bundled resources and do not
// need a checkout; only the known C debug-build layout is inferred.
func runtimeWorkDir(binary, explicit string) (string, error) {
	root := explicit
	if root == "" {
		candidate := binary
		if resolved, err := filepath.EvalSymlinks(binary); err == nil {
			candidate = resolved
		}
		build := filepath.Dir(candidate)
		if filepath.Base(candidate) != "movian" || filepath.Base(build) != "build.debug" {
			return "", nil
		}
		root = filepath.Dir(build)
	}
	if !filepath.IsAbs(root) || hasControl(root) {
		return "", fmt.Errorf("--core must be an absolute C Movian checkout path")
	}
	path, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", fmt.Errorf("resolve C Movian core: %w", err)
	}
	if !regularCoreFile(path, "support/configure.inc") || !regularCoreFile(path, "src/prop/prop.h") {
		return "", fmt.Errorf("%s is not a C Movian core: expected support/configure.inc and src/prop/prop.h", path)
	}
	for _, relative := range []string{"res", "glwskins"} {
		info, err := os.Stat(filepath.Join(path, relative))
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("C Movian core has no %s directory: %s", relative, path)
		}
	}
	return path, nil
}
