package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type CodexAdapter struct {
	Binary string
	Model  string
}

func NewCodexAdapter() *CodexAdapter {
	return &CodexAdapter{
		Binary: "codex",
		Model:  strings.TrimSpace(os.Getenv("OUROBOROS_CODEX_MODEL")),
	}
}

func (a *CodexAdapter) Name() string {
	return "codex"
}

func (a *CodexAdapter) BuildSpecArgs(prompt string) []string {
	args := []string{"exec", "--sandbox", "read-only", "--ephemeral"}
	if a.Model != "" {
		args = append(args, "-m", a.Model)
	}
	return append(args, prompt)
}

func (a *CodexAdapter) BuildCodingArgs(prompt string) []string {
	args := []string{"exec", "--sandbox", "workspace-write", "--approve-for-me", "--ephemeral", "--json"}
	if a.Model != "" {
		args = append(args, "-m", a.Model)
	}
	return append(args, prompt)
}

func (a *CodexAdapter) GenerateSpec(ctx context.Context, req SpecRequest) (SpecResult, error) {
	cmd := exec.CommandContext(ctx, a.Binary, a.BuildSpecArgs(buildSpecPrompt(req))...)
	cmd.Dir = req.WorkspaceDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return SpecResult{}, fmt.Errorf("codex spec failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return SpecResult{Plan: strings.TrimSpace(string(out))}, nil
}

func (a *CodexAdapter) ExecuteCoding(ctx context.Context, req CodingRequest, emit func(string)) (CodingResult, error) {
	args := a.BuildCodingArgs(buildCodingPrompt(req))
	cmdLabel := a.Binary + " exec --sandbox workspace-write --approve-for-me --ephemeral --json <prompt>"
	var lastSummary string
	tail, exitCode, err := runStreamingCommand(ctx, a.Binary, args, req.WorkspaceDir, "", emit, func(line string) string {
		var evt struct {
			Type    string `json:"type"`
			Message string `json:"message"`
			Item    struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if json.Unmarshal([]byte(line), &evt) == nil {
			if evt.Item.Text != "" {
				lastSummary = evt.Item.Text
			} else if evt.Message != "" {
				lastSummary = evt.Message
			}
		}
		return line
	})
	if err != nil {
		return CodingResult{Command: cmdLabel, Output: tail, ExitCode: exitCode}, summarizeFailure(err, "", tail)
	}
	if lastSummary == "" {
		lastSummary = "Codex completed coding run"
	}
	return CodingResult{Summary: lastSummary, Command: cmdLabel, Output: tail, ExitCode: exitCode}, nil
}
