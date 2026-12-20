package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (r smokeRunner) reload(ctx context.Context, js bool) (string, error) {
	action := "ReloadUI"
	if js {
		action = "ReloadData"
		// An explicit attachment has no authoritative list of loaded dev
		// plugins. Don't send an unverifiable JS reload to it.
		if r.t.Runtime == "movian-go" && (r.selection.session == "" || len(r.reloadPlugins) == 0) {
			return "", errors.New("Movian Go ReloadData not sent: no owned development plugin list")
		}
	}
	if r.logPath == "" {
		return "", errors.New("reload verification requires a runtime log")
	}

	var out, diagnostic bytes.Buffer
	code := runtimeReload(ctx, r.c, r.t, r.logPath, action, r.reloadPlugins, 2*time.Second, &out, &diagnostic)
	if diagnostic.Len() != 0 {
		return "", errors.New(strings.TrimSpace(diagnostic.String()))
	}
	var result struct {
		OK        bool                  `json:"ok"`
		Plugins   []runtimeReloadResult `json:"plugins"`
		GLWErrors []string              `json:"glw_errors"`
	}
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		return "", fmt.Errorf("%s did not produce a verification result: %w", action, err)
	}
	ok := code == 0 && result.OK
	if !js {
		if !ok {
			return "", fmt.Errorf("GLW errors after ReloadUI: %s", strings.Join(result.GLWErrors, "; "))
		}
		return "ReloadUI: no GLW errors in fresh log", nil
	}
	details := make([]string, 0, len(result.Plugins))
	hasEvidence := false
	for _, p := range result.Plugins {
		hasEvidence = hasEvidence || p.Status == "reloaded" || p.Status == "failed"
		details = append(details, fmt.Sprintf("%s: %s (%s)", p.Plugin, p.Status, p.Detail))
	}
	if !hasEvidence && r.t.Runtime == "movian-go" {
		return "", errors.New("Movian Go reports no reload evidence after ReloadData")
	}
	if !ok {
		return "", fmt.Errorf("JS reload failed: %s", strings.Join(details, "; "))
	}
	return "JS reload: " + strings.Join(details, "; "), nil
}
