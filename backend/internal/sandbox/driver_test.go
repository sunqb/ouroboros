package sandbox

import (
	"context"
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
	d := NewDockerDriver("golang:1.24-alpine")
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
	if !slices.Contains(args, "FOO=bar") {
		t.Fatalf("missing env var in args: %v", args)
	}
}
