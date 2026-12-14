package sandbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type DockerDriver struct {
	Image string
}

func NewDockerDriver(image string) *DockerDriver {
	if strings.TrimSpace(image) == "" {
		image = "alpine:3.20"
	}
	return &DockerDriver{Image: image}
}

func (d *DockerDriver) Name() string {
	return "docker"
}

func (d *DockerDriver) BuildRunArgs(spec RunSpec) ([]string, error) {
	if strings.TrimSpace(spec.WorkItemID) == "" {
		return nil, errors.New("workItemID is required")
	}
	absWorkspace, err := filepath.Abs(spec.WorkspaceDir)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace path: %w", err)
	}
	args := []string{
		"run", "--rm",
		"--network", "none",
		"--memory", "1g",
		"--cpus", "1",
		"--label", "ouroboros.managed=true",
		"--label", "ouroboros.work_item_id=" + spec.WorkItemID,
		"-v", absWorkspace + ":/workspace",
		"-w", "/workspace",
	}
	for _, env := range spec.Env {
		args = append(args, "-e", env)
	}
	args = append(args, d.Image, "sh", "-c", spec.Command)
	return args, nil
}

func (d *DockerDriver) RunCommand(ctx context.Context, spec RunSpec) (RunResult, error) {
	timeout := spec.Timeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	args, err := d.BuildRunArgs(spec)
	if err != nil {
		return RunResult{ExitCode: -1}, err
	}

	cmd := exec.CommandContext(runCtx, "docker", args...)
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	err = cmd.Run()

	res := RunResult{
		ExitCode: 0,
		Output:   combined.String(),
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
		} else {
			res.ExitCode = -1
		}
		_ = d.Cleanup(context.Background(), spec.WorkItemID)
		return res, fmt.Errorf("docker run failed (exit %d): %w", res.ExitCode, err)
	}
	return res, nil
}

func (d *DockerDriver) Cleanup(ctx context.Context, workItemID string) error {
	if strings.TrimSpace(workItemID) == "" {
		return nil
	}
	return d.removeByFilter(ctx, "label=ouroboros.work_item_id="+workItemID)
}

func (d *DockerDriver) ReconcileAll(ctx context.Context) (int, error) {
	ids, err := d.listByFilter(ctx, "label=ouroboros.managed=true")
	if err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if err := d.removeContainers(ctx, ids); err != nil {
		return 0, err
	}
	return len(ids), nil
}

func (d *DockerDriver) listByFilter(ctx context.Context, filter string) ([]string, error) {
	cmd := exec.CommandContext(ctx, "docker", "ps", "-aq", "--filter", filter)
	var out bytes.Buffer
	var errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("docker ps: %w (%s)", err, strings.TrimSpace(errBuf.String()))
	}
	var ids []string
	for _, line := range strings.Split(out.String(), "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			ids = append(ids, trimmed)
		}
	}
	return ids, nil
}

func (d *DockerDriver) removeByFilter(ctx context.Context, filter string) error {
	ids, err := d.listByFilter(ctx, filter)
	if err != nil || len(ids) == 0 {
		return err
	}
	return d.removeContainers(ctx, ids)
}

func (d *DockerDriver) removeContainers(ctx context.Context, ids []string) error {
	args := append([]string{"rm", "-f"}, ids...)
	cmd := exec.CommandContext(ctx, "docker", args...)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("docker rm -f: %w (%s)", err, strings.TrimSpace(errBuf.String()))
	}
	return nil
}
