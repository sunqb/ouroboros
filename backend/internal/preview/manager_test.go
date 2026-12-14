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
	if !strings.Contains(string(inst.ScreenshotData), "Demo Preview") {
		t.Fatalf("expected page title in evidence image, got %s", string(inst.ScreenshotData))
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
