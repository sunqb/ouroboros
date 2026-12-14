package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	dshNodeBootstrap  = `import { pathToFileURL } from "node:url"; const [mod, ...rest] = process.argv.slice(1); process.argv = ["node", "dsh", ...rest]; const m = await import(pathToFileURL(mod).href); await m.runCli();`
	dshCredsPatchYAML = "- id: credentials\n  disabled: false\n- id: authorization\n  disabled: false\n- id: deepseek-account\n  disabled: false\n"
)

type DSHAdapter struct {
	Binary    string
	Profile   string
	PatchFile string
}

func NewDSHAdapter() *DSHAdapter {
	profile := strings.TrimSpace(os.Getenv("OUROBOROS_DSH_PROFILE"))
	if profile == "" {
		profile = "headless"
	}
	return &DSHAdapter{
		Binary:  "dsh",
		Profile: profile,
	}
}

func (a *DSHAdapter) Name() string {
	return "dsh"
}

func (a *DSHAdapter) effectiveProfile() string {
	if strings.TrimSpace(a.Profile) == "" {
		return "headless"
	}
	return a.Profile
}

func (a *DSHAdapter) BuildSpecArgs() []string {
	args := []string{"--profile", a.effectiveProfile()}
	if strings.TrimSpace(a.PatchFile) != "" {
		args = append(args, "--patch", a.PatchFile)
	}
	return append(args, "-")
}

func (a *DSHAdapter) BuildCodingArgs() []string {
	args := []string{"--profile", a.effectiveProfile()}
	if strings.TrimSpace(a.PatchFile) != "" {
		args = append(args, "--patch", a.PatchFile)
	}
	return append(args, "--json", "-")
}

func (a *DSHAdapter) prepareEffectiveAdapter() (*DSHAdapter, func()) {
	noop := func() {}
	if strings.TrimSpace(a.PatchFile) != "" ||
		a.effectiveProfile() != "headless" ||
		strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY")) != "" ||
		os.Getenv("OUROBOROS_DSH_DISABLE_STORED_CREDS") == "1" {
		return a, noop
	}

	dshHome := strings.TrimSpace(os.Getenv("DSH_HOME"))
	if dshHome == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return a, noop
		}
		dshHome = filepath.Join(home, ".dsh")
	}
	credsPath := filepath.Join(dshHome, ".credentials.yaml")
	info, err := os.Stat(credsPath)
	if err != nil || info.IsDir() {
		return a, noop
	}

	f, err := os.CreateTemp("", "ouroboros-dsh-creds-*.patch.yml")
	if err != nil {
		return a, noop
	}
	patchPath := f.Name()
	if _, writeErr := f.WriteString(dshCredsPatchYAML); writeErr != nil {
		_ = f.Close()
		_ = os.Remove(patchPath)
		return a, noop
	}
	if closeErr := f.Close(); closeErr != nil {
		_ = os.Remove(patchPath)
		return a, noop
	}

	copied := *a
	copied.PatchFile = patchPath
	return &copied, func() {
		_ = os.Remove(patchPath)
	}
}

// resolveInvocation works around @deepseek-ai/dsh's `if (import.meta.main)` returning undefined on Node 23.
func (a *DSHAdapter) resolveInvocation(ctx context.Context, args []string) (string, []string) {
	binPath, err := exec.LookPath(a.Binary)
	if err != nil {
		return a.Binary, args
	}
	resolved, err := filepath.EvalSymlinks(binPath)
	if err != nil {
		resolved = binPath
	}
	raw, readErr := os.ReadFile(resolved)
	if readErr != nil || !strings.Contains(string(raw), "import.meta.main") {
		return a.Binary, args
	}
	verOut, verErr := exec.CommandContext(ctx, a.Binary, "--version").CombinedOutput()
	if verErr == nil && strings.TrimSpace(string(verOut)) != "" {
		return a.Binary, args
	}
	nodeArgs := append([]string{"--input-type=module", "-e", dshNodeBootstrap, resolved}, args...)
	return "node", nodeArgs
}

func (a *DSHAdapter) GenerateSpec(ctx context.Context, req SpecRequest) (SpecResult, error) {
	eff, cleanup := a.prepareEffectiveAdapter()
	defer cleanup()

	execBin, execArgs := eff.resolveInvocation(ctx, eff.BuildSpecArgs())
	cmd := exec.CommandContext(ctx, execBin, execArgs...)
	cmd.Dir = req.WorkspaceDir
	cmd.Stdin = strings.NewReader(buildSpecPrompt(req))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return SpecResult{}, fmt.Errorf("dsh spec failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	plan := strings.TrimSpace(string(out))
	if plan == "" {
		return SpecResult{}, errors.New("dsh produced empty spec output (silent no-op)")
	}
	return SpecResult{Plan: plan}, nil
}

func (a *DSHAdapter) ExecuteCoding(ctx context.Context, req CodingRequest, emit func(string)) (CodingResult, error) {
	eff, cleanup := a.prepareEffectiveAdapter()
	defer cleanup()

	rawArgs := eff.BuildCodingArgs()
	execBin, execArgs := eff.resolveInvocation(ctx, rawArgs)
	cmdLabel := fmt.Sprintf("%s %s <stdin>", a.Binary, strings.Join(rawArgs, " "))

	var finalText string
	var streamErr string
	var stderrErr string
	eventCount := 0

	tail, exitCode, err := runStreamingCommand(ctx, execBin, execArgs, req.WorkspaceDir, buildCodingPrompt(req), emit, func(line string) string {
		var evt struct {
			Type    string `json:"type"`
			Phase   string `json:"phase"`
			Text    string `json:"text"`
			Answer  string `json:"answer"`
			Message string `json:"message"`
			Reason  *struct {
				Kind  string `json:"kind"`
				Error *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
				} `json:"error"`
			} `json:"reason"`
		}
		if json.Unmarshal([]byte(line), &evt) != nil {
			if strings.HasPrefix(line, "dsh:") {
				stderrErr = line
			}
			return line
		}
		eventCount++
		switch evt.Type {
		case "final":
			if evt.Text != "" {
				finalText = evt.Text
			} else if evt.Answer != "" {
				finalText = evt.Answer
			}
		case "text":
			if evt.Text != "" && finalText == "" {
				finalText = evt.Text
			}
		case "status":
			if evt.Phase == "turn_end" && evt.Reason != nil && evt.Reason.Kind == "error" && evt.Reason.Error != nil {
				code := strings.TrimSpace(evt.Reason.Error.Code)
				msg := strings.TrimSpace(evt.Reason.Error.Message)
				if code != "" && msg != "" {
					streamErr = code + ": " + msg
				} else if msg != "" {
					streamErr = msg
				} else if code != "" {
					streamErr = code
				}
			}
		case "error":
			if evt.Message != "" {
				streamErr = evt.Message
			}
		}
		return line
	})
	diag := strings.TrimSpace(streamErr)
	if diag == "" {
		diag = strings.TrimSpace(stderrErr)
	}
	if err != nil {
		return CodingResult{Command: cmdLabel, Output: tail, ExitCode: exitCode}, summarizeFailure(err, diag, tail)
	}
	if diag != "" {
		return CodingResult{Command: cmdLabel, Output: tail, ExitCode: exitCode}, fmt.Errorf("dsh reported error: %s", diag)
	}
	if eventCount == 0 && strings.TrimSpace(tail) == "" {
		return CodingResult{Command: cmdLabel, Output: tail, ExitCode: exitCode}, errors.New("dsh exited 0 with zero events/output (silent no-op)")
	}
	if finalText == "" {
		finalText = "DSH completed coding run"
	}
	return CodingResult{Summary: finalText, Command: cmdLabel, Output: tail, ExitCode: exitCode}, nil
}
