package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func writeFakeCLI(t *testing.T, scriptBody string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-cli")
	if err := os.WriteFile(p, []byte("#!/usr/bin/env bash\nset -euo pipefail\n"+scriptBody+"\n"), 0o755); err != nil {
		t.Fatalf("write fake cli: %v", err)
	}
	return p
}

func TestMockAdapterSpecCodingFailOnceAndFeedback(t *testing.T) {
	adapter := NewMockAdapter()
	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "index.html"), []byte("<h1>old</h1>"), 0o644)

	spec, err := adapter.GenerateSpec(context.Background(), SpecRequest{
		WorkItemID:   "wi-1",
		Title:        "Improve Landing",
		Description:  "Update hero [fail-once]",
		WorkspaceDir: ws,
	})
	if err != nil || !strings.Contains(spec.Plan, "Improve Landing") {
		t.Fatalf("GenerateSpec unexpected: %+v err=%v", spec, err)
	}

	var logs []string
	_, err = adapter.ExecuteCoding(context.Background(), CodingRequest{
		WorkItemID:   "wi-1",
		Title:        "Improve Landing",
		Description:  "Update hero [fail-once]",
		WorkspaceDir: ws,
		Attempt:      1,
	}, func(line string) { logs = append(logs, line) })
	if err != nil || len(logs) == 0 {
		t.Fatalf("attempt 1 coding failed: %v", err)
	}
	status1, _ := os.ReadFile(filepath.Join(ws, "verify-status.txt"))
	if strings.TrimSpace(string(status1)) != "FAIL" {
		t.Fatalf("expected FAIL on attempt 1, got %q", string(status1))
	}

	_, err = adapter.ExecuteCoding(context.Background(), CodingRequest{
		WorkItemID:     "wi-1",
		Title:          "Improve Landing",
		Description:    "Update hero [fail-once]",
		WorkspaceDir:   ws,
		Attempt:        2,
		FailureLogs:    "verify-status was FAIL",
		ReviewFeedback: "Make footer clearer",
	}, nil)
	if err != nil {
		t.Fatalf("attempt 2 coding failed: %v", err)
	}
	status2, _ := os.ReadFile(filepath.Join(ws, "verify-status.txt"))
	if strings.TrimSpace(string(status2)) != "PASS" {
		t.Fatalf("expected PASS on attempt 2, got %q", string(status2))
	}
	page, _ := os.ReadFile(filepath.Join(ws, "index.html"))
	if !strings.Contains(string(page), "Make footer clearer") {
		t.Fatalf("expected review feedback in index.html, got %s", string(page))
	}

	_, err = adapter.ExecuteCoding(context.Background(), CodingRequest{
		WorkItemID:   "wi-block",
		Title:        "Blocked task",
		Description:  "Need env [block]",
		WorkspaceDir: ws,
		Attempt:      1,
	}, nil)
	if !errors.Is(err, ErrAgentBlocked) {
		t.Fatalf("expected ErrAgentBlocked, got %v", err)
	}
}

func TestNewAdapterFactorySupportsAllFourAgentsAndMock(t *testing.T) {
	for _, kind := range SupportedAdapters {
		ag, err := NewAdapter(strings.ToUpper(kind))
		if err != nil || ag.Name() != kind {
			t.Fatalf("NewAdapter(%q) failed: ag=%v err=%v", kind, ag, err)
		}
	}
	if _, err := NewAdapter("unknown-agent"); err == nil {
		t.Fatal("expected unsupported adapter error")
	}
}

func TestCLIArgBuildersForAllFourAdapters(t *testing.T) {
	claude := &ClaudeCodeAdapter{Binary: "claude", Model: "sonnet"}
	cSpec := claude.BuildSpecArgs("spec-prompt")
	if !slices.Contains(cSpec, "--output-format") || !slices.Contains(cSpec, "plan") || !slices.Contains(cSpec, "sonnet") {
		t.Fatalf("unexpected claude spec args: %v", cSpec)
	}
	cArgs := claude.BuildCodingArgs("hello")
	if !slices.Contains(cArgs, "stream-json") || !slices.Contains(cArgs, "acceptEdits") || !slices.Contains(cArgs, "--verbose") {
		t.Fatalf("unexpected claude coding args: %v", cArgs)
	}

	codex := &CodexAdapter{Binary: "codex", Model: "o3"}
	xSpec := codex.BuildSpecArgs("spec-prompt")
	if !slices.Contains(xSpec, "read-only") || !slices.Contains(xSpec, "--ephemeral") || !slices.Contains(xSpec, "o3") {
		t.Fatalf("unexpected codex spec args: %v", xSpec)
	}
	xArgs := codex.BuildCodingArgs("hello")
	if !slices.Contains(xArgs, "workspace-write") || !slices.Contains(xArgs, "--approve-for-me") || !slices.Contains(xArgs, "--json") {
		t.Fatalf("unexpected codex coding args: %v", xArgs)
	}

	pi := &PiAdapter{Binary: "pi", Model: "openai/gpt-4o"}
	pSpec := pi.BuildSpecArgs("spec-prompt")
	if !slices.Contains(pSpec, "--no-session") || !slices.Contains(pSpec, "read,grep,find,ls") || !slices.Contains(pSpec, "openai/gpt-4o") {
		t.Fatalf("unexpected pi spec args: %v", pSpec)
	}
	pArgs := pi.BuildCodingArgs("hello")
	if !slices.Contains(pArgs, "--mode") || !slices.Contains(pArgs, "json") || !slices.Contains(pArgs, "--") {
		t.Fatalf("unexpected pi coding args: %v", pArgs)
	}

	dsh := &DSHAdapter{Binary: "dsh", Profile: "headless"}
	dSpec := dsh.BuildSpecArgs()
	if !slices.Equal(dSpec, []string{"--profile", "headless", "-"}) {
		t.Fatalf("unexpected dsh spec args: %v", dSpec)
	}
	dArgs := dsh.BuildCodingArgs()
	if !slices.Equal(dArgs, []string{"--profile", "headless", "--json", "-"}) {
		t.Fatalf("unexpected dsh coding args: %v", dArgs)
	}
}

func TestFakeProcessExecutionForPiDSHCodexClaude(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()

	// Test PiAdapter with 80KB+ system message (must not overflow scanner or leak into logs) and structured assistant array.
	piBin := writeFakeCLI(t, `
if [[ "$*" == *"--tools"* ]]; then
  echo "pi-spec-plan"
  exit 0
fi
python3 -c 'import json; print(json.dumps({"type":"message_start","message":{"role":"system","content":"S"*90000}}))'
echo '{"type":"tool_execution_start","toolName":"write","args":{"path":"index.html"}}'
echo '{"type":"tool_execution_end","toolName":"write","isError":false}'
echo '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"pi final summary"}]}}'
`)
	pi := &PiAdapter{Binary: piBin}
	specRes, err := pi.GenerateSpec(ctx, SpecRequest{Title: "T", Description: "D", WorkspaceDir: ws})
	if err != nil || specRes.Plan != "pi-spec-plan" {
		t.Fatalf("pi GenerateSpec failed: %+v err=%v", specRes, err)
	}
	var piLines []string
	codeRes, err := pi.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w1", Title: "T", Description: "D", WorkspaceDir: ws}, func(s string) {
		piLines = append(piLines, s)
	})
	if err != nil || codeRes.Summary != "pi final summary" || len(piLines) != 3 {
		t.Fatalf("pi ExecuteCoding failed: res=%+v lines=%v err=%v", codeRes, piLines, err)
	}
	if strings.Contains(strings.Join(piLines, "\n"), "SSSS") {
		t.Fatal("expected huge system prompt to be filtered out of emitted logs")
	}

	// Test DSH silent no-op rejection when CLI exits 0 with zero output.
	dshSilentBin := writeFakeCLI(t, `cat >/dev/null; exit 0`)
	dshSilent := &DSHAdapter{Binary: dshSilentBin, Profile: "headless"}
	if _, err := dshSilent.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w2s", Title: "DSH", Description: "Silent", WorkspaceDir: ws}, nil); err == nil {
		t.Fatal("expected silent no-op error when dsh produces zero output")
	}

	// Test DSHAdapter stdin prompt + --json event stream + error handling.
	dshBin := writeFakeCLI(t, `
prompt="$(cat)"
if [[ "$*" != *"--json"* ]]; then
  echo "dsh-spec:${prompt}"
  exit 0
fi
echo '{"type":"session","id":"session-1"}'
echo '{"type":"status","message":"running"}'
echo '{"type":"final","text":"dsh final answer"}'
`)
	dsh := &DSHAdapter{Binary: dshBin, Profile: "headless"}
	dSpec, err := dsh.GenerateSpec(ctx, SpecRequest{Title: "DSH", Description: "Desc", WorkspaceDir: ws})
	if err != nil || !strings.Contains(dSpec.Plan, "dsh-spec:") {
		t.Fatalf("dsh GenerateSpec failed: %+v err=%v", dSpec, err)
	}
	var dshLines []string
	dCode, err := dsh.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w2", Title: "DSH", Description: "Desc", WorkspaceDir: ws}, func(s string) {
		dshLines = append(dshLines, s)
	})
	if err != nil || dCode.Summary != "dsh final answer" || len(dshLines) != 3 {
		t.Fatalf("dsh ExecuteCoding failed: res=%+v lines=%v err=%v", dCode, dshLines, err)
	}

	dshErrBin := writeFakeCLI(t, `
cat >/dev/null
echo '{"type":"error","message":"bad api key"}'
exit 1
`)
	dshErr := &DSHAdapter{Binary: dshErrBin, Profile: "headless"}
	if _, err := dshErr.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w2", Title: "DSH", Description: "Desc", WorkspaceDir: ws}, nil); err == nil || !strings.Contains(err.Error(), "bad api key") {
		t.Fatalf("expected dsh error message, got %v", err)
	}

	// Test CodexAdapter and ClaudeCodeAdapter streaming output.
	codexBin := writeFakeCLI(t, `
echo '{"type":"item.completed","item":{"type":"agent_message","text":"codex done"}}'
`)
	codex := &CodexAdapter{Binary: codexBin}
	xRes, err := codex.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w3", Title: "X", Description: "D", WorkspaceDir: ws}, nil)
	if err != nil || xRes.Summary != "codex done" {
		t.Fatalf("codex ExecuteCoding failed: %+v err=%v", xRes, err)
	}

	claudeBin := writeFakeCLI(t, `
echo '{"type":"result","result":"claude done"}'
`)
	claude := &ClaudeCodeAdapter{Binary: claudeBin}
	cRes, err := claude.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w4", Title: "C", Description: "D", WorkspaceDir: ws}, nil)
	if err != nil || cRes.Summary != "claude done" {
		t.Fatalf("claude ExecuteCoding failed: %+v err=%v", cRes, err)
	}
}

func TestDSHHeadlessCredentialsPatchAndTurnEndErrorDiagnostics(t *testing.T) {
	ws := t.TempDir()
	ctx := context.Background()

	dshHome := t.TempDir()
	if err := os.WriteFile(filepath.Join(dshHome, ".credentials.yaml"), []byte("deepseek: stored\n"), 0o600); err != nil {
		t.Fatalf("write credentials file: %v", err)
	}
	t.Setenv("DSH_HOME", dshHome)
	t.Setenv("DEEPSEEK_API_KEY", "")
	t.Setenv("OUROBOROS_DSH_DISABLE_STORED_CREDS", "")

	seenArgsFile := filepath.Join(t.TempDir(), "args.txt")
	seenPatchFile := filepath.Join(t.TempDir(), "patch.yml")
	dshBin := writeFakeCLI(t, `
cat >/dev/null
printf '%s\n' "$*" > "`+seenArgsFile+`"
prev=""
for arg in "$@"; do
  if [[ "$prev" == "--patch" ]]; then
    cp "$arg" "`+seenPatchFile+`"
  fi
  prev="$arg"
done
echo '{"type":"final","text":"ok with stored creds"}'
`)
	dsh := &DSHAdapter{Binary: dshBin, Profile: "headless"}
	res, err := dsh.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w-creds", Title: "Creds", Description: "Test", WorkspaceDir: ws}, nil)
	if err != nil || res.Summary != "ok with stored creds" {
		t.Fatalf("expected stored creds run to succeed, got res=%+v err=%v", res, err)
	}
	argsBytes, err := os.ReadFile(seenArgsFile)
	if err != nil || !strings.Contains(string(argsBytes), "--patch ") {
		t.Fatalf("expected --patch in dsh args when DEEPSEEK_API_KEY unset, got %q err=%v", string(argsBytes), err)
	}
	patchBytes, err := os.ReadFile(seenPatchFile)
	if err != nil || !strings.Contains(string(patchBytes), "credentials") || !strings.Contains(string(patchBytes), "disabled: false") {
		t.Fatalf("unexpected credentials patch content: %q err=%v", string(patchBytes), err)
	}

	// When DEEPSEEK_API_KEY is explicitly set in env, no extra patch file should be injected.
	t.Setenv("DEEPSEEK_API_KEY", "sk-explicit-env")
	if _, err := dsh.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w-env", Title: "Env", Description: "Test", WorkspaceDir: ws}, nil); err != nil {
		t.Fatalf("expected explicit env run to succeed: %v", err)
	}
	argsAfterEnv, _ := os.ReadFile(seenArgsFile)
	if strings.Contains(string(argsAfterEnv), "--patch") {
		t.Fatalf("did not expect --patch when DEEPSEEK_API_KEY is exported, got %q", string(argsAfterEnv))
	}

	// Real dsh turn_end error + stderr diagnostic must surface in returned error (never bare exit status 1).
	dshTurnErrBin := writeFakeCLI(t, `
cat >/dev/null
echo '{"type":"status","phase":"turn_end","turn":1,"reason":{"kind":"error","error":{"message":"no API key for provider","code":"MISSING_CREDENTIAL"}}}'
echo '{"type":"final","text":""}'
echo 'dsh: MISSING_CREDENTIAL: no API key for provider' >&2
exit 1
`)
	dshErrAdapter := &DSHAdapter{Binary: dshTurnErrBin, Profile: "headless"}
	_, err = dshErrAdapter.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w-err", Title: "Err", Description: "Test", WorkspaceDir: ws}, nil)
	if err == nil || !strings.Contains(err.Error(), "MISSING_CREDENTIAL") || !strings.Contains(err.Error(), "no API key for provider") {
		t.Fatalf("expected MISSING_CREDENTIAL diagnostic in error, got %v", err)
	}

	// Pi assistant errorMessage on non-zero exit must surface in returned error.
	piErrBin := writeFakeCLI(t, `
echo '{"type":"message_end","message":{"role":"assistant","errorMessage":"provider quota exceeded"}}'
exit 1
`)
	piErrAdapter := &PiAdapter{Binary: piErrBin}
	_, err = piErrAdapter.ExecuteCoding(ctx, CodingRequest{WorkItemID: "w-pi-err", Title: "PiErr", Description: "Test", WorkspaceDir: ws}, nil)
	if err == nil || !strings.Contains(err.Error(), "provider quota exceeded") {
		t.Fatalf("expected pi errorMessage diagnostic in error, got %v", err)
	}
}

func TestSpecAndCodingPromptBugfixInstructions(t *testing.T) {
	specPrompt := buildSpecPrompt(SpecRequest{
		WorkItemID:  "wi-bug",
		Title:       "Fix nil pointer",
		Description: "Crash on empty list",
		ItemType:    "bugfix",
	})
	if !strings.Contains(specPrompt, "root cause") || !strings.Contains(specPrompt, "regression") {
		t.Fatalf("expected bugfix root cause instructions in spec prompt, got %s", specPrompt)
	}
	codingPrompt := buildCodingPrompt(CodingRequest{
		WorkItemID:  "wi-bug",
		Title:       "Fix nil pointer",
		Description: "Crash on empty list",
		ItemType:    "bugfix",
	})
	if !strings.Contains(codingPrompt, "Bugfix instructions") || !strings.Contains(codingPrompt, "root cause") {
		t.Fatalf("expected bugfix instructions in coding prompt, got %s", codingPrompt)
	}
}
