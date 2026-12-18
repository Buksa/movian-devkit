package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func resolveCore(explicit string) (root, source string, err error) {
	root, source = explicit, "--core"
	if root == "" {
		root, source = os.Getenv("MOVIAN_CORE"), "MOVIAN_CORE"
	}
	if root == "" {
		config := os.Getenv("MOVIAN_SDK_CONFIG")
		if config == "" {
			base, err := os.UserConfigDir()
			if err != nil {
				return "", "", fmt.Errorf("locate SDK config: %w", err)
			}
			config = filepath.Join(base, "movian-sdk", "config.json")
		}
		info, err := os.Stat(config)
		if err != nil {
			return "", "", fmt.Errorf("no core configured: set MOVIAN_CORE or write %s: %w", config, err)
		}
		if !info.Mode().IsRegular() || info.Size() > maxConfigBytes {
			return "", "", errors.New("SDK config must be a regular file no larger than 256 KiB")
		}
		file, err := os.Open(config)
		if err != nil {
			return "", "", err
		}
		defer file.Close()
		data, err := io.ReadAll(io.LimitReader(file, maxConfigBytes+1))
		if err != nil {
			return "", "", err
		}
		var conf struct {
			Core string `json:"core"`
		}
		if len(data) > maxConfigBytes || json.Unmarshal(data, &conf) != nil || conf.Core == "" {
			return "", "", fmt.Errorf("SDK config %s needs a nonempty core path", config)
		}
		root, source = conf.Core, config
	}
	if !filepath.IsAbs(root) || hasControl(root) {
		return "", "", fmt.Errorf("core from %s must be an absolute path", source)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", fmt.Errorf("core from %s: %w", source, err)
	}
	cCore := regularCoreFile(root, "support/configure.inc") && regularCoreFile(root, "src/prop/prop.h")
	goCore := regularCoreFile(root, "go.mod") && regularCoreFile(root, "internal/ui/glw/glw.go")
	if !cCore && !goCore {
		return "", "", fmt.Errorf("%s from %s does not look like a Movian source root", root, source)
	}
	return root, source, nil
}

func regularCoreFile(root, path string) bool {
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(path)))
	return err == nil && info.Mode().IsRegular()
}

func runCoreCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(stderr)
	explicit := fs.String("core", "", "absolute path to a Movian source checkout")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(stderr, "mdev:", args[0], "takes no positional arguments")
		return 2
	}
	root, source, err := resolveCore(*explicit)
	if err != nil {
		fmt.Fprintln(stderr, "mdev:", err)
		return 1
	}
	if args[0] == "core" {
		fmt.Fprintln(stdout, root)
		return 0
	}
	p := "movian"
	if runtime.GOOS == "windows" {
		p += ".exe"
	}
	binary := filepath.Join(root, "build.debug", p)
	info, err := os.Stat(binary)
	executable := err == nil && info.Mode().IsRegular() && (runtime.GOOS == "windows" || info.Mode().Perm()&0111 != 0)
	var newer *int
	if executable {
		n := 0
		if filepath.WalkDir(filepath.Join(root, "src"), func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.Type().IsRegular() && strings.EqualFold(filepath.Ext(path), ".c") {
				sourceInfo, err := d.Info()
				if err != nil {
					return err
				}
				if sourceInfo.ModTime().After(info.ModTime()) {
					n++
				}
			}
			return nil
		}) == nil {
			newer = &n
		}
	}
	return encode(stdout, stderr, map[string]any{
		"core": root, "resolved_via": source, "debug_binary_candidate": binary,
		"debug_binary_executable": executable, "newer_c_sources": newer,
		"generated_types":      regularCoreFile(root, "generated/movian-api.d.ts"),
		"generated_metadata":   regularCoreFile(root, "generated/movian-metadata.json"),
		"connection_attempted": false,
	})
}

func coreArtifactDefault(name string) string {
	// Preserve the existing direct environment form for an artifact-only root.
	// The SDK configuration fallback still needs a designated Movian checkout.
	if root := os.Getenv("MOVIAN_CORE"); root != "" {
		return filepath.Join(root, "generated", name)
	}
	root, _, err := resolveCore("")
	if err != nil {
		return ""
	}
	return filepath.Join(root, "generated", name)
}
