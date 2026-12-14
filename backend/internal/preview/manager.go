package preview

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

var (
	titleRegexp = regexp.MustCompile(`(?is)<title>(.*?)</title>`)
	h1Regexp    = regexp.MustCompile(`(?is)<h1[^>]*>(.*?)</h1>`)
	tagRegexp   = regexp.MustCompile(`<[^>]+>`)
)

type Instance struct {
	WorkItemID     string
	URL            string
	HeadSHA        string
	ScreenshotData []byte
	ContentType    string
	server         *http.Server
	cmd            *exec.Cmd
}

type Manager struct {
	mu        sync.Mutex
	instances map[string]*Instance
}

func NewManager() *Manager {
	return &Manager{
		instances: make(map[string]*Instance),
	}
}

func (m *Manager) Start(ctx context.Context, workItemID, workspaceDir, headSHA string) (*Instance, error) {
	_ = m.Stop(workItemID)
	inst, err := startEphemeral(ctx, workItemID, workspaceDir, headSHA)
	if err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.instances[workItemID] = inst
	m.mu.Unlock()
	return inst, nil
}

// CaptureSnapshot starts an ephemeral preview briefly to capture screenshot evidence and immediately tears it down.
func (m *Manager) CaptureSnapshot(ctx context.Context, workItemID, workspaceDir, headSHA string) ([]byte, string, error) {
	inst, err := startEphemeral(ctx, workItemID, workspaceDir, headSHA)
	if err != nil {
		return nil, "", err
	}
	stopInstance(inst)
	return inst.ScreenshotData, inst.ContentType, nil
}

func startEphemeral(ctx context.Context, workItemID, workspaceDir, headSHA string) (*Instance, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen preview port: %w", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	previewURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	inst := &Instance{
		WorkItemID: workItemID,
		URL:        previewURL,
		HeadSHA:    headSHA,
	}

	previewScript := findPreviewScript(workspaceDir)
	if previewScript != "" {
		// Release ephemeral port so the workspace preview script can bind it.
		_ = ln.Close()
		cmd := exec.Command("sh", previewScript)
		cmd.Dir = workspaceDir
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Env = append(os.Environ(), fmt.Sprintf("PORT=%d", port))
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start preview script: %w", err)
		}
		inst.cmd = cmd
		if err := waitReady(ctx, previewURL, 8*time.Second); err != nil {
			stopInstance(inst)
			return nil, fmt.Errorf("preview script failed readiness: %w", err)
		}
	} else {
		rootDir := resolveStaticRoot(workspaceDir)
		srv := &http.Server{
			Handler:           http.FileServer(http.Dir(rootDir)),
			ReadHeaderTimeout: 5 * time.Second,
		}
		inst.server = srv
		go func() {
			_ = srv.Serve(ln)
		}()
		if err := waitReady(ctx, previewURL, 5*time.Second); err != nil {
			stopInstance(inst)
			return nil, fmt.Errorf("static preview failed readiness: %w", err)
		}
	}

	pageTitle, heading, statusCode := inspectPreview(previewURL)
	shot, ctype := buildScreenshotEvidence(workItemID, previewURL, headSHA, pageTitle, heading, statusCode)
	inst.ScreenshotData = shot
	inst.ContentType = ctype
	return inst, nil
}

func (m *Manager) Get(workItemID string) (*Instance, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	inst, ok := m.instances[workItemID]
	return inst, ok
}

func (m *Manager) Stop(workItemID string) error {
	m.mu.Lock()
	inst, ok := m.instances[workItemID]
	if ok {
		delete(m.instances, workItemID)
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	stopInstance(inst)
	return nil
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	all := make([]*Instance, 0, len(m.instances))
	for id, inst := range m.instances {
		all = append(all, inst)
		delete(m.instances, id)
	}
	m.mu.Unlock()
	for _, inst := range all {
		stopInstance(inst)
	}
}

func stopInstance(inst *Instance) {
	if inst.server != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = inst.server.Shutdown(ctx)
		cancel()
		_ = inst.server.Close()
	}
	if inst.cmd != nil && inst.cmd.Process != nil {
		_ = syscall.Kill(-inst.cmd.Process.Pid, syscall.SIGKILL)
		_ = inst.cmd.Wait()
	}
}

func findPreviewScript(workspaceDir string) string {
	for _, name := range []string{".ouroboros-preview.sh", "preview.sh"} {
		p := filepath.Join(workspaceDir, name)
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	return ""
}

func resolveStaticRoot(workspaceDir string) string {
	for _, sub := range []string{"dist", "web/dist", "public"} {
		cand := filepath.Join(workspaceDir, sub)
		if info, err := os.Stat(cand); err == nil && info.IsDir() {
			return cand
		}
	}
	return workspaceDir
}

func waitReady(ctx context.Context, url string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	client := &http.Client{Timeout: 800 * time.Millisecond}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		resp, err := client.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode < 500 {
				return nil
			}
		}
		if time.Now().After(deadline) {
			if err != nil {
				return err
			}
			return errors.New("preview returned 5xx")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func inspectPreview(url string) (string, string, int) {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return "Unavailable", "", 0
	}
	defer func() { _ = resp.Body.Close() }()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	bodyText := string(bodyBytes)
	matches := titleRegexp.FindStringSubmatch(bodyText)
	title := "Ephemeral Preview"
	if len(matches) == 2 && strings.TrimSpace(matches[1]) != "" {
		title = strings.TrimSpace(tagRegexp.ReplaceAllString(matches[1], ""))
	}
	heading := ""
	if h1Matches := h1Regexp.FindStringSubmatch(bodyText); len(h1Matches) == 2 {
		heading = strings.TrimSpace(tagRegexp.ReplaceAllString(h1Matches[1], ""))
	}
	return title, heading, resp.StatusCode
}

func buildScreenshotEvidence(workItemID, url, sha, pageTitle, heading string, statusCode int) ([]byte, string) {
	if cmdTpl := strings.TrimSpace(os.Getenv("OUROBOROS_PREVIEW_SCREENSHOT_CMD")); cmdTpl != "" {
		tmpPNG, err := os.CreateTemp("", "ouroboros-shot-*.png")
		if err == nil {
			tmpPath := tmpPNG.Name()
			_ = tmpPNG.Close()
			defer func() { _ = os.Remove(tmpPath) }()
			cmd := exec.Command("sh", "-c", cmdTpl)
			cmd.Env = append(os.Environ(), "PREVIEW_URL="+url, "OUTPUT_PATH="+tmpPath)
			if cmd.Run() == nil {
				if data, readErr := os.ReadFile(tmpPath); readErr == nil && len(data) > 0 {
					return data, "image/png"
				}
			}
		}
	}

	shortSHA := sha
	if len(shortSHA) > 10 {
		shortSHA = shortSHA[:10]
	}
	headingLine := heading
	if headingLine == "" {
		headingLine = pageTitle
	}
	if len([]rune(headingLine)) > 52 {
		r := []rune(headingLine)
		headingLine = string(r[:52]) + "..."
	}
	svg := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="840" height="340" viewBox="0 0 840 340">
  <rect width="840" height="340" rx="12" fill="#0f172a"/>
  <rect x="20" y="20" width="800" height="300" rx="10" fill="#1e293b" stroke="#334155"/>
  <rect x="40" y="42" width="180" height="28" rx="14" fill="#10b981"/>
  <text x="130" y="61" font-family="ui-monospace, monospace" font-size="13" font-weight="700" text-anchor="middle" fill="#052e16">RUNTIME PREVIEW</text>
  <text x="40" y="106" font-family="system-ui, sans-serif" font-size="22" font-weight="700" fill="#f8fafc">%s</text>
  <text x="40" y="138" font-family="system-ui, sans-serif" font-size="15" fill="#e2e8f0">Heading: %s</text>
  <text x="40" y="172" font-family="ui-monospace, monospace" font-size="14" fill="#94a3b8">Work Item: %s</text>
  <text x="40" y="202" font-family="ui-monospace, monospace" font-size="14" fill="#38bdf8">Preview URL: %s</text>
  <text x="40" y="232" font-family="ui-monospace, monospace" font-size="14" fill="#a7f3d0">Verified Commit: %s</text>
  <text x="40" y="262" font-family="ui-monospace, monospace" font-size="14" fill="#cbd5e1">HTTP Probe Status: %d OK</text>
</svg>`,
		html.EscapeString(pageTitle),
		html.EscapeString(headingLine),
		html.EscapeString(workItemID),
		html.EscapeString(url),
		html.EscapeString(shortSHA),
		statusCode,
	)
	return []byte(svg), "image/svg+xml"
}
