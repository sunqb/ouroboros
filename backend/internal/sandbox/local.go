package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

type LocalDriver struct {
	mu      sync.Mutex
	cancels map[string]context.CancelFunc
}

func NewLocalDriver() *LocalDriver {
	return &LocalDriver{
		cancels: make(map[string]context.CancelFunc),
	}
}

func (d *LocalDriver) Name() string {
	return "local"
}

func (d *LocalDriver) RunCommand(ctx context.Context, spec RunSpec) (RunResult, error) {
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if spec.WorkItemID != "" {
		d.mu.Lock()
		d.cancels[spec.WorkItemID] = cancel
		d.mu.Unlock()
		defer func() {
			d.mu.Lock()
			delete(d.cancels, spec.WorkItemID)
			d.mu.Unlock()
		}()
	}

	cmd := exec.Command("sh", "-c", spec.Command)
	cmd.Dir = spec.WorkspaceDir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if len(spec.Env) > 0 {
		cmd.Env = append(os.Environ(), spec.Env...)
	}

	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined

	if err := cmd.Start(); err != nil {
		return RunResult{ExitCode: -1}, fmt.Errorf("start command: %w", err)
	}

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	var runErr error
	select {
	case runErr = <-done:
	case <-runCtx.Done():
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		<-done
		return RunResult{ExitCode: -1, Output: combined.String()}, runCtx.Err()
	}

	res := RunResult{ExitCode: 0, Output: combined.String()}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = -1
		}
		return res, fmt.Errorf("command failed (exit %d): %w", res.ExitCode, runErr)
	}
	return res, nil
}

func (d *LocalDriver) Cleanup(_ context.Context, workItemID string) error {
	d.mu.Lock()
	cancel, ok := d.cancels[workItemID]
	if ok {
		delete(d.cancels, workItemID)
	}
	d.mu.Unlock()
	if ok {
		cancel()
	}
	return nil
}

func (d *LocalDriver) ReconcileAll(_ context.Context) (int, error) {
	d.mu.Lock()
	count := len(d.cancels)
	cancels := make([]context.CancelFunc, 0, count)
	for id, cancel := range d.cancels {
		cancels = append(cancels, cancel)
		delete(d.cancels, id)
	}
	d.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	return count, nil
}
