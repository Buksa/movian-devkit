package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func lifecycleTestPath(root, name string, preferred bool) string {
	dir := "gdb"
	if preferred {
		dir = "lifecycle"
	}
	return filepath.Join(root, "support", "devtools", dir, name)
}

func TestResolveLifecycleArtifact(t *testing.T) {
	for _, name := range []string{"inventory.json", "lifecycle_test_plugin"} {
		t.Run(name, func(t *testing.T) {
			for _, tc := range []struct {
				name           string
				modern, legacy bool
			}{
				{"new-only", true, false},
				{"old-only", false, true},
				{"both", true, true},
				{"neither", false, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					root, err := filepath.EvalSymlinks(t.TempDir())
					if err != nil {
						t.Fatal(err)
					}
					for i, present := range []bool{tc.modern, tc.legacy} {
						if !present {
							continue
						}
						path := lifecycleTestPath(root, name, i == 0)
						if name == "lifecycle_test_plugin" {
							path = filepath.Join(path, "plugin.json")
						}
						lspTestFile(t, path, "{}", 0600)
					}
					got, err := resolveLifecycleArtifact(root, name)
					if !tc.modern && !tc.legacy {
						if err == nil || !strings.Contains(err.Error(), "support/devtools/lifecycle/"+name) || !strings.Contains(err.Error(), "support/devtools/gdb/"+name) {
							t.Fatalf("missing artifact diagnostic: %q, %v", got, err)
						}
					} else if want := lifecycleTestPath(root, name, tc.modern); err != nil || got != want {
						t.Fatalf("artifact = %q, %v; want %q", got, err, want)
					}
				})
			}
		})
	}
}

func TestResolveLifecycleArtifactRejectsUnsafeCandidates(t *testing.T) {
	outside := t.TempDir()
	externalFile := lspTestFile(t, filepath.Join(outside, "inventory.json"), "{}", 0600)
	lspTestFile(t, filepath.Join(outside, "plugin.json"), "{}", 0600)
	for _, tc := range []struct{ name, artifact, leaf, dst string }{
		{"inventory-symlink", lifecycleInventory, lifecycleInventory, externalFile},
		{"plugin-dir-symlink", lifecycleTestPlugin, lifecycleTestPlugin, outside},
		{"manifest-symlink", lifecycleTestPlugin, lifecycleTestPlugin + "/plugin.json", externalFile},
		{"parent-symlink", lifecycleInventory, "", outside},
		{"inventory-is-a-directory", lifecycleInventory, lifecycleInventory, ""},
		{"plugin-manifest-is-a-directory", lifecycleTestPlugin, lifecycleTestPlugin + "/plugin.json", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			path := lifecycleTestPath(root, tc.leaf, true)
			if tc.dst == "" {
				if err := os.MkdirAll(path, 0700); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(tc.dst, path); err != nil {
					t.Skipf("cannot create test symlink: %v", err)
				}
			}
			if got, err := resolveLifecycleArtifact(root, tc.artifact); got != "" || err == nil {
				t.Fatalf("accepted unsafe artifact: %q, %v", got, err)
			}
		})
	}
}

func TestGDBAnalyzeResolvesLifecycleInventory(t *testing.T) {
	root := t.TempDir()
	lspTestFile(t, filepath.Join(root, "support", "configure.inc"), "", 0600)
	lspTestFile(t, filepath.Join(root, "src", "prop", "prop.h"), "", 0600)
	lspTestFile(t, lifecycleTestPath(root, "inventory.json", true), `{"entries":[{"initFn":"init_a","finiFn":"fini_a","group":"G"}]}`, 0600)
	path := lspTestFile(t, filepath.Join(root, "events.jsonl"), string(newGDBAnalysisFixture(false).bytes(t)), 0600)
	var out, errs bytes.Buffer
	code := run(context.Background(), []string{"gdb", "analyze", "--core", root, "--plugin-id", "fixture", path}, nil, &out, &errs)
	if code != 0 || !strings.Contains(out.String(), `"eventCount"`) {
		t.Fatalf("analyze with new path only: exit %d, %s / %s", code, out.String(), errs.String())
	}
}
