package agent

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
)

var ErrAgentBlocked = errors.New("agent blocked and requires human guidance")

type SpecRequest struct {
	WorkItemID   string
	Title        string
	Description  string
	ItemType     string
	WorkspaceDir string
}

type SpecResult struct {
	Plan string
}

type CodingRequest struct {
	WorkItemID     string
	Title          string
	Description    string
	ItemType       string
	SpecPlan       string
	WorkspaceDir   string
	Attempt        int
	FailureLogs    string
	ReviewFeedback string
}

type CodingResult struct {
	Summary  string
	Command  string
	Output   string
	ExitCode int
}

type Adapter interface {
	Name() string
	GenerateSpec(ctx context.Context, req SpecRequest) (SpecResult, error)
	ExecuteCoding(ctx context.Context, req CodingRequest, emit func(string)) (CodingResult, error)
}

func buildSpecPrompt(req SpecRequest) string {
	itemType := req.ItemType
	if itemType == "" {
		itemType = "feature"
	}
	extra := ""
	if itemType == "bugfix" {
		extra = "\nBugfix focus: Identify the exact reproduction path and root cause, outline the minimal safe fix, and specify automated regression checks."
	}
	return fmt.Sprintf(
		"Read repository and write a concise implementation plan + acceptance criteria (do not edit files yet) for:\nType: %s\nTitle: %s\nDescription: %s%s",
		itemType,
		req.Title,
		req.Description,
		extra,
	)
}

func buildCodingPrompt(req CodingRequest) string {
	itemType := req.ItemType
	if itemType == "" {
		itemType = "feature"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Implement work item %s.\nType: %s\nTitle: %s\nDescription: %s\n", req.WorkItemID, itemType, req.Title, req.Description)
	if itemType == "bugfix" {
		b.WriteString("\nBugfix instructions: First reproduce and pinpoint the root cause, implement the minimal reliable fix, and add or update automated regression checks so deterministic verification passes.\n")
	}
	if req.SpecPlan != "" {
		fmt.Fprintf(&b, "\nApproved Plan:\n%s\n", req.SpecPlan)
	}
	if req.FailureLogs != "" {
		fmt.Fprintf(&b, "\nPrevious verification failed with:\n%s\nFix all failures.\n", req.FailureLogs)
	}
	if req.ReviewFeedback != "" {
		fmt.Fprintf(&b, "\nHuman review requested changes:\n%s\nAddress every point.\n", req.ReviewFeedback)
	}
	b.WriteString("\nWorkspace rules: Edit and verify files inside the current workspace directory on the current git branch. Do NOT run git push to origin; after you finish, the control plane will automatically run deterministic verification and merge your verified commit into the target repository. If your project has a Web UI or you capture runtime/feature verification screenshots, save them under docs/screenshots/ so the control plane attaches them to the completion summary.\n")
	return b.String()
}

const maxDiagTailBytes = 16 * 1024

func appendDiagTail(buf *strings.Builder, line string) {
	if line == "" {
		return
	}
	if buf.Len() > maxDiagTailBytes {
		s := buf.String()
		buf.Reset()
		buf.WriteString(s[len(s)-maxDiagTailBytes/2:])
	}
	if buf.Len() > 0 {
		buf.WriteByte('\n')
	}
	buf.WriteString(line)
}

func summarizeFailure(err error, streamErr, tail string) error {
	if err == nil {
		return nil
	}
	diag := strings.TrimSpace(streamErr)
	if diag == "" {
		diag = extractDiagnosticLine(tail)
	}
	const maxDiagLen = 400
	if len(diag) > maxDiagLen {
		diag = diag[:maxDiagLen] + "..."
	}
	if diag == "" || strings.Contains(err.Error(), diag) {
		return err
	}
	return fmt.Errorf("%w: %s", err, diag)
}

func extractDiagnosticLine(tail string) string {
	lines := strings.Split(strings.TrimSpace(tail), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "missing_credential") ||
			strings.Contains(lower, "dsh:") ||
			strings.Contains(lower, "error") ||
			strings.Contains(lower, "failed") ||
			strings.Contains(lower, "fatal") {
			return line
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// runStreamingCommand reads unbounded line lengths safely (e.g. 80KB+ JSON lines from pi).
// formatLine may return an empty string to suppress noisy internal payloads from emit/tail logs
// while still letting the caller inspect the raw line.
func runStreamingCommand(
	ctx context.Context,
	binary string,
	args []string,
	workDir string,
	stdinText string,
	emit func(string),
	onLine func(rawLine string) (displayLine string),
) (string, int, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = workDir
	if stdinText != "" {
		cmd.Stdin = strings.NewReader(stdinText)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", -1, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return "", -1, fmt.Errorf("start %s: %w", binary, err)
	}

	reader := bufio.NewReaderSize(stdout, 64*1024)
	var diag strings.Builder
	for {
		raw, readErr := reader.ReadString('\n')
		line := strings.TrimSpace(raw)
		if line != "" {
			display := line
			if onLine != nil {
				display = onLine(line)
			}
			if display != "" {
				appendDiagTail(&diag, display)
				if emit != nil {
					emit(display)
				}
			}
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) {
				_ = cmd.Wait()
				return diag.String(), -1, fmt.Errorf("read %s output: %w", binary, readErr)
			}
			break
		}
	}

	if err := cmd.Wait(); err != nil {
		exitCode := -1
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		return diag.String(), exitCode, fmt.Errorf("%s execution failed (exit=%d): %w", binary, exitCode, err)
	}
	return diag.String(), 0, nil
}
