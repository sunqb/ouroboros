package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type Config struct {
	Addr           string `json:"addr"`
	DataDir        string `json:"dataDir"`
	WebDir         string `json:"webDir"`
	SandboxDriver  string `json:"sandboxDriver"`
	AgentAdapter   string `json:"agentAdapter"`
	DockerImage    string `json:"dockerImage"`
	DockerMemory   string `json:"dockerMemory,omitempty"`
	DockerCPUs     string `json:"dockerCpus,omitempty"`
	MaxConcurrency int    `json:"maxConcurrency,omitempty"`
	ClaudeModel    string `json:"claudeModel,omitempty"`
	CodexModel     string `json:"codexModel,omitempty"`
	PiModel        string `json:"piModel,omitempty"`
	DSHProfile     string `json:"dshProfile,omitempty"`
}

func Default() Config {
	return Config{
		Addr:           "127.0.0.1:8080",
		DataDir:        ".ouroboros-data",
		WebDir:         "web/dist",
		SandboxDriver:  "local",
		AgentAdapter:   "mock",
		DockerImage:    "alpine:3.20",
		DockerMemory:   "1g",
		DockerCPUs:     "1",
		MaxConcurrency: 2,
		DSHProfile:     "headless",
	}
}

func ResolvePath(explicit string) (string, bool) {
	if p := strings.TrimSpace(explicit); p != "" {
		return p, true
	}
	if p := strings.TrimSpace(os.Getenv("OUROBOROS_CONFIG")); p != "" {
		return p, true
	}
	if info, err := os.Stat("ouroboros.json"); err == nil && !info.IsDir() {
		return "ouroboros.json", false
	}
	return "", false
}

func Load(path string) (Config, error) {
	cfg := Default()
	if strings.TrimSpace(path) == "" {
		return cfg, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config file %q: %w", path, err)
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return cfg, nil
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config file %q: %w", path, err)
	}
	fillDefaults(&cfg)
	return cfg, nil
}

func fillDefaults(cfg *Config) {
	def := Default()
	if strings.TrimSpace(cfg.Addr) == "" {
		cfg.Addr = def.Addr
	}
	if strings.TrimSpace(cfg.DataDir) == "" {
		cfg.DataDir = def.DataDir
	}
	if strings.TrimSpace(cfg.WebDir) == "" {
		cfg.WebDir = def.WebDir
	}
	if strings.TrimSpace(cfg.SandboxDriver) == "" {
		cfg.SandboxDriver = def.SandboxDriver
	}
	if strings.TrimSpace(cfg.AgentAdapter) == "" {
		cfg.AgentAdapter = def.AgentAdapter
	}
	if strings.TrimSpace(cfg.DockerImage) == "" {
		cfg.DockerImage = def.DockerImage
	}
	if strings.TrimSpace(cfg.DockerMemory) == "" {
		cfg.DockerMemory = def.DockerMemory
	}
	if strings.TrimSpace(cfg.DockerCPUs) == "" {
		cfg.DockerCPUs = def.DockerCPUs
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = def.MaxConcurrency
	} else if cfg.MaxConcurrency > 16 {
		cfg.MaxConcurrency = 16
	}
	if strings.TrimSpace(cfg.DSHProfile) == "" {
		cfg.DSHProfile = def.DSHProfile
	}
}

func ApplyEnv(cfg *Config) {
	applyEnvStr(&cfg.Addr, "OUROBOROS_ADDR")
	applyEnvStr(&cfg.DataDir, "OUROBOROS_DATA_DIR")
	applyEnvStr(&cfg.WebDir, "OUROBOROS_WEB_DIR")
	applyEnvStr(&cfg.SandboxDriver, "OUROBOROS_SANDBOX_DRIVER")
	applyEnvStr(&cfg.AgentAdapter, "OUROBOROS_AGENT_ADAPTER")
	applyEnvStr(&cfg.DockerImage, "OUROBOROS_DOCKER_IMAGE")
	applyEnvStr(&cfg.DockerMemory, "OUROBOROS_DOCKER_MEMORY")
	applyEnvStr(&cfg.DockerCPUs, "OUROBOROS_DOCKER_CPUS")
	if v := strings.TrimSpace(os.Getenv("OUROBOROS_MAX_CONCURRENCY")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			if n > 16 {
				n = 16
			}
			cfg.MaxConcurrency = n
		}
	}
	applyEnvStr(&cfg.ClaudeModel, "OUROBOROS_CLAUDE_MODEL")
	applyEnvStr(&cfg.CodexModel, "OUROBOROS_CODEX_MODEL")
	applyEnvStr(&cfg.PiModel, "OUROBOROS_PI_MODEL")
	applyEnvStr(&cfg.DSHProfile, "OUROBOROS_DSH_PROFILE")
}

func applyEnvStr(target *string, key string) {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		*target = v
	}
}

func Save(path string, cfg Config) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	fillDefaults(&cfg)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	payload, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	payload = append(payload, '\n')
	tmp, err := os.CreateTemp(filepath.Dir(path), "ouroboros-cfg-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("rename config: %w", err)
	}
	cleanup = false
	return nil
}
