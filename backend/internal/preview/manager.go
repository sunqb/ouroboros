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
	WorkItemID      string
	URL             string
	HeadSHA         string
	ScreenshotData  []byte
	ContentType     string
	CaptureDegraded bool
	CaptureWarning  string
	server          *http.Server
	cmd             *exec.Cmd
}

type SnapshotResult struct {
	Data        []byte
	ContentType string
	Degraded    bool
	Warning     string
}

var captureMu sync.Mutex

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
func (m *Manager) CaptureSnapshot(ctx context.Context, workItemID, workspaceDir, headSHA string) (SnapshotResult, error) {
	inst, err := startEphemeral(ctx, workItemID, workspaceDir, headSHA)
	if err != nil {
		return SnapshotResult{}, err
	}
	stopInstance(inst)
	return SnapshotResult{
		Data:        inst.ScreenshotData,
		ContentType: inst.ContentType,
		Degraded:    inst.CaptureDegraded,
		Warning:     inst.CaptureWarning,
	}, nil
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
	shot, ctype, degraded, warning := buildScreenshotEvidence(
		ctx,
		workItemID,
		workspaceDir,
		previewScript,
		previewURL,
		headSHA,
		pageTitle,
		heading,
		statusCode,
	)
	inst.ScreenshotData = shot
	inst.ContentType = ctype
	inst.CaptureDegraded = degraded
	inst.CaptureWarning = warning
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

func hasWebUI(workspaceDir, previewScript string) bool {
	if previewScript != "" {
		return true
	}
	root := resolveStaticRoot(workspaceDir)
	info, err := os.Stat(filepath.Join(root, "index.html"))
	return err == nil && !info.IsDir()
}

func buildScreenshotEvidence(
	ctx context.Context,
	workItemID,
	workspaceDir,
	previewScript,
	url,
	sha,
	pageTitle,
	heading string,
	statusCode int,
) ([]byte, string, bool, string) {
	degraded := false
	warning := ""

	if !hasWebUI(workspaceDir, previewScript) {
		degraded = true
		warning = "项目未包含 Web 界面入口（无 preview.sh / index.html），已降级为轻量摘要快照"
	} else {
		cmdTpl := strings.TrimSpace(os.Getenv("OUROBOROS_PREVIEW_SCREENSHOT_CMD"))
		switch strings.ToLower(cmdTpl) {
		case "off", "none", "svg":
			degraded = true
			warning = "已通过配置禁用真实浏览器截图，使用轻量摘要快照"
		case "":
			pngData, capErr := captureWithEgoBrowser(ctx, url)
			if capErr == nil && len(pngData) > 0 {
				return pngData, "image/png", false, ""
			}
			degraded = true
			if capErr != nil {
				warning = fmt.Sprintf("ego-browser 真实截图失败（%s），已降级为轻量摘要快照", shortenDiag(capErr.Error()))
			} else {
				warning = "ego-browser 未产出截图文件，已降级为轻量摘要快照"
			}
		default:
			pngData, capErr := runCustomScreenshotCmd(ctx, cmdTpl, url)
			if capErr == nil && len(pngData) > 0 {
				return pngData, "image/png", false, ""
			}
			degraded = true
			if capErr != nil {
				warning = fmt.Sprintf("自定义截图命令失败（%s），已降级为轻量摘要快照", shortenDiag(capErr.Error()))
			} else {
				warning = "自定义截图命令未产出有效图片，已降级为轻量摘要快照"
			}
		}
	}

	svgBytes, svgType := renderFallbackSVG(workItemID, url, sha, pageTitle, heading, statusCode)
	return svgBytes, svgType, degraded, warning
}

func shortenDiag(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len([]rune(s)) > 140 {
		r := []rune(s)
		return string(r[:140]) + "..."
	}
	return s
}

func runCustomScreenshotCmd(ctx context.Context, cmdTpl, previewURL string) ([]byte, error) {
	tmpPNG, err := os.CreateTemp("", "ouroboros-shot-*.png")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpPNG.Name()
	_ = tmpPNG.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	capCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(capCtx, "sh", "-c", cmdTpl)
	cmd.Env = append(os.Environ(), "PREVIEW_URL="+previewURL, "OUTPUT_PATH="+tmpPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(out))
		if detail != "" {
			return nil, fmt.Errorf("%w: %s", err, detail)
		}
		return nil, err
	}
	data, err := os.ReadFile(tmpPath)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("empty screenshot output")
	}
	return data, nil
}

func captureWithEgoBrowser(ctx context.Context, previewURL string) ([]byte, error) {
	if _, err := exec.LookPath("ego-browser"); err != nil {
		return nil, errors.New("未检测到 ego-browser CLI")
	}
	captureMu.Lock()
	defer captureMu.Unlock()

	tmpDir, err := os.MkdirTemp("", "ouroboros-ego-shot-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	outPath := filepath.Join(tmpDir, "preview.png")
	script := fmt.Sprintf(`
const PREVIEW_URL = %q;
const OUTPUT_PATH = %q;
let task = null;
try {
  task = await taskSpace("ouroboros-shot-" + Date.now());
  const page = task.page("p1");
  await page.goto(PREVIEW_URL);
  await page.waitForTimeout(300);
  try {
    await page.screenshot({ path: OUTPUT_PATH });
  } catch (err) {
    const msg = String(err);
    if (msg.includes("PageUnresponsiveError") || msg.includes("EGO_PAGE_UNRESPONSIVE")) {
      await page.screenshot({ path: OUTPUT_PATH });
    } else {
      throw err;
    }
  }
} finally {
  if (task) {
    await task.finish({ keep: [] }).catch(() => {});
  }
}
`, previewURL, outPath)

	capCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(capCtx, "ego-browser", "nodejs")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		detail := strings.TrimSpace(string(out))
		if detail != "" {
			return nil, fmt.Errorf("%w: %s", err, detail)
		}
		return nil, err
	}
	data, err := os.ReadFile(outPath)
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("empty PNG output")
	}
	return data, nil
}

func renderFallbackSVG(workItemID, url, sha, pageTitle, heading string, statusCode int) ([]byte, string) {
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
