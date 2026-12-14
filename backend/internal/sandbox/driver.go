package sandbox

import (
	"context"
	"errors"
	"time"
)

var ErrSandboxUnavailable = errors.New("sandbox unavailable")

type RunSpec struct {
	WorkItemID   string
	WorkspaceDir string
	Command      string
	Timeout      time.Duration
	Env          []string
}

type RunResult struct {
	ExitCode int
	Output   string
}

type Driver interface {
	Name() string
	RunCommand(ctx context.Context, spec RunSpec) (RunResult, error)
	Cleanup(ctx context.Context, workItemID string) error
	ReconcileAll(ctx context.Context) (int, error)
}
