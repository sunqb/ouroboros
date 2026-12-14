package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type ClaudeCodeAdapter struct {
	Binary string
	Model  string
}

func NewClaudeCodeAdapter() *ClaudeCodeAdapter {
	return &ClaudeCodeAdapter{
		Binary: "claude",
		Model:  strings.TrimSpace(os.Getenv("OUROBOROS_CLAUDE_MODEL")),
	}
}

func (a *ClaudeCodeAdapter) Name() string {
	return "claude"
}

func (a *ClaudeCodeAdapter) BuildSpecArgs(prompt string) []string {
	args := []string{"-p", prompt, "--output-format", "text", "--permission-mode", "plan"}
	if a.Model != "" {
		args = append(args, "--model", a.Model)
	}
	return args
}

func (a *ClaudeCodeAdapter) BuildCodingArgs(prompt string) []string {
	args := []string{
		"-p", prompt,
		"--output-format", "stream-json",
		"--verbose",
		"--permission-mode", "acceptEdits",
	}
	if a.Model != "" {
		args = append(args, "--model", a.Model)
	}
	return args
}

func (a *ClaudeCodeAdapter) GenerateSpec(ctx context.Context, req SpecRequest) (SpecResult, error) {
	cmd := exec.CommandContext(ctx, a.Binary, a.BuildSpecArgs(buildSpecPrompt(req))...)
	cmd.Dir = req.WorkspaceDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return SpecResult{}, fmt.Errorf("claude spec failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return SpecResult{Plan: strings.TrimSpace(string(out))}, nil
}

func (a *ClaudeCodeAdapter) ExecuteCoding(ctx context.Context, req CodingRequest, emit func(string)) (CodingResult, error) {
	args := a.BuildCodingArgs(buildCodingPrompt(req))
	cmdLabel := a.Binary + " -p <prompt> --output-format stream-json --verbose --permission-mode acceptEdits"
	var lastSummary string
	tail, exitCode, err := runStreamingCommand(ctx, a.Binary, args, req.WorkspaceDir, "", emit, func(line string) string {
		var evt struct {
			Type   string `json:"type"`
			Result string `json:"result"`
		}
		if json.Unmarshal([]byte(line), &evt) == nil && evt.Result != "" {
			lastSummary = evt.Result
		}
		return line
	})
	if err != nil {
		return CodingResult{Command: cmdLabel, Output: tail, ExitCode: exitCode}, summarizeFailure(err, "", tail)
	}
	if lastSummary == "" {
		lastSummary = "Claude Code completed coding run"
	}
	return CodingResult{Summary: lastSummary, Command: cmdLabel, Output: tail, ExitCode: exitCode}, nil
}
