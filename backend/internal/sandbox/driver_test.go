package sandbox

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLocalDriverExecutionFailureAndTimeout(t *testing.T) {
	d := NewLocalDriver()
	dir := t.TempDir()

	res, err := d.RunCommand(context.Background(), RunSpec{
		WorkItemID:   "wi-1",
		WorkspaceDir: dir,
		Command:      "echo hello-sandbox",
	})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, "hello-sandbox") {
		t.Fatalf("unexpected success result: res=%+v err=%v", res, err)
	}

	failRes, err := d.RunCommand(context.Background(), RunSpec{
		WorkItemID:   "wi-1",
		WorkspaceDir: dir,
		Command:      "echo failing && exit 3",
	})
	if err == nil || failRes.ExitCode != 3 {
		t.Fatalf("expected exit 3 failure, got res=%+v err=%v", failRes, err)
	}

	_, err = d.RunCommand(context.Background(), RunSpec{
		WorkItemID:   "wi-timeout",
		WorkspaceDir: dir,
		Command:      "sleep 5",
		Timeout:      100 * time.Millisecond,
	})
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestDockerDriverBuildRunArgs(t *testing.T) {
	d := NewDockerDriverWithLimits("golang:1.24-alpine", "2g", "2")
	ws := filepath.Join(t.TempDir(), "ws")
	args, err := d.BuildRunArgs(RunSpec{
		WorkItemID:   "wi-42",
		WorkspaceDir: ws,
		Command:      "go test ./...",
		Env:          []string{"FOO=bar"},
	})
	if err != nil {
		t.Fatalf("BuildRunArgs failed: %v", err)
	}
	if !slices.Contains(args, "ouroboros.work_item_id=wi-42") {
		t.Fatalf("missing work item label in args: %v", args)
	}
	if !slices.Contains(args, "none") {
		t.Fatalf("expected --network none in args: %v", args)
	}
	if !slices.Contains(args, "2g") || !slices.Contains(args, "2") {
		t.Fatalf("expected custom memory/cpu limits in args: %v", args)
	}
	if !slices.Contains(args, "FOO=bar") {
		t.Fatalf("missing env var in args: %v", args)
	}
}

func TestDockerDriverFailFastAndExitClassification(t *testing.T) {
	ws := t.TempDir()

	// 1. Preflight docker info fails -> ErrSandboxUnavailable.
	dDaemonDown := &DockerDriver{
		Image: "alpine:3.20",
		execDocker: func(_ context.Context, args ...string) (int, string, error) {
			if len(args) > 0 && args[0] == "info" {
				return 1, "Cannot connect to the Docker daemon", errors.New("exit status 1")
			}
			return 0, "", nil
		},
	}
	_, err := dDaemonDown.RunCommand(context.Background(), RunSpec{WorkItemID: "wi-1", WorkspaceDir: ws, Command: "true"})
	if !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("expected ErrSandboxUnavailable when daemon down, got %v", err)
	}

	// 2. Daemon up, but image missing -> ErrSandboxUnavailable.
	dMissingImg := &DockerDriver{
		Image: "missing:latest",
		execDocker: func(_ context.Context, args ...string) (int, string, error) {
			switch args[0] {
			case "info":
				return 0, "27.0.0", nil
			case "run":
				return 125, "docker: Error response from daemon: pull access denied for missing", errors.New("exit status 125")
			case "ps":
				return 0, "", nil
			}
			return 0, "", nil
		},
	}
	_, err = dMissingImg.RunCommand(context.Background(), RunSpec{WorkItemID: "wi-2", WorkspaceDir: ws, Command: "true"})
	if !errors.Is(err, ErrSandboxUnavailable) {
		t.Fatalf("expected ErrSandboxUnavailable when image fails, got %v", err)
	}

	// 3. Container starts and test exits 1 -> NOT ErrSandboxUnavailable (normal verify fail).
	dTestFail := &DockerDriver{
		Image: "alpine:3.20",
		execDocker: func(_ context.Context, args ...string) (int, string, error) {
			switch args[0] {
			case "info":
				return 0, "27.0.0", nil
			case "run":
				return 1, "FAIL: test assertion", errors.New("exit status 1")
			case "ps":
				return 0, "", nil
			}
			return 0, "", nil
		},
	}
	res, err := dTestFail.RunCommand(context.Background(), RunSpec{WorkItemID: "wi-3", WorkspaceDir: ws, Command: "false"})
	if err == nil || errors.Is(err, ErrSandboxUnavailable) || res.ExitCode != 1 {
		t.Fatalf("expected normal exit=1 verification failure (not ErrSandboxUnavailable), got res=%+v err=%v", res, err)
	}
}

func TestDockerDriverRealContainerSmoke(t *testing.T) {
	if os.Getenv("OUROBOROS_VERIFY_DOCKER") != "1" {
		t.Skip("set OUROBOROS_VERIFY_DOCKER=1 to run real Docker container smoke test")
	}
	var ws string
	if base := strings.TrimSpace(os.Getenv("OUROBOROS_DOCKER_SMOKE_DIR")); base != "" {
		var err error
		ws, err = os.MkdirTemp(base, "ws-*")
		if err != nil {
			t.Fatalf("MkdirTemp in %q: %v", base, err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(ws) })
	} else {
		ws = t.TempDir()
	}
	if err := os.WriteFile(filepath.Join(ws, "hello.txt"), []byte("from-host\n"), 0o644); err != nil {
		t.Fatalf("write workspace file: %v", err)
	}
	d := NewDockerDriver("alpine:3.20")

	res, err := d.RunCommand(context.Background(), RunSpec{
		WorkItemID:   "wi-docker-smoke-ok",
		WorkspaceDir: ws,
		Command:      "cat hello.txt && echo inside-container > out.txt",
		Timeout:      45 * time.Second,
	})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Output, "from-host") {
		t.Fatalf("real docker smoke pass failed: res=%+v err=%v", res, err)
	}
	outBytes, err := os.ReadFile(filepath.Join(ws, "out.txt"))
	if err != nil || strings.TrimSpace(string(outBytes)) != "inside-container" {
		t.Fatalf("expected workspace bind-mount output, got %q err=%v", string(outBytes), err)
	}

	failRes, err := d.RunCommand(context.Background(), RunSpec{
		WorkItemID:   "wi-docker-smoke-fail",
		WorkspaceDir: ws,
		Command:      "echo fail-inside && exit 2",
		Timeout:      45 * time.Second,
	})
	if err == nil || errors.Is(err, ErrSandboxUnavailable) || failRes.ExitCode != 2 {
		t.Fatalf("expected container exit 2 verify error (not ErrSandboxUnavailable), got res=%+v err=%v", failRes, err)
	}

	cleaned, err := d.ReconcileAll(context.Background())
	if err != nil || cleaned != 0 {
		t.Fatalf("expected 0 orphan containers after cleanup, cleaned=%d err=%v", cleaned, err)
	}
}
