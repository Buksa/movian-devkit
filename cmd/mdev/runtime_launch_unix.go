//go:build unix

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func runtimeLaunchBinary(explicit, config, selected, core string) (string, bool, error) {
	if explicit != "" {
		if !filepath.IsAbs(explicit) || hasControl(explicit) {
			return "", false, fmt.Errorf("--binary must be an absolute path without control characters")
		}
		return explicit, false, nil
	}
	if selected != "" {
		if config == "" {
			config = "mdev.json"
		}
		t, err := loadTarget(config, selected)
		if err != nil {
			return "", false, fmt.Errorf("select launch target: %w", err)
		}
		if t.Binary != "" {
			if err := launchBinaryExecutable(t.Binary); err != nil {
				return "", false, fmt.Errorf("target %q binary %q: %w", selected, t.Binary, err)
			}
			return t.Binary, t.Runtime == "movian-go", nil
		}
	} else if config != "" {
		return "", false, fmt.Errorf("--config requires --target for binary discovery")
	}
	var err error
	if core != "none" {
		core, _, err = resolveCore(core)
		if err == nil {
			core, err = validateCWorkDir(core)
		}
		if err == nil {
			path := filepath.Join(core, "build.debug", "movian")
			err = launchBinaryExecutable(path)
			if err == nil {
				return path, false, nil
			}
		}
	} else {
		err = fmt.Errorf("--core none disables checkout discovery")
	}
	return "", false, fmt.Errorf("no Movian binary found (tried --binary, selected target binary in mdev.json or --config, then $core/build.debug/movian): %w", err)
}

func launchBinaryExecutable(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("not an executable file: %s", path)
	}
	return nil
}
