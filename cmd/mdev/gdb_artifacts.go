package main

import (
	"fmt"
	"path/filepath"
)

const (
	lifecycleInventory   = "inventory.json"
	lifecycleTestPlugin  = "lifecycle_test_plugin"
	lifecycleArtifactDir = "support/devtools/lifecycle/"
	legacyGDBArtifactDir = "support/devtools/gdb/"
)

func lifecycleLocations(name string) string {
	return lifecycleArtifactDir + name + " (preferred), or " + legacyGDBArtifactDir + name + " (legacy)"
}

// Only resolve the two checkout-owned artifacts. An in-tree symlink is
// allowed, but neither a file, an ancestor, nor the manifest may escape.
func resolveLifecycleArtifact(root, name string) (string, error) {
	bad := fmt.Errorf("need a usable lifecycle artifact at %s under the selected core", lifecycleLocations(name))
	if !filepath.IsAbs(root) || (name != lifecycleInventory && name != lifecycleTestPlugin) {
		return "", bad
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", bad
	}
	resolveWithin := func(dir, path string) string {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return ""
		}
		rel, err := filepath.Rel(dir, resolved)
		if err != nil || rel == "." || !filepath.IsLocal(rel) {
			return ""
		}
		return resolved
	}
	for _, dir := range []string{lifecycleArtifactDir, legacyGDBArtifactDir} {
		path := resolveWithin(root, filepath.Join(root, filepath.FromSlash(dir+name)))
		if path == "" {
			continue
		}
		if name == lifecycleInventory && regularCoreFile(filepath.Dir(path), filepath.Base(path)) {
			return path, nil
		}
		if name == lifecycleTestPlugin {
			// A usable plugin must be a directory with a regular manifest.
			manifest := resolveWithin(path, filepath.Join(path, "plugin.json"))
			if manifest != "" && regularCoreFile(filepath.Dir(manifest), filepath.Base(manifest)) {
				return path, nil
			}
		}
	}
	return "", bad
}
