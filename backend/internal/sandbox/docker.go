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
	Image      string
	Memory     string
	CPUs       string
	execDocker func(ctx context.Context, args ...string) (int, string, error)
}

func NewDockerDriver(image string) *DockerDriver {
	return NewDockerDriverWithLimits(image, "1g", "1")
}

func NewDockerDriverWithLimits(image, memory, cpus string) *DockerDriver {
	if strings.TrimSpace(image) == "" {
		image = "alpine:3.20"
	}
	if strings.TrimSpace(memory) == "" {
		memory = "1g"
	}
	if strings.TrimSpace(cpus) == "" {
		cpus = "1"
	}
	return &DockerDriver{
		Image:  strings.TrimSpace(image),
		Memory: strings.TrimSpace(memory),
		CPUs:   strings.TrimSpace(cpus),
	}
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
	mem := strings.TrimSpace(d.Memory)
	if mem == "" {
		mem = "1g"
	}
	cpus := strings.TrimSpace(d.CPUs)
	if cpus == "" {
		cpus = "1"
	}
	args := []string{
		"run", "--rm",
		"--network", "none",
		"--memory", mem,
		"--cpus", cpus,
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

func (d *DockerDriver) runDockerCLI(ctx context.Context, args ...string) (int, string, error) {
	if d.execDocker != nil {
		return d.execDocker(ctx, args...)
	}
	cmd := exec.CommandContext(ctx, "docker", args...)
	var combined bytes.Buffer
	cmd.Stdout = &combined
	cmd.Stderr = &combined
	err := cmd.Run()
	if err == nil {
		return 0, combined.String(), nil
	}
	exitCode := -1
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		exitCode = exitErr.ExitCode()
	}
	return exitCode, combined.String(), err
}

func (d *DockerDriver) CheckReady(ctx context.Context) error {
	preflightCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	exitCode, out, err := d.runDockerCLI(preflightCtx, "info", "--format", "{{.ServerVersion}}")
	if err != nil {
		detail := strings.TrimSpace(out)
		if detail == "" {
			detail = err.Error()
		}
		return fmt.Errorf("%w: docker daemon unavailable (exit %d): %s", ErrSandboxUnavailable, exitCode, detail)
	}
	return nil
}

func isDockerInfraFailure(exitCode int, out string, err error) bool {
	if errors.Is(err, exec.ErrNotFound) {
		return true
	}
	lower := strings.ToLower(out + " " + err.Error())
	for _, marker := range []string{
		"cannot connect to the docker daemon",
		"is the docker daemon running",
		"unable to find image",
		"pull access denied",
		"manifest unknown",
		"no such image",
		"docker: error response from daemon",
		"error during connect",
		"permission denied while trying to connect to the docker",
		"executable file not found",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return exitCode == 125 && strings.Contains(lower, "docker:")
}

func (d *DockerDriver) RunCommand(ctx context.Context, spec RunSpec) (RunResult, error) {
	if err := d.CheckReady(ctx); err != nil {
		return RunResult{ExitCode: -1, Output: err.Error()}, err
	}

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

	exitCode, out, err := d.runDockerCLI(runCtx, args...)
	res := RunResult{
		ExitCode: exitCode,
		Output:   out,
	}
	if err != nil {
		_ = d.Cleanup(context.Background(), spec.WorkItemID)
		if isDockerInfraFailure(exitCode, out, err) {
			detail := strings.TrimSpace(out)
			if detail == "" {
				detail = err.Error()
			}
			return res, fmt.Errorf("%w: docker execution failed (exit %d): %s", ErrSandboxUnavailable, exitCode, detail)
		}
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
	_, out, err := d.runDockerCLI(ctx, "ps", "-aq", "--filter", filter)
	if err != nil {
		return nil, fmt.Errorf("docker ps: %w (%s)", err, strings.TrimSpace(out))
	}
	var ids []string
	for _, line := range strings.Split(out, "\n") {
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
	_, out, err := d.runDockerCLI(ctx, args...)
	if err != nil {
		return fmt.Errorf("docker rm -f: %w (%s)", err, strings.TrimSpace(out))
	}
	return nil
}
