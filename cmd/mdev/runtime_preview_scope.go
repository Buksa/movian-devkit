package main

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const previewPluginID = "devtools_viewpreview"
const previewStorageID = previewPluginID + "@dev"

func runtimeFindPreviewHelper(plugins []string) string {
	helper := func(dir string) bool {
		data, err := runtimeReadBounded(filepath.Join(dir, "plugin.json"), 256<<10)
		if err != nil {
			return false
		}
		var manifest struct{ ID, Type, File string }
		if json.Unmarshal(data, &manifest) != nil ||
			manifest.ID != previewPluginID || manifest.Type != "ecmascript" || manifest.File != "viewpreview.js" {
			return false
		}
		info, err := os.Stat(filepath.Join(dir, manifest.File))
		return err == nil && info.Mode().IsRegular()
	}
	for _, dir := range plugins {
		if helper(dir) {
			return dir
		}
	}
	return ""
}

//go:embed viewpreview/plugin.json viewpreview/viewpreview.js viewpreview/views/error.view
var embeddedPreviewHelper embed.FS

func runtimeWritePreviewHelper(cache string) (string, error) {
	err := fs.WalkDir(embeddedPreviewHelper, "viewpreview", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		dst := filepath.Join(cache, filepath.FromSlash(path))
		if entry.IsDir() {
			return os.Mkdir(dst, 0700)
		}
		data, err := embeddedPreviewHelper.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0600)
	})
	return runtimeEmbeddedPreviewPath(cache), err
}

func runtimeEmbeddedPreviewPath(cache string) string {
	return filepath.Join(cache, "viewpreview")
}

func runtimeMakePreviewStage(profile string) (string, error) {
	dir := profile
	for _, part := range []string{"plugins", previewStorageID} {
		dir = filepath.Join(dir, part)
		if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		info, err := os.Lstat(dir)
		if err != nil || !info.IsDir() {
			return "", fmt.Errorf("preview storage component %q is not a real directory", dir)
		}
	}
	return os.MkdirTemp(dir, "mdev-preview-")
}

func runtimePreviewAllowed(path string, roots []string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("read preview input %q: %w", path, err)
	}
	for _, root := range roots {
		rel, err := filepath.Rel(root, abs)
		if err != nil || rel == "." || !filepath.IsLocal(rel) {
			continue
		}
		info, err := os.Stat(abs)
		if err != nil || !info.Mode().IsRegular() {
			return "", fmt.Errorf("preview input %q must be a regular file", path)
		}
		return abs, nil
	}
	return "", fmt.Errorf("preview input %q is outside this session's dev plugin directories; start it with -p DIR", path)
}

func runtimeValidatePreviewStage(profileDir, stageDir string) error {
	// Do not follow a symlink into another profile or request staging root.
	profile, profileErr := filepath.EvalSymlinks(profileDir)
	stage, stageErr := filepath.EvalSymlinks(stageDir)
	if profileErr != nil || stageErr != nil ||
		stage != filepath.Join(profile, "plugins", previewStorageID, filepath.Base(stageDir)) {
		return errors.New("viewpreview staging is not in the session's helper storage")
	}
	return nil
}

func runtimePreviewInputs(t attachedTarget, view, fixture string) (abs, viewPath, fixturePath, renderDir string, err error) {
	if t.check == nil {
		// Explicit attaches have no owned profile or local scope to stage in.
		abs, err = filepath.Abs(view)
		if err != nil {
			return
		}
		viewPath = runtimePreviewPath(abs)
		if fixture != "" {
			fixturePath, err = filepath.Abs(fixture)
			if err == nil {
				fixturePath = runtimePreviewPath(fixturePath)
			}
		}
		return
	}
	if t.PreviewHelper == "" || t.PreviewStage == "" {
		err = errors.New("this session has no viewpreview helper; restart without --no-preview-helper or explicitly load the helper with -p")
		return
	}
	roots := append(append([]string(nil), t.Plugins...), t.PreviewHelper)
	abs, err = runtimePreviewAllowed(view, roots)
	if err != nil {
		return
	}
	if filepath.Ext(abs) != ".view" || hasControl(abs) {
		err = errors.New("preview requires a .view file without control characters in its path")
		return
	}
	var fixtureData []byte
	if fixture != "" {
		var path string
		path, err = runtimePreviewAllowed(fixture, roots)
		if err != nil {
			return
		}
		fixtureData, err = runtimeReadBounded(path, 4<<20)
		if err != nil {
			return
		}
	}
	if err = t.check(); err != nil {
		return
	}
	if err = runtimeValidatePreviewStage(t.Profile, t.PreviewStage); err != nil {
		return
	}
	renderDir, err = os.MkdirTemp(t.PreviewStage, "render-")
	if err != nil {
		return
	}
	defer func() {
		if err != nil {
			_ = os.RemoveAll(renderDir)
		}
	}()
	// C native/fs expects the helper storage path as a raw absolute path.
	// GLW's normal #include retains the included file's source location so
	// relative imports/assets and diagnostics still point at the project.
	viewPath = filepath.Join(renderDir, filepath.Base(abs))
	quoted := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(runtimePreviewPath(abs))
	err = os.WriteFile(viewPath, []byte("#include \""+quoted+"\"\n"), 0600)
	if err == nil && fixture != "" {
		fixturePath = filepath.Join(renderDir, "fixture.json")
		err = os.WriteFile(fixturePath, fixtureData, 0600)
	}
	// Keep the old raw storage contract for explicitly supplied helpers.
	embedded := t.PreviewHelper == runtimeEmbeddedPreviewPath(filepath.Join(filepath.Dir(t.Profile), "cache"))
	if err == nil && embedded && t.Runtime == "movian-go" {
		viewPath = runtimePreviewPath(viewPath)
		if fixturePath != "" {
			fixturePath = runtimePreviewPath(fixturePath)
		}
	}
	return
}

// Only prune this session's own render directories, after the replacement
// view has been confirmed. The caller holds the per-stage preview lock.
func runtimePrunePreviewRenders(current string) error {
	stage := filepath.Dir(current)
	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), "render-") && entry.Name() != filepath.Base(current) {
			if err := os.RemoveAll(filepath.Join(stage, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func runtimePreviewGLWError(line string) bool {
	return strings.Contains(line, "GLW") && (strings.Contains(line, "[ERROR]") || strings.Contains(line, "|E|"))
}
