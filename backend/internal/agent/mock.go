package agent

import (
	"context"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type MockAdapter struct{}

func NewMockAdapter() *MockAdapter {
	return &MockAdapter{}
}

func (a *MockAdapter) Name() string {
	return "mock"
}

func (a *MockAdapter) GenerateSpec(_ context.Context, req SpecRequest) (SpecResult, error) {
	entries, err := os.ReadDir(req.WorkspaceDir)
	var files []string
	if err == nil {
		for _, e := range entries {
			if e.Name() == ".git" {
				continue
			}
			files = append(files, e.Name())
		}
		sort.Strings(files)
	}
	plan := fmt.Sprintf(
		"1. Scope: Inspect workspace files (%s) and implement %q.\n2. Changes: Update index.html and application notes matching requirement: %s\n3. Acceptance: Deterministic repo verify checks pass and ephemeral preview renders updated page.",
		strings.Join(files, ", "),
		req.Title,
		req.Description,
	)
	return SpecResult{Plan: plan}, nil
}

func (a *MockAdapter) ExecuteCoding(_ context.Context, req CodingRequest, emit func(string)) (CodingResult, error) {
	if emit != nil {
		emit(fmt.Sprintf("[mock-agent] starting coding attempt=%d for %s", req.Attempt, req.WorkItemID))
	}

	if strings.Contains(req.Description, "[block]") && req.Attempt == 1 && req.FailureLogs == "" && req.ReviewFeedback == "" {
		if emit != nil {
			emit("[mock-agent] encountered [block] condition, requesting human intervention")
		}
		return CodingResult{}, fmt.Errorf("%w: requirement flagged [block] waiting for human clarification", ErrAgentBlocked)
	}

	// Simulate an initial verification failure that auto-fixes on retry when [fail-once] is requested.
	verifyStatus := "PASS"
	if strings.Contains(req.Description, "[fail-once]") && req.Attempt == 1 {
		verifyStatus = "FAIL"
		if emit != nil {
			emit("[mock-agent] wrote initial implementation (verify-status=FAIL to simulate retry loop)")
		}
	} else if emit != nil && req.FailureLogs != "" {
		emit("[mock-agent] detected prior verify failure logs; applying automated fix")
	}

	if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "verify-status.txt"), []byte(verifyStatus+"\n"), 0o644); err != nil {
		return CodingResult{}, err
	}

	feedbackBlock := ""
	if strings.TrimSpace(req.ReviewFeedback) != "" {
		feedbackBlock = fmt.Sprintf(`<p data-testid="preview-feedback">Review Addressed: %s</p>`, html.EscapeString(req.ReviewFeedback))
		if emit != nil {
			emit(fmt.Sprintf("[mock-agent] addressing review feedback: %s", req.ReviewFeedback))
		}
	}

	pageHTML := fmt.Sprintf(`<!doctype html>
<html lang="zh-CN">
<head>
  <meta charset="utf-8" />
  <title>%s - Ephemeral Preview</title>
  <style>
    body { font-family: system-ui, -apple-system, sans-serif; margin: 40px; background: #0f172a; color: #e2e8f0; }
    .card { max-width: 720px; padding: 24px; border-radius: 12px; background: #1e293b; border: 1px solid #334155; }
    .badge { display: inline-block; padding: 4px 10px; border-radius: 999px; background: #10b981; color: #052e16; font-weight: 700; font-size: 12px; }
  </style>
</head>
<body>
  <main class="card">
    <span class="badge">Preview Verified (Attempt %d)</span>
    <h1 data-testid="preview-title">%s</h1>
    <p data-testid="preview-description">%s</p>
    %s
  </main>
</body>
</html>
`,
		html.EscapeString(req.Title),
		req.Attempt,
		html.EscapeString(req.Title),
		html.EscapeString(req.Description),
		feedbackBlock,
	)

	if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "index.html"), []byte(pageHTML), 0o644); err != nil {
		return CodingResult{}, err
	}

	readmeUpdate := fmt.Sprintf("# Sample App\n\n- Work Item: %s\n- Title: %s\n- Attempt: %d\n", req.WorkItemID, req.Title, req.Attempt)
	if req.ReviewFeedback != "" {
		readmeUpdate += fmt.Sprintf("- Review Addressed: %s\n", req.ReviewFeedback)
	}
	if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "README.md"), []byte(readmeUpdate), 0o644); err != nil {
		return CodingResult{}, err
	}

	if emit != nil {
		emit("[mock-agent] updated index.html and README.md")
	}
	return CodingResult{Summary: fmt.Sprintf("MockAgent applied changes on attempt %d", req.Attempt)}, nil
}
