package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const smokePopupPath = "global/popups"

func (r smokeRunner) popupCount(ctx context.Context) (int, error) {
	p, err := r.c.prop(ctx, r.t.URL, smokePopupPath)
	if errors.Is(err, propertyStatus(http.StatusNotFound)) {
		// C may not have created this property yet.
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if p.isDirectory() {
		return len(p.Children), nil
	}
	if p.Value == "0" || p.Value == "(void)" {
		return 0, nil
	}
	return 0, errors.New("unexpected popup queue property")
}

func (r smokeRunner) popupRouteState(ctx context.Context, route string) (bool, bool, error) {
	p, err := r.c.prop(ctx, r.t.URL, currentPagePath+"url")
	if err != nil || p.Value != route {
		return false, false, err
	}
	kind, err := r.c.prop(ctx, r.t.URL, currentPagePath+"model/type")
	if err != nil && !errors.Is(err, propertyStatus(http.StatusNotFound)) {
		return true, false, err
	}
	if kind.Value == "openerror" {
		return true, false, errors.New("route opened as an error rather than parking on a popup")
	}
	load, err := r.c.prop(ctx, r.t.URL, currentPagePath+"model/loading")
	if err != nil && !errors.Is(err, propertyStatus(http.StatusNotFound)) {
		return true, false, err
	}
	return true, load.Value == "0", nil
}

// Called only after a matched, fresh navigator trace with an empty pre-open
// queue. HTTP exposes anonymous indexed children, not stable popup IDs. Refuse
// an ambiguous queue rather than attempting to dismiss a bystander.
func (r smokeRunner) expectPopup(ctx context.Context, route string) (string, error) {
	var parkedSince time.Time
	for {
		onRoute, finished, err := r.popupRouteState(ctx, route)
		if err != nil {
			return "", err
		}
		if !onRoute {
			parkedSince = time.Time{}
		} else {
			if finished {
				return "", errors.New("expected a parked route, but the page reported ready; no popup was answered")
			}
			n, err := r.popupCount(ctx)
			if err != nil {
				return "", fmt.Errorf("cannot attribute popup: %w", err)
			}
			switch n {
			case 0:
				parkedSince = time.Time{}
			case 1:
				if parkedSince.IsZero() {
					parkedSince = time.Now()
				} else if time.Since(parkedSince) >= 250*time.Millisecond {
					return r.releasePopup(ctx, route)
				}
			default:
				return "", fmt.Errorf("%d popups pending; cannot attribute them and will not answer any", n)
			}
		}
		if err := runtimeSleep(ctx, 100*time.Millisecond); err != nil {
			return "", fmt.Errorf("expected route to park on a popup, but no attributable popup was observed: %w", err)
		}
	}
}

func (r smokeRunner) releasePopup(ctx context.Context, route string) (string, error) {
	onRoute, finished, err := r.popupRouteState(ctx, route)
	if err != nil || !onRoute || finished {
		return "", errors.New("route changed or reported ready before popup teardown; no popup was answered")
	}
	n, err := r.popupCount(ctx)
	if err != nil || n != 1 {
		return "", errors.New("popup queue changed before teardown; no popup was answered")
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body := url.Values{"action": {"Cancel"}}.Encode()
	req, err := http.NewRequestWithContext(wait, http.MethodPost, r.t.URL+"/api/prop/"+smokePopupPath+"/*0/eventSink", strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := r.c.Do(req)
	if err != nil {
		return "", fmt.Errorf("cannot cancel parked popup: %w", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("cannot cancel parked popup: HTTP %d", resp.StatusCode)
	}
	// The action was enqueued, not necessarily delivered. Never send
	// repeated Cancel actions: another popup may have appeared meanwhile.
	for {
		n, err := r.popupCount(wait)
		if err != nil {
			return "", fmt.Errorf("cannot verify popup teardown: %w", err)
		}
		if n == 0 {
			return "route parked on one popup; Cancel sent and popup queue drained", nil
		}
		if n != 1 {
			return "", errors.New("popup queue changed after Cancel; no additional popup was answered")
		}
		if err := runtimeSleep(wait, 100*time.Millisecond); err != nil {
			return "", fmt.Errorf("popup queue did not drain after Cancel: %w", err)
		}
	}
}
