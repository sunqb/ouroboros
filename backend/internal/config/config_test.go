package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadApplyEnvAndSaveConfig(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "ouroboros.json")
	if err := os.WriteFile(cfgPath, []byte(`{"agentAdapter":"pi","addr":"127.0.0.1:9090"}`), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.AgentAdapter != "pi" || cfg.Addr != "127.0.0.1:9090" || cfg.SandboxDriver != "local" || cfg.MaxConcurrency != 2 || cfg.DockerMemory != "1g" || cfg.DockerCPUs != "1" {
		t.Fatalf("unexpected loaded config: %+v", cfg)
	}

	t.Setenv("OUROBOROS_AGENT_ADAPTER", "dsh")
	t.Setenv("OUROBOROS_MAX_CONCURRENCY", "4")
	t.Setenv("OUROBOROS_DOCKER_MEMORY", "2g")
	ApplyEnv(&cfg)
	if cfg.AgentAdapter != "dsh" || cfg.MaxConcurrency != 4 || cfg.DockerMemory != "2g" {
		t.Fatalf("expected env overrides, got %+v", cfg)
	}

	cfg.AgentAdapter = "codex"
	cfg.SandboxDriver = "docker"
	if err := Save(cfgPath, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	reloaded, err := Load(cfgPath)
	if err != nil || reloaded.AgentAdapter != "codex" || reloaded.SandboxDriver != "docker" || reloaded.MaxConcurrency != 4 {
		t.Fatalf("unexpected reloaded config: %+v err=%v", reloaded, err)
	}
}
