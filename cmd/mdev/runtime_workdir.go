package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// C Movian development builds resolve dataroot:// relative to their
// checkout. Do not apply C-specific SDK configuration to a standalone
// runtime unless the binary matches the C build layout.
func runtimeWorkDir(binary, explicit string, warning io.Writer) (string, error) {
	if explicit == "none" {
		return "", nil
	}
	if explicit != "" {
		return validateCWorkDir(explicit)
	}
	candidate := binary
	if resolved, err := filepath.EvalSymlinks(binary); err == nil {
		candidate = resolved
	}
	build := filepath.Dir(candidate)
	if filepath.Base(candidate) != "movian" || !strings.HasPrefix(filepath.Base(build), "build.") {
		return "", nil
	}
	inferred, inferredErr := validateCWorkDir(filepath.Dir(build))
	if inferredErr == nil {
		return inferred, nil
	}
	root, _, err := resolveCore("")
	if err == nil {
		var path string
		path, err = validateCWorkDir(root)
		if err == nil {
			if warning != nil {
				fmt.Fprintf(warning, "mdev: using configured core %s for binary in %s\n", path, filepath.Dir(build))
			}
			return path, nil
		}
	}
	return "", fmt.Errorf("C Movian binary %s needs a verified checkout; set --core: inferred core: %v; configured core: %w", binary, inferredErr, err)
}

func validateCWorkDir(root string) (string, error) {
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
