package preview

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewStartServeAndDestroy(t *testing.T) {
	t.Setenv("OUROBOROS_PREVIEW_SCREENSHOT_CMD", "off")
	ws := t.TempDir()
	err := os.WriteFile(filepath.Join(ws, "index.html"), []byte("<!doctype html><html><head><title>Demo Preview</title></head><body>Hello Preview</body></html>"), 0o644)
	if err != nil {
		t.Fatalf("write index.html: %v", err)
	}

	mgr := NewManager()
	inst, err := mgr.Start(context.Background(), "wi-1", ws, "abcdef123456")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	if !strings.HasPrefix(inst.URL, "http://127.0.0.1:") {
		t.Fatalf("unexpected URL: %s", inst.URL)
	}
	if !inst.CaptureDegraded || inst.CaptureWarning == "" || !strings.Contains(string(inst.ScreenshotData), "Demo Preview") {
		t.Fatalf("expected degraded SVG summary with title, got degraded=%v warn=%q data=%s", inst.CaptureDegraded, inst.CaptureWarning, string(inst.ScreenshotData))
	}

	resp, err := http.Get(inst.URL)
	if err != nil {
		t.Fatalf("GET preview failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "Hello Preview") {
		t.Fatalf("unexpected preview response: status=%d body=%s", resp.StatusCode, string(body))
	}

	if err := mgr.Stop("wi-1"); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if _, ok := mgr.Get("wi-1"); ok {
		t.Fatal("expected instance removed after Stop")
	}
	if _, err := http.Get(inst.URL); err == nil {
		t.Fatal("expected preview URL to be unreachable after Stop")
	}
}

func TestPreviewEgoDefaultAndObservableDegradation(t *testing.T) {
	mgr := NewManager()

	// 1. Custom PNG capture succeeds -> Degraded=false, ContentType=image/png.
	wsWeb := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsWeb, "index.html"), []byte("<h1>Web UI</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OUROBOROS_PREVIEW_SCREENSHOT_CMD", `printf '\x89PNG\r\n\x1a\n' > "$OUTPUT_PATH"`)
	snapOK, err := mgr.CaptureSnapshot(context.Background(), "wi-ok", wsWeb, "sha-1")
	if err != nil {
		t.Fatalf("CaptureSnapshot failed: %v", err)
	}
	if snapOK.Degraded || snapOK.Warning != "" || snapOK.ContentType != "image/png" {
		t.Fatalf("expected non-degraded PNG snapshot, got %+v", snapOK)
	}

	// 2. Capture command fails -> Observable Degradation (Degraded=true, warning, SVG fallback).
	t.Setenv("OUROBOROS_PREVIEW_SCREENSHOT_CMD", `echo "browser crashed" >&2; exit 1`)
	snapFail, err := mgr.CaptureSnapshot(context.Background(), "wi-fail", wsWeb, "sha-2")
	if err != nil {
		t.Fatalf("CaptureSnapshot failed: %v", err)
	}
	if !snapFail.Degraded || !strings.Contains(snapFail.Warning, "browser crashed") || snapFail.ContentType != "image/svg+xml" {
		t.Fatalf("expected observable degradation with warning, got %+v", snapFail)
	}

	// 3. Non-web repo (no index.html / preview.sh) -> Degraded=true with explicit non-web warning.
	t.Setenv("OUROBOROS_PREVIEW_SCREENSHOT_CMD", "")
	wsNoWeb := t.TempDir()
	if err := os.WriteFile(filepath.Join(wsNoWeb, "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	snapNoWeb, err := mgr.CaptureSnapshot(context.Background(), "wi-cli", wsNoWeb, "sha-3")
	if err != nil {
		t.Fatalf("CaptureSnapshot failed: %v", err)
	}
	if !snapNoWeb.Degraded || !strings.Contains(snapNoWeb.Warning, "Web") || snapNoWeb.ContentType != "image/svg+xml" {
		t.Fatalf("expected non-web degradation notice, got %+v", snapNoWeb)
	}
}
