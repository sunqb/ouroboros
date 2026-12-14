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
	if cfg.AgentAdapter != "pi" || cfg.Addr != "127.0.0.1:9090" || cfg.SandboxDriver != "local" {
		t.Fatalf("unexpected loaded config: %+v", cfg)
	}

	t.Setenv("OUROBOROS_AGENT_ADAPTER", "dsh")
	ApplyEnv(&cfg)
	if cfg.AgentAdapter != "dsh" {
		t.Fatalf("expected env override to dsh, got %q", cfg.AgentAdapter)
	}

	cfg.AgentAdapter = "codex"
	if err := Save(cfgPath, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	reloaded, err := Load(cfgPath)
	if err != nil || reloaded.AgentAdapter != "codex" {
		t.Fatalf("unexpected reloaded config: %+v err=%v", reloaded, err)
	}
}
