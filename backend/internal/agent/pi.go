package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type PiAdapter struct {
	Binary string
	Model  string
}

func NewPiAdapter() *PiAdapter {
	return &PiAdapter{
		Binary: "pi",
		Model:  strings.TrimSpace(os.Getenv("OUROBOROS_PI_MODEL")),
	}
}

func (a *PiAdapter) Name() string {
	return "pi"
}

func (a *PiAdapter) BuildSpecArgs(prompt string) []string {
	args := []string{"-p", "--no-session", "--tools", "read,grep,find,ls"}
	if a.Model != "" {
		args = append(args, "--model", a.Model)
	}
	return append(args, "--", prompt)
}

func (a *PiAdapter) BuildCodingArgs(prompt string) []string {
	args := []string{"-p", "--no-session", "--mode", "json"}
	if a.Model != "" {
		args = append(args, "--model", a.Model)
	}
	return append(args, "--", prompt)
}

func (a *PiAdapter) GenerateSpec(ctx context.Context, req SpecRequest) (SpecResult, error) {
	cmd := exec.CommandContext(ctx, a.Binary, a.BuildSpecArgs(buildSpecPrompt(req))...)
	cmd.Dir = req.WorkspaceDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return SpecResult{}, fmt.Errorf("pi spec failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	return SpecResult{Plan: strings.TrimSpace(string(out))}, nil
}

func (a *PiAdapter) ExecuteCoding(ctx context.Context, req CodingRequest, emit func(string)) (CodingResult, error) {
	args := a.BuildCodingArgs(buildCodingPrompt(req))
	cmdLabel := a.Binary + " -p --no-session --mode json -- <prompt>"
	var lastSummary string
	var streamErr string

	tail, exitCode, err := runStreamingCommand(ctx, a.Binary, args, req.WorkspaceDir, "", emit, func(line string) string {
		var evt struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ToolName string `json:"toolName"`
			IsError  bool   `json:"isError"`
			Args     struct {
				Path    string `json:"path"`
				Command string `json:"command"`
			} `json:"args"`
			Message struct {
				Role         string `json:"role"`
				Content      any    `json:"content"`
				ErrorMessage string `json:"errorMessage"`
				StopReason   string `json:"stopReason"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &evt) != nil {
			return line
		}

		switch evt.Type {
		case "session":
			return "[pi] session started"
		case "agent_start", "turn_start", "message_update":
			return ""
		case "message_start":
			// Skip huge system prompt payload (~80KB) from logs and persistence.
			if evt.Message.Role == "system" || evt.Message.Role == "user" {
				return ""
			}
			return ""
		case "tool_execution_start":
			target := evt.Args.Path
			if target == "" {
				target = evt.Args.Command
			}
			if len(target) > 120 {
				target = target[:120] + "..."
			}
			if target != "" {
				return fmt.Sprintf("[pi] tool start: %s (%s)", evt.ToolName, target)
			}
			return fmt.Sprintf("[pi] tool start: %s", evt.ToolName)
		case "tool_execution_end":
			if evt.IsError {
				return fmt.Sprintf("[pi] tool failed: %s", evt.ToolName)
			}
			return fmt.Sprintf("[pi] tool ok: %s", evt.ToolName)
		case "message_end":
			if evt.Message.Role == "assistant" {
				text := extractPiText(evt.Message.Content)
				if text != "" {
					lastSummary = text
					if len(text) > 240 {
						return "[pi] assistant: " + text[:240] + "..."
					}
					return "[pi] assistant: " + text
				}
				if evt.Message.ErrorMessage != "" {
					streamErr = evt.Message.ErrorMessage
					return "[pi] assistant error: " + evt.Message.ErrorMessage
				}
			}
			return ""
		case "message":
			// Support legacy simplified message shape used in tests.
			if text := extractPiText(evt.Message.Content); text != "" {
				lastSummary = text
				return "[pi] assistant: " + text
			}
			return line
		case "turn_end":
			return "[pi] turn completed"
		case "agent_end":
			return "[pi] agent settled"
		case "status":
			if evt.Text != "" {
				return "[pi] " + evt.Text
			}
			return line
		default:
			if evt.Text != "" {
				lastSummary = evt.Text
				return "[pi] " + evt.Text
			}
			return ""
		}
	})
	if err != nil {
		return CodingResult{Command: cmdLabel, Output: tail, ExitCode: exitCode}, summarizeFailure(err, streamErr, tail)
	}
	if streamErr != "" && lastSummary == "" {
		return CodingResult{Command: cmdLabel, Output: tail, ExitCode: exitCode}, fmt.Errorf("pi reported error: %s", streamErr)
	}
	if lastSummary == "" {
		lastSummary = "Pi completed coding run"
	}
	return CodingResult{Summary: lastSummary, Command: cmdLabel, Output: tail, ExitCode: exitCode}, nil
}

func extractPiText(content any) string {
	switch v := content.(type) {
	case string:
		return strings.TrimSpace(v)
	case []any:
		var parts []string
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if typ, _ := m["type"].(string); typ == "text" {
				if t, _ := m["text"].(string); strings.TrimSpace(t) != "" {
					parts = append(parts, strings.TrimSpace(t))
				}
			}
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	default:
		return ""
	}
}
