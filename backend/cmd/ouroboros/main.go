package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/ouroboros/backend/internal/agent"
	"github.com/ouroboros/backend/internal/api"
	"github.com/ouroboros/backend/internal/config"
	"github.com/ouroboros/backend/internal/orchestrator"
	"github.com/ouroboros/backend/internal/preview"
	"github.com/ouroboros/backend/internal/sandbox"
	"github.com/ouroboros/backend/internal/store"
)

func main() {
	configFlag := flag.String("config", "", "Path to JSON config file (default: OUROBOROS_CONFIG or ./ouroboros.json)")
	addrFlag := flag.String("addr", "", "HTTP listen address")
	dataDirFlag := flag.String("data-dir", "", "Data directory")
	webDirFlag := flag.String("web-dir", "", "Built web frontend directory")
	sandboxFlag := flag.String("sandbox", "", "Sandbox driver: local or docker")
	agentFlag := flag.String("agent", "", "Agent adapter: claude, codex, pi, dsh, or mock")
	dockerImageFlag := flag.String("docker-image", "", "Docker image for sandbox driver")
	dockerMemoryFlag := flag.String("docker-memory", "", "Docker memory limit for sandbox driver")
	dockerCPUsFlag := flag.String("docker-cpus", "", "Docker CPU limit for sandbox driver")
	maxConcFlag := flag.Int("max-concurrency", 0, "Global queue max concurrency")
	flag.Parse()

	explicitFlags := make(map[string]bool)
	flag.Visit(func(f *flag.Flag) {
		explicitFlags[f.Name] = true
	})

	cfgPath, mustExist := config.ResolvePath(*configFlag)
	cfg := config.Default()
	if cfgPath != "" {
		loaded, err := config.Load(cfgPath)
		if err != nil {
			if mustExist || !os.IsNotExist(err) {
				log.Fatal(err)
			}
		} else {
			cfg = loaded
		}
	}
	config.ApplyEnv(&cfg)

	if explicitFlags["addr"] {
		cfg.Addr = strings.TrimSpace(*addrFlag)
	}
	if explicitFlags["data-dir"] {
		cfg.DataDir = strings.TrimSpace(*dataDirFlag)
	}
	if explicitFlags["web-dir"] {
		cfg.WebDir = strings.TrimSpace(*webDirFlag)
	}
	if explicitFlags["sandbox"] {
		cfg.SandboxDriver = strings.TrimSpace(*sandboxFlag)
	}
	if explicitFlags["agent"] {
		cfg.AgentAdapter = strings.TrimSpace(*agentFlag)
	}
	if explicitFlags["docker-image"] {
		cfg.DockerImage = strings.TrimSpace(*dockerImageFlag)
	}
	if explicitFlags["docker-memory"] {
		cfg.DockerMemory = strings.TrimSpace(*dockerMemoryFlag)
	}
	if explicitFlags["docker-cpus"] {
		cfg.DockerCPUs = strings.TrimSpace(*dockerCPUsFlag)
	}
	if explicitFlags["max-concurrency"] && *maxConcFlag > 0 {
		cfg.MaxConcurrency = *maxConcFlag
	}

	st, err := store.New(cfg.DataDir)
	if err != nil {
		log.Fatalf("init store: %v", err)
	}

	var sb sandbox.Driver
	switch strings.ToLower(strings.TrimSpace(cfg.SandboxDriver)) {
	case "docker":
		sb = sandbox.NewDockerDriverWithLimits(cfg.DockerImage, cfg.DockerMemory, cfg.DockerCPUs)
	case "local":
		sb = sandbox.NewLocalDriver()
	default:
		log.Fatalf("unsupported sandbox driver %q", cfg.SandboxDriver)
	}

	ag, err := agent.NewAdapterWithOptions(cfg.AgentAdapter, agent.Options{
		ClaudeModel: cfg.ClaudeModel,
		CodexModel:  cfg.CodexModel,
		PiModel:     cfg.PiModel,
		DSHProfile:  cfg.DSHProfile,
	})
	if err != nil {
		log.Fatal(err)
	}

	pv := preview.NewManager()
	orch := orchestrator.New(st, sb, ag, pv, cfg.DataDir)
	orch.SetConfig(cfgPath, cfg)
	if err := orch.RecoverOnStartup(context.Background()); err != nil {
		log.Fatalf("recover on startup: %v", err)
	}

	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           api.NewServer(orch, cfg.WebDir),
		ReadHeaderTimeout: 10 * time.Second,
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
		orch.Shutdown()
	}()

	log.Printf("ouroboros listening on http://%s (sandbox=%s agent=%s webDir=%s config=%s)", cfg.Addr, sb.Name(), ag.Name(), cfg.WebDir, cfgPath)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("listen: %v", err)
	}
}
