package orchestrator

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/ouroboros/backend/internal/agent"
	"github.com/ouroboros/backend/internal/config"
	"github.com/ouroboros/backend/internal/domain"
	"github.com/ouroboros/backend/internal/gitops"
	"github.com/ouroboros/backend/internal/preview"
	"github.com/ouroboros/backend/internal/sandbox"
	"github.com/ouroboros/backend/internal/store"
	"github.com/ouroboros/backend/internal/workflow"
)

type EventHub struct {
	mu   sync.Mutex
	subs map[string]map[chan domain.WorkItemEvent]struct{}
}

func NewEventHub() *EventHub {
	return &EventHub{
		subs: make(map[string]map[chan domain.WorkItemEvent]struct{}),
	}
}

func (h *EventHub) Subscribe(workItemID string) (<-chan domain.WorkItemEvent, func()) {
	ch := make(chan domain.WorkItemEvent, 64)
	h.mu.Lock()
	if h.subs[workItemID] == nil {
		h.subs[workItemID] = make(map[chan domain.WorkItemEvent]struct{})
	}
	h.subs[workItemID][ch] = struct{}{}
	h.mu.Unlock()

	unsubscribe := func() {
		h.mu.Lock()
		if set, ok := h.subs[workItemID]; ok {
			delete(set, ch)
			if len(set) == 0 {
				delete(h.subs, workItemID)
			}
		}
		h.mu.Unlock()
	}
	return ch, unsubscribe
}

func (h *EventHub) Publish(evt domain.WorkItemEvent) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[evt.WorkItemID] {
		select {
		case ch <- evt:
		default:
		}
	}
}

type Orchestrator struct {
	store        *store.Store
	sandbox      sandbox.Driver
	agentMu      sync.RWMutex
	agent        agent.Adapter
	configPath   string
	cfg          config.Config
	preview      *preview.Manager
	workspaceDir string
	artifactsDir string
	hub          *EventHub

	mu         sync.Mutex
	runCancels map[string]context.CancelFunc
	wg         sync.WaitGroup
}

func New(st *store.Store, sb sandbox.Driver, ag agent.Adapter, pv *preview.Manager, dataDir string) *Orchestrator {
	if absDataDir, err := filepath.Abs(dataDir); err == nil {
		dataDir = absDataDir
	}
	cfg := config.Default()
	cfg.SandboxDriver = sb.Name()
	cfg.AgentAdapter = ag.Name()
	return &Orchestrator{
		store:        st,
		sandbox:      sb,
		agent:        ag,
		cfg:          cfg,
		preview:      pv,
		workspaceDir: filepath.Join(dataDir, "workspaces"),
		artifactsDir: filepath.Join(dataDir, "artifacts"),
		hub:          NewEventHub(),
		runCancels:   make(map[string]context.CancelFunc),
	}
}

func (o *Orchestrator) SetConfig(path string, cfg config.Config) {
	o.agentMu.Lock()
	o.configPath = path
	o.cfg = cfg
	o.agentMu.Unlock()
}

func (o *Orchestrator) currentAgent() agent.Adapter {
	o.agentMu.RLock()
	defer o.agentMu.RUnlock()
	return o.agent
}

func (o *Orchestrator) SandboxName() string { return o.sandbox.Name() }
func (o *Orchestrator) AgentName() string   { return o.currentAgent().Name() }

func (o *Orchestrator) GetSettings() domain.SettingsResponse {
	o.agentMu.RLock()
	defer o.agentMu.RUnlock()
	supported := make([]string, len(agent.SupportedAdapters))
	copy(supported, agent.SupportedAdapters)
	return domain.SettingsResponse{
		AgentAdapter:    o.agent.Name(),
		SandboxDriver:   o.sandbox.Name(),
		ConfigPath:      o.configPath,
		SupportedAgents: supported,
	}
}

func (o *Orchestrator) UpdateAgentAdapter(kind string) (domain.SettingsResponse, error) {
	o.agentMu.Lock()
	defer o.agentMu.Unlock()

	nextAgent, err := agent.NewAdapterWithOptions(kind, agent.Options{
		ClaudeModel: o.cfg.ClaudeModel,
		CodexModel:  o.cfg.CodexModel,
		PiModel:     o.cfg.PiModel,
		DSHProfile:  o.cfg.DSHProfile,
	})
	if err != nil {
		return domain.SettingsResponse{}, fmt.Errorf("%w: %v", domain.ErrValidation, err)
	}

	nextCfg := o.cfg
	nextCfg.AgentAdapter = nextAgent.Name()
	if o.configPath != "" {
		if err := config.Save(o.configPath, nextCfg); err != nil {
			return domain.SettingsResponse{}, fmt.Errorf("persist config: %w", err)
		}
	}
	o.agent = nextAgent
	o.cfg = nextCfg

	supported := make([]string, len(agent.SupportedAdapters))
	copy(supported, agent.SupportedAdapters)
	return domain.SettingsResponse{
		AgentAdapter:    o.agent.Name(),
		SandboxDriver:   o.sandbox.Name(),
		ConfigPath:      o.configPath,
		SupportedAgents: supported,
	}, nil
}

func (o *Orchestrator) RecoverOnStartup(ctx context.Context) error {
	_, _ = o.sandbox.ReconcileAll(ctx)
	o.preview.StopAll()

	items := o.store.List()
	for _, item := range items {
		if item.Phase != domain.PhaseCoding && item.Phase != domain.PhaseVerifying {
			continue
		}
		updated, err := o.store.Update(item.ID, func(wi *domain.WorkItem) error {
			next, err := workflow.CrashRecover(workflow.FromWorkItem(*wi))
			if err != nil {
				return err
			}
			workflow.ApplyToWorkItem(wi, next)
			wi.BlockedReason = "control plane restarted while task was running; sandbox lease released"
			wi.PreviewURL = ""
			wi.PreviewScreenshotURL = ""
			return nil
		})
		if err == nil {
			o.emit(updated.ID, updated.Phase, domain.EventStatus, updated.BlockedReason)
		}
	}
	return nil
}

func (o *Orchestrator) Shutdown() {
	o.mu.Lock()
	for id, cancel := range o.runCancels {
		cancel()
		delete(o.runCancels, id)
	}
	o.mu.Unlock()
	o.wg.Wait()
	o.preview.StopAll()
	_, _ = o.sandbox.ReconcileAll(context.Background())
}

func (o *Orchestrator) ListWorkItems() []domain.WorkItem {
	return o.store.List()
}

func (o *Orchestrator) GetWorkItem(id string) (domain.WorkItem, error) {
	return o.store.Get(id)
}

func (o *Orchestrator) ListEvents(id string) ([]domain.WorkItemEvent, error) {
	return o.store.ListEvents(id)
}

func (o *Orchestrator) SubscribeEvents(id string) ([]domain.WorkItemEvent, <-chan domain.WorkItemEvent, func(), error) {
	if _, err := o.store.Get(id); err != nil {
		return nil, nil, nil, err
	}
	ch, unsub := o.hub.Subscribe(id)
	history, err := o.store.ListEvents(id)
	if err != nil {
		unsub()
		return nil, nil, nil, err
	}
	return history, ch, unsub, nil
}

func (o *Orchestrator) PreviewScreenshot(id string) ([]byte, string, error) {
	inst, ok := o.preview.Get(id)
	if !ok || len(inst.ScreenshotData) == 0 {
		return nil, "", domain.ErrNotFound
	}
	return inst.ScreenshotData, inst.ContentType, nil
}

func (o *Orchestrator) GetArtifact(id, filename string) ([]byte, string, error) {
	cleanName := strings.TrimSpace(filename)
	if cleanName == "" ||
		strings.Contains(cleanName, "/") ||
		strings.Contains(cleanName, `\`) ||
		strings.Contains(cleanName, "..") ||
		filepath.Base(cleanName) != cleanName {
		return nil, "", fmt.Errorf("%w: invalid artifact name %q", gitops.ErrUnsafePath, filename)
	}
	if _, err := o.store.Get(id); err != nil {
		return nil, "", err
	}
	data, err := os.ReadFile(filepath.Join(o.itemArtifactsDir(id), cleanName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", domain.ErrNotFound
		}
		return nil, "", err
	}
	return data, artifactContentType(cleanName), nil
}

func (o *Orchestrator) GetFileTree(ctx context.Context, id string) (domain.FileTreeResponse, error) {
	item, err := o.store.Get(id)
	if err != nil {
		return domain.FileTreeResponse{}, err
	}
	nodes, truncated, err := gitops.BuildFileTree(ctx, o.itemWorkspace(id), item.TargetBranch, 500)
	if err != nil {
		return domain.FileTreeResponse{}, err
	}
	return domain.FileTreeResponse{
		WorkItemID: id,
		Truncated:  truncated,
		Nodes:      nodes,
	}, nil
}

func (o *Orchestrator) ReadFile(id, relPath string) (domain.FileContentResponse, error) {
	if _, err := o.store.Get(id); err != nil {
		return domain.FileContentResponse{}, err
	}
	return gitops.ReadWorkspaceFile(o.itemWorkspace(id), relPath, 128*1024)
}

func (o *Orchestrator) CreateWorkItem(ctx context.Context, rawReq domain.CreateWorkItemRequest) (domain.WorkItem, error) {
	req, err := domain.NormalizeAndValidateCreateRequest(rawReq)
	if err != nil {
		return domain.WorkItem{}, err
	}
	if err := gitops.EnsureRepoReady(ctx, req.RepoURL, req.TargetBranch, req.AutoInitRepo); err != nil {
		return domain.WorkItem{}, fmt.Errorf("%w: %v", domain.ErrValidation, err)
	}
	if req.ParentWorkItemID != "" {
		if _, err := o.store.Get(req.ParentWorkItemID); err != nil {
			return domain.WorkItem{}, fmt.Errorf("%w: parent work item %q not found", domain.ErrValidation, req.ParentWorkItemID)
		}
	}

	id := newID()
	now := time.Now().UTC()
	draft, err := workflow.NewDraft(req.Mode, *req.MaxRetries)
	if err != nil {
		return domain.WorkItem{}, err
	}
	started, err := workflow.Start(draft)
	if err != nil {
		return domain.WorkItem{}, err
	}

	item := domain.WorkItem{
		ID:               id,
		Title:            req.Title,
		Description:      req.Description,
		RepoURL:          req.RepoURL,
		TargetBranch:     req.TargetBranch,
		WorkBranch:       "ouroboros/" + id,
		ParentWorkItemID: req.ParentWorkItemID,
		ItemType:         req.ItemType,
		Mode:             req.Mode,
		AgentAdapter:     o.currentAgent().Name(),
		Source:           *req.Source,
		CreatedAt:        now,
		UpdatedAt:        now,
	}
	workflow.ApplyToWorkItem(&item, started)

	if err := o.store.Create(item); err != nil {
		return domain.WorkItem{}, err
	}
	createMsg := fmt.Sprintf("work item created (type=%s, mode=%s, source=%s)", item.ItemType, item.Mode, item.Source.Kind)
	if item.ParentWorkItemID != "" {
		createMsg = fmt.Sprintf("work item created (type=%s, mode=%s, source=%s, parent=%s)", item.ItemType, item.Mode, item.Source.Kind, item.ParentWorkItemID)
	}
	o.emit(item.ID, item.Phase, domain.EventStatus, createMsg)

	if item.Mode == domain.ModeGated {
		o.launchWorker(item.ID, o.runGenerateSpec)
	} else {
		o.launchWorker(item.ID, func(runCtx context.Context, workID string) {
			o.runCodingAndVerifyLoop(runCtx, workID, "", "")
		})
	}
	return item, nil
}

func (o *Orchestrator) DeleteWorkItem(id string) error {
	if _, err := o.store.Get(id); err != nil {
		return err
	}
	o.cancelRunning(id)
	_ = o.sandbox.Cleanup(context.Background(), id)
	_ = o.preview.Stop(id)
	_ = os.RemoveAll(o.itemWorkspace(id))
	_ = os.RemoveAll(o.itemArtifactsDir(id))
	return o.store.Delete(id)
}

func (o *Orchestrator) RerunWorkItem(ctx context.Context, id string) (domain.WorkItem, error) {
	orig, err := o.store.Get(id)
	if err != nil {
		return domain.WorkItem{}, err
	}
	maxRetries := orig.MaxRetries
	src := orig.Source
	if src.Kind == "" {
		src.Kind = domain.SourceKindWeb
	}
	return o.CreateWorkItem(ctx, domain.CreateWorkItemRequest{
		Title:            orig.Title,
		Description:      orig.Description,
		RepoURL:          orig.RepoURL,
		TargetBranch:     orig.TargetBranch,
		Mode:             orig.Mode,
		AutoInitRepo:     true,
		MaxRetries:       &maxRetries,
		Source:           &src,
		ParentWorkItemID: orig.ParentWorkItemID,
		ItemType:         orig.ItemType,
	})
}

func (o *Orchestrator) ListProjects() []domain.ProjectRepo {
	return o.store.ListProjects()
}

func (o *Orchestrator) CreateProject(ctx context.Context, req domain.CreateProjectRequest) (domain.ProjectRepo, error) {
	name := strings.TrimSpace(req.Name)
	repoURL := strings.TrimSpace(req.RepoURL)
	branch := strings.TrimSpace(req.TargetBranch)
	if branch == "" {
		branch = "main"
	}
	if name == "" || repoURL == "" {
		return domain.ProjectRepo{}, fmt.Errorf("%w: name and repoUrl are required", domain.ErrValidation)
	}
	if err := gitops.EnsureRepoReady(ctx, repoURL, branch, req.AutoInitRepo); err != nil {
		return domain.ProjectRepo{}, fmt.Errorf("%w: %v", domain.ErrValidation, err)
	}
	proj := domain.ProjectRepo{
		ID:           "proj-" + strings.TrimPrefix(newID(), "wi-"),
		Name:         name,
		RepoURL:      repoURL,
		TargetBranch: branch,
		AutoInitRepo: req.AutoInitRepo,
		CreatedAt:    time.Now().UTC(),
	}
	if err := o.store.CreateProject(proj); err != nil {
		return domain.ProjectRepo{}, err
	}
	return proj, nil
}

func (o *Orchestrator) DeleteProject(id string) error {
	return o.store.DeleteProject(id)
}

func (o *Orchestrator) ApproveSpec(id string) (domain.WorkItem, error) {
	updated, err := o.store.Update(id, func(wi *domain.WorkItem) error {
		approved, err := workflow.ApproveSpec(workflow.FromWorkItem(*wi))
		if err != nil {
			return err
		}
		coding, err := workflow.StartCoding(approved)
		if err != nil {
			return err
		}
		workflow.ApplyToWorkItem(wi, coding)
		return nil
	})
	if err != nil {
		return domain.WorkItem{}, err
	}
	o.emit(updated.ID, updated.Phase, domain.EventStatus, "spec approved; starting isolated sandbox coding")
	o.launchWorker(updated.ID, func(runCtx context.Context, workID string) {
		o.runCodingAndVerifyLoop(runCtx, workID, "", "")
	})
	return updated, nil
}

func (o *Orchestrator) RequestChanges(id string, req domain.RequestChangesRequest) (domain.WorkItem, error) {
	feedback := strings.TrimSpace(req.Feedback)
	if feedback == "" {
		return domain.WorkItem{}, fmt.Errorf("%w: feedback is required", domain.ErrValidation)
	}

	_ = o.preview.Stop(id)

	updated, err := o.store.Update(id, func(wi *domain.WorkItem) error {
		next, err := workflow.HumanRequestChanges(workflow.FromWorkItem(*wi))
		if err != nil {
			return err
		}
		workflow.ApplyToWorkItem(wi, next)
		wi.ReviewFeedback = feedback
		wi.PreviewURL = ""
		wi.PreviewScreenshotURL = ""
		return nil
	})
	if err != nil {
		return domain.WorkItem{}, err
	}
	o.emit(updated.ID, updated.Phase, domain.EventStatus, fmt.Sprintf("changes requested by reviewer: %s", feedback))
	o.launchWorker(updated.ID, func(runCtx context.Context, workID string) {
		o.runCodingAndVerifyLoop(runCtx, workID, "", feedback)
	})
	return updated, nil
}

func (o *Orchestrator) Unblock(id string, req domain.UnblockRequest) (domain.WorkItem, error) {
	if adapterKind := strings.TrimSpace(req.AgentAdapter); adapterKind != "" {
		if _, err := o.UpdateAgentAdapter(adapterKind); err != nil {
			return domain.WorkItem{}, err
		}
	}
	activeAdapter := o.currentAgent().Name()
	note := strings.TrimSpace(req.Note)
	updated, err := o.store.Update(id, func(wi *domain.WorkItem) error {
		next, err := workflow.HumanUnblockRetry(workflow.FromWorkItem(*wi))
		if err != nil {
			return err
		}
		workflow.ApplyToWorkItem(wi, next)
		wi.AgentAdapter = activeAdapter
		wi.BlockedReason = ""
		if note != "" {
			wi.ReviewFeedback = note
		}
		return nil
	})
	if err != nil {
		return domain.WorkItem{}, err
	}
	o.emit(updated.ID, updated.Phase, domain.EventStatus, fmt.Sprintf("unblocked by human; resuming coding loop (adapter=%s)", updated.AgentAdapter))
	o.launchWorker(updated.ID, func(runCtx context.Context, workID string) {
		o.runCodingAndVerifyLoop(runCtx, workID, "", updated.ReviewFeedback)
	})
	return updated, nil
}

func (o *Orchestrator) MarkFailed(id string) (domain.WorkItem, error) {
	o.cancelRunning(id)
	_ = o.sandbox.Cleanup(context.Background(), id)
	_ = o.preview.Stop(id)

	updated, err := o.store.Update(id, func(wi *domain.WorkItem) error {
		next, err := workflow.MarkFailed(workflow.FromWorkItem(*wi))
		if err != nil {
			return err
		}
		workflow.ApplyToWorkItem(wi, next)
		wi.PreviewURL = ""
		wi.PreviewScreenshotURL = ""
		return nil
	})
	if err != nil {
		return domain.WorkItem{}, err
	}
	o.emit(updated.ID, updated.Phase, domain.EventStatus, "marked failed by human")
	return updated, nil
}

func (o *Orchestrator) Cancel(id string) (domain.WorkItem, error) {
	o.cancelRunning(id)
	_ = o.sandbox.Cleanup(context.Background(), id)
	_ = o.preview.Stop(id)

	updated, err := o.store.Update(id, func(wi *domain.WorkItem) error {
		next, err := workflow.Cancel(workflow.FromWorkItem(*wi))
		if err != nil {
			return err
		}
		workflow.ApplyToWorkItem(wi, next)
		wi.PreviewURL = ""
		wi.PreviewScreenshotURL = ""
		return nil
	})
	if err != nil {
		return domain.WorkItem{}, err
	}
	o.emit(updated.ID, updated.Phase, domain.EventStatus, "work item canceled; sandbox and preview destroyed")
	return updated, nil
}

func (o *Orchestrator) ApproveReview(ctx context.Context, id string, req domain.ApproveReviewRequest) (domain.WorkItem, error) {
	expectedSHA := strings.TrimSpace(req.ExpectedSHA)

	// Fast-path idempotent replay if already Done.
	current, err := o.store.Get(id)
	if err != nil {
		return domain.WorkItem{}, err
	}
	if current.Phase == domain.PhaseDone && current.MergeCount == 1 {
		if _, err := workflow.HumanApproveReview(workflow.FromWorkItem(current), expectedSHA); err != nil {
			return domain.WorkItem{}, err
		}
		return current, nil
	}

	mergingItem, err := o.store.Update(id, func(wi *domain.WorkItem) error {
		next, err := workflow.HumanApproveReview(workflow.FromWorkItem(*wi), expectedSHA)
		if err != nil {
			return err
		}
		workflow.ApplyToWorkItem(wi, next)
		return nil
	})
	if err != nil {
		return domain.WorkItem{}, err
	}
	// If already Done concurrently before update lock, return idempotently.
	if mergingItem.Phase == domain.PhaseDone && mergingItem.MergeCount == 1 {
		return mergingItem, nil
	}

	o.emit(id, domain.PhaseMerging, domain.EventMerge, fmt.Sprintf("Merge Gate verified SHA %s; merging into %s", mergingItem.VerifiedSHA, mergingItem.TargetBranch))
	return o.executeProtectedMerge(ctx, id, mergingItem)
}

func (o *Orchestrator) executeProtectedMerge(ctx context.Context, id string, mergingItem domain.WorkItem) (domain.WorkItem, error) {
	ws := o.itemWorkspace(id)
	var liveShot []byte
	var liveContentType string
	if inst, ok := o.preview.Get(id); ok && len(inst.ScreenshotData) > 0 {
		liveShot = append([]byte(nil), inst.ScreenshotData...)
		liveContentType = inst.ContentType
	}

	mergedSHA, mergeErr := gitops.ProtectedMerge(ctx, mergingItem.RepoURL, ws, mergingItem.TargetBranch, mergingItem.WorkBranch, mergingItem.ReviewApprovedSHA)
	if mergeErr != nil {
		_ = o.preview.Stop(id)
		blocked, updErr := o.store.Update(id, func(wi *domain.WorkItem) error {
			next, err := workflow.MergeConflictOrFail(workflow.FromWorkItem(*wi))
			if err != nil {
				return err
			}
			workflow.ApplyToWorkItem(wi, next)
			wi.BlockedReason = mergeErr.Error()
			wi.PreviewURL = ""
			wi.PreviewScreenshotURL = ""
			return nil
		})
		if updErr != nil {
			return domain.WorkItem{}, updErr
		}
		o.emit(id, blocked.Phase, domain.EventError, "merge failed: "+mergeErr.Error())
		return blocked, fmt.Errorf("%w: %v", domain.ErrConflict, mergeErr)
	}

	_ = o.preview.Stop(id)
	_ = o.sandbox.Cleanup(ctx, id)

	artifacts := o.collectDeliveryArtifacts(ctx, mergingItem, ws, mergedSHA, liveShot, liveContentType)

	doneItem, err := o.store.Update(id, func(wi *domain.WorkItem) error {
		next, err := workflow.MergeCommit(workflow.FromWorkItem(*wi))
		if err != nil {
			return err
		}
		workflow.ApplyToWorkItem(wi, next)
		wi.MergedSHA = mergedSHA
		wi.Artifacts = artifacts
		wi.PreviewURL = ""
		wi.PreviewScreenshotURL = ""
		return nil
	})
	if err != nil {
		return domain.WorkItem{}, err
	}
	o.emit(id, doneItem.Phase, domain.EventMerge, fmt.Sprintf("merged commit %s into %s; ephemeral preview destroyed; %d delivery artifact(s) archived", doneItem.MergedSHA, doneItem.TargetBranch, len(doneItem.Artifacts)))
	return doneItem, nil
}

func (o *Orchestrator) runGenerateSpec(ctx context.Context, id string) {
	item, err := o.store.Get(id)
	if err != nil || ctx.Err() != nil {
		return
	}
	ws := o.itemWorkspace(id)
	ag := o.currentAgent()
	stepID := o.startStep(id, "Generate Spec", domain.PhaseSpecPending, ag.Name()+" generate-spec")
	o.emit(id, item.Phase, domain.EventLog, "preparing workspace to generate implementation spec")
	if err := gitops.PrepareWorkspace(ctx, item.RepoURL, item.TargetBranch, item.WorkBranch, ws); err != nil {
		o.finishStep(id, stepID, "failed", 1, err.Error())
		o.handleFailureToBlocked(id, "prepare workspace for spec failed: "+err.Error())
		return
	}
	specRes, err := ag.GenerateSpec(ctx, agent.SpecRequest{
		WorkItemID:   item.ID,
		Title:        item.Title,
		Description:  item.Description,
		ItemType:     string(item.ItemType),
		WorkspaceDir: ws,
	})
	if err != nil {
		o.finishStep(id, stepID, "failed", 1, err.Error())
		if ctx.Err() != nil {
			return
		}
		o.handleFailureToBlocked(id, "spec generation failed: "+err.Error())
		return
	}
	o.finishStep(id, stepID, "passed", 0, specRes.Plan)
	updated, updErr := o.store.Update(id, func(wi *domain.WorkItem) error {
		if wi.Phase != domain.PhaseSpecPending {
			return domain.ErrConflict
		}
		wi.SpecPlan = specRes.Plan
		return nil
	})
	if updErr == nil {
		o.emit(id, updated.Phase, domain.EventStatus, "spec plan ready for human approval")
	}
}

func (o *Orchestrator) runCodingAndVerifyLoop(ctx context.Context, id, initialFailureLogs, reviewFeedback string) {
	failureLogs := initialFailureLogs
	for {
		if ctx.Err() != nil {
			return
		}
		item, err := o.store.Get(id)
		if err != nil || item.Phase != domain.PhaseCoding {
			return
		}

		ws := o.itemWorkspace(id)
		attempt := item.Retries + 1
		ag := o.currentAgent()
		o.emit(id, domain.PhaseCoding, domain.EventLog, fmt.Sprintf("coding attempt %d (adapter=%s, retries=%d/%d)", attempt, ag.Name(), item.Retries, item.MaxRetries))

		codingStepID := o.startStep(id, fmt.Sprintf("Coding Attempt #%d", attempt), domain.PhaseCoding, ag.Name()+" coding")

		if err := gitops.PrepareWorkspace(ctx, item.RepoURL, item.TargetBranch, item.WorkBranch, ws); err != nil {
			o.finishStep(id, codingStepID, "failed", 1, err.Error())
			o.handleCodingBlocked(id, "prepare workspace failed: "+err.Error())
			return
		}
		beforeSHA, _ := gitops.HeadSHA(ctx, ws)

		codingRes, err := ag.ExecuteCoding(ctx, agent.CodingRequest{
			WorkItemID:     item.ID,
			Title:          item.Title,
			Description:    item.Description,
			ItemType:       string(item.ItemType),
			SpecPlan:       item.SpecPlan,
			WorkspaceDir:   ws,
			Attempt:        attempt,
			FailureLogs:    failureLogs,
			ReviewFeedback: reviewFeedback,
		}, func(line string) {
			o.emit(id, domain.PhaseCoding, domain.EventLog, line)
		})
		if codingRes.Command != "" {
			o.setStepCommand(id, codingStepID, codingRes.Command)
		}
		if err != nil {
			o.finishStep(id, codingStepID, "failed", codingRes.ExitCode, strings.TrimSpace(codingRes.Output+"\n"+err.Error()))
			if ctx.Err() != nil {
				return
			}
			o.handleCodingBlocked(id, err.Error())
			return
		}

		headSHA, err := gitops.CommitOrAcceptNewCommits(
			ctx,
			ws,
			beforeSHA,
			item.TargetBranch,
			item.WorkBranch,
			fmt.Sprintf("ouroboros(%s): attempt %d", item.ID, attempt),
			item.HeadSHA == "",
		)
		if err != nil {
			diag := strings.TrimSpace(err.Error() + "\n" + codingRes.Output)
			o.finishStep(id, codingStepID, "failed", codingRes.ExitCode, diag)
			o.handleCodingBlocked(id, "commit changes failed: "+err.Error())
			return
		}
		o.emit(id, domain.PhaseCoding, domain.EventLog, fmt.Sprintf("workspace changes committed at %s; starting verification", headSHA))
		stepOutput := codingRes.Summary
		if codingRes.Output != "" {
			stepOutput = codingRes.Summary + "\n---\n" + codingRes.Output
		}
		o.finishStep(id, codingStepID, "passed", 0, stepOutput)

		verifyingItem, err := o.store.Update(id, func(wi *domain.WorkItem) error {
			next, err := workflow.FinishCoding(workflow.FromWorkItem(*wi), headSHA)
			if err != nil {
				return err
			}
			workflow.ApplyToWorkItem(wi, next)
			return nil
		})
		if err != nil {
			return
		}
		o.emit(id, verifyingItem.Phase, domain.EventVerify, fmt.Sprintf("running deterministic verification for commit %s", headSHA))

		verifyCmd := buildVerifyCommand(ws, verifyingItem.TargetBranch)
		verifyStepID := o.startStep(id, fmt.Sprintf("Verify #%d", attempt), domain.PhaseVerifying, verifyCmd)
		res, verifyErr := o.sandbox.RunCommand(ctx, sandbox.RunSpec{
			WorkItemID:   id,
			WorkspaceDir: ws,
			Command:      verifyCmd,
			Timeout:      2 * time.Minute,
		})
		if ctx.Err() != nil {
			o.finishStep(id, verifyStepID, "failed", -1, "canceled")
			return
		}

		if verifyErr != nil {
			o.finishStep(id, verifyStepID, "failed", res.ExitCode, res.Output)
			report := fmt.Sprintf("exit=%d\n%s", res.ExitCode, strings.TrimSpace(res.Output))
			nextItem, updErr := o.store.Update(id, func(wi *domain.WorkItem) error {
				next, err := workflow.VerifyFail(workflow.FromWorkItem(*wi))
				if err != nil {
					return err
				}
				workflow.ApplyToWorkItem(wi, next)
				wi.VerifyReport = report
				if next.Phase == domain.PhaseBlocked {
					wi.BlockedReason = "verification failed and retry budget exhausted:\n" + report
				}
				return nil
			})
			if updErr != nil {
				return
			}
			o.emit(id, nextItem.Phase, domain.EventError, fmt.Sprintf("verification failed (exit=%d)", res.ExitCode))
			if nextItem.Phase == domain.PhaseCoding {
				failureLogs = report
				continue
			}
			return
		}

		o.finishStep(id, verifyStepID, "passed", 0, res.Output)

		diff, diffErr := gitops.DiffAgainstTarget(ctx, ws, verifyingItem.TargetBranch)
		if diffErr != nil {
			diff = fmt.Sprintf("(diff unavailable: %v)", diffErr)
		}

		report := fmt.Sprintf("PASS (exit=0)\nCommand: %s\n%s", verifyCmd, strings.TrimSpace(res.Output))

		if verifyingItem.Mode == domain.ModeAuto {
			mergingItem, updErr := o.store.Update(id, func(wi *domain.WorkItem) error {
				next, err := workflow.VerifyPass(workflow.FromWorkItem(*wi))
				if err != nil {
					return err
				}
				workflow.ApplyToWorkItem(wi, next)
				wi.VerifyReport = report
				wi.Diff = diff
				wi.PreviewURL = ""
				wi.PreviewScreenshotURL = ""
				wi.BlockedReason = ""
				return nil
			})
			if updErr != nil || ctx.Err() != nil {
				return
			}
			o.emit(id, mergingItem.Phase, domain.EventMerge, fmt.Sprintf("verification passed in auto mode; proceeding directly to Merge Gate for SHA %s", headSHA))
			_, _ = o.executeProtectedMerge(ctx, id, mergingItem)
			return
		}

		inst, pvErr := o.preview.Start(ctx, id, ws, headSHA)
		if pvErr != nil {
			o.handleFailureToBlocked(id, "start ephemeral preview failed: "+pvErr.Error())
			return
		}

		screenshotURL := fmt.Sprintf("/api/v1/work-items/%s/preview-screenshot?sha=%s", id, headSHA)
		reviewItem, updErr := o.store.Update(id, func(wi *domain.WorkItem) error {
			next, err := workflow.VerifyPass(workflow.FromWorkItem(*wi))
			if err != nil {
				return err
			}
			workflow.ApplyToWorkItem(wi, next)
			wi.VerifyReport = report
			wi.Diff = diff
			wi.PreviewURL = inst.URL
			wi.PreviewScreenshotURL = screenshotURL
			wi.BlockedReason = ""
			return nil
		})
		if updErr != nil {
			_ = o.preview.Stop(id)
			return
		}
		o.emit(id, reviewItem.Phase, domain.EventPreview, fmt.Sprintf("verification passed; ephemeral preview ready at %s", inst.URL))
		return
	}
}

func (o *Orchestrator) handleCodingBlocked(id, reason string) {
	_ = o.sandbox.Cleanup(context.Background(), id)
	updated, err := o.store.Update(id, func(wi *domain.WorkItem) error {
		next, err := workflow.CodingBlocked(workflow.FromWorkItem(*wi))
		if err != nil {
			return err
		}
		workflow.ApplyToWorkItem(wi, next)
		wi.BlockedReason = reason
		return nil
	})
	if err == nil {
		o.emit(id, updated.Phase, domain.EventError, "coding blocked: "+reason)
	}
}

func (o *Orchestrator) handleFailureToBlocked(id, reason string) {
	_ = o.sandbox.Cleanup(context.Background(), id)
	_ = o.preview.Stop(id)
	updated, err := o.store.Update(id, func(wi *domain.WorkItem) error {
		st := workflow.FromWorkItem(*wi)
		switch st.Phase {
		case domain.PhaseCoding:
			next, err := workflow.CodingBlocked(st)
			if err != nil {
				return err
			}
			workflow.ApplyToWorkItem(wi, next)
		case domain.PhaseVerifying:
			next, err := workflow.CrashRecover(st)
			if err != nil {
				return err
			}
			workflow.ApplyToWorkItem(wi, next)
		default:
			wi.BlockedReason = reason
			return nil
		}
		wi.BlockedReason = reason
		wi.PreviewURL = ""
		wi.PreviewScreenshotURL = ""
		return nil
	})
	if err == nil {
		o.emit(id, updated.Phase, domain.EventError, reason)
	}
}

func (o *Orchestrator) launchWorker(id string, fn func(context.Context, string)) {
	o.cancelRunning(id)
	runCtx, cancel := context.WithCancel(context.Background())

	o.mu.Lock()
	o.runCancels[id] = cancel
	o.mu.Unlock()

	o.wg.Add(1)
	go func() {
		defer o.wg.Done()
		defer func() {
			o.mu.Lock()
			if current, ok := o.runCancels[id]; ok {
				_ = current
				delete(o.runCancels, id)
			}
			o.mu.Unlock()
			cancel()
		}()
		fn(runCtx, id)
	}()
}

func (o *Orchestrator) cancelRunning(id string) {
	o.mu.Lock()
	cancel, ok := o.runCancels[id]
	if ok {
		delete(o.runCancels, id)
	}
	o.mu.Unlock()
	if ok {
		cancel()
	}
}

func (o *Orchestrator) itemWorkspace(id string) string {
	return filepath.Join(o.workspaceDir, id)
}

func (o *Orchestrator) itemArtifactsDir(id string) string {
	return filepath.Join(o.artifactsDir, id)
}

func (o *Orchestrator) collectDeliveryArtifacts(ctx context.Context, item domain.WorkItem, ws, mergedSHA string, liveShot []byte, liveContentType string) []domain.WorkItemArtifact {
	artDir := o.itemArtifactsDir(item.ID)
	_ = os.RemoveAll(artDir)
	if err := os.MkdirAll(artDir, 0o755); err != nil {
		return nil
	}

	now := time.Now().UTC()
	var out []domain.WorkItemArtifact

	shotData := liveShot
	shotCType := liveContentType
	if len(shotData) == 0 {
		if capData, capType, err := o.preview.CaptureSnapshot(ctx, item.ID, ws, mergedSHA); err == nil && len(capData) > 0 {
			shotData = capData
			shotCType = capType
		}
	}
	if len(shotData) > 0 {
		ext := ".svg"
		if strings.Contains(shotCType, "png") {
			ext = ".png"
		} else if strings.Contains(shotCType, "jpeg") {
			ext = ".jpg"
		} else if strings.Contains(shotCType, "webp") {
			ext = ".webp"
		}
		storedName := "runtime-preview" + ext
		if writeErr := os.WriteFile(filepath.Join(artDir, storedName), shotData, 0o644); writeErr == nil {
			out = append(out, domain.WorkItemArtifact{
				ID:          "art-runtime-preview",
				Name:        storedName,
				Title:       "运行时界面预览快照",
				Kind:        "runtime_preview",
				URL:         fmt.Sprintf("/api/v1/work-items/%s/artifacts/%s", item.ID, storedName),
				ContentType: artifactContentType(storedName),
				Size:        int64(len(shotData)),
				CreatedAt:   now,
			})
		}
	}

	changedSet := make(map[string]bool)
	if nodes, _, err := gitops.BuildFileTree(ctx, ws, item.TargetBranch, 1000); err == nil {
		collectChangedPaths(nodes, changedSet)
	}

	var candidates []string
	seen := make(map[string]bool)
	_ = filepath.WalkDir(ws, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == ".git" || base == "node_modules" || base == ".cache" || base == "vendor" || base == "bin" || base == "data" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(ws, path)
		if relErr != nil {
			return nil
		}
		slash := filepath.ToSlash(rel)
		if !isSupportedImageExt(slash) {
			return nil
		}
		if !isScreenshotDir(slash) && !changedSet[slash] {
			return nil
		}
		if seen[slash] {
			return nil
		}
		seen[slash] = true
		candidates = append(candidates, slash)
		return nil
	})
	sort.Strings(candidates)

	const maxWorkspaceShots = 12
	const maxImageBytes = 5 * 1024 * 1024
	for _, relPath := range candidates {
		if len(out) >= maxWorkspaceShots+1 {
			break
		}
		fullPath := filepath.Join(ws, filepath.FromSlash(relPath))
		info, err := os.Stat(fullPath)
		if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxImageBytes {
			continue
		}
		data, err := os.ReadFile(fullPath)
		if err != nil {
			continue
		}
		idx := len(out)
		storedName := fmt.Sprintf("shot-%02d-%s", idx, sanitizeArtifactBase(filepath.Base(relPath)))
		if writeErr := os.WriteFile(filepath.Join(artDir, storedName), data, 0o644); writeErr != nil {
			continue
		}
		out = append(out, domain.WorkItemArtifact{
			ID:          fmt.Sprintf("art-ws-%02d", idx),
			Name:        storedName,
			Title:       "功能运行图：" + relPath,
			Kind:        "workspace_screenshot",
			URL:         fmt.Sprintf("/api/v1/work-items/%s/artifacts/%s", item.ID, storedName),
			ContentType: artifactContentType(storedName),
			SourcePath:  relPath,
			Size:        int64(len(data)),
			CreatedAt:   now,
		})
	}

	return out
}

func collectChangedPaths(nodes []domain.FileTreeNode, out map[string]bool) {
	for _, n := range nodes {
		if !n.IsDir && n.Changed {
			out[n.Path] = true
		}
		if len(n.Children) > 0 {
			collectChangedPaths(n.Children, out)
		}
	}
}

func isSupportedImageExt(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".svg":
		return true
	default:
		return false
	}
}

func isScreenshotDir(slashPath string) bool {
	lower := strings.ToLower(slashPath)
	return strings.HasPrefix(lower, "docs/screenshots/") ||
		strings.HasPrefix(lower, "screenshots/") ||
		strings.HasPrefix(lower, "artifacts/")
}

func sanitizeArtifactBase(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	res := b.String()
	if res == "" {
		return "image.png"
	}
	return res
}

func artifactContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".svg":
		return "image/svg+xml"
	default:
		return "application/octet-stream"
	}
}

func (o *Orchestrator) emit(id string, phase domain.Phase, kind domain.EventKind, message string) {
	evt, err := o.store.AppendEvent(id, phase, kind, message)
	if err == nil {
		o.hub.Publish(evt)
	}
}

func (o *Orchestrator) startStep(id, name string, phase domain.Phase, command string) string {
	stepID := "step-" + strings.TrimPrefix(newID(), "wi-")
	_, _ = o.store.Update(id, func(wi *domain.WorkItem) error {
		wi.Steps = append(wi.Steps, domain.ExecutionStep{
			ID:        stepID,
			Name:      name,
			Phase:     phase,
			Command:   command,
			Status:    "running",
			StartedAt: time.Now().UTC(),
		})
		return nil
	})
	return stepID
}

func (o *Orchestrator) setStepCommand(id, stepID, command string) {
	_, _ = o.store.Update(id, func(wi *domain.WorkItem) error {
		for i := range wi.Steps {
			if wi.Steps[i].ID == stepID {
				wi.Steps[i].Command = command
				break
			}
		}
		return nil
	})
}

func (o *Orchestrator) finishStep(id, stepID, status string, exitCode int, output string) {
	now := time.Now().UTC()
	const maxStepOutput = 8 * 1024
	trimmed := strings.TrimSpace(output)
	if len(trimmed) > maxStepOutput {
		trimmed = "...(truncated)...\n" + trimmed[len(trimmed)-maxStepOutput:]
	}
	_, _ = o.store.Update(id, func(wi *domain.WorkItem) error {
		for i := range wi.Steps {
			if wi.Steps[i].ID == stepID {
				wi.Steps[i].Status = status
				wi.Steps[i].ExitCode = exitCode
				wi.Steps[i].FinishedAt = &now
				wi.Steps[i].DurationMs = now.Sub(wi.Steps[i].StartedAt).Milliseconds()
				wi.Steps[i].Output = trimmed
				break
			}
		}
		return nil
	})
}

func buildVerifyCommand(workspaceDir, targetBranch string) string {
	for _, script := range []string{"verify.sh", "scripts/verify.sh", "test.sh"} {
		if info, err := os.Stat(filepath.Join(workspaceDir, script)); err == nil && !info.IsDir() {
			return "bash " + script
		}
	}
	if _, err := os.Stat(filepath.Join(workspaceDir, "verify-status.txt")); err == nil {
		return `grep -qx "PASS" verify-status.txt`
	}
	if _, err := os.Stat(filepath.Join(workspaceDir, "go.mod")); err == nil {
		return "go test ./..."
	}
	if pkgBytes, err := os.ReadFile(filepath.Join(workspaceDir, "package.json")); err == nil {
		if _, nmErr := os.Stat(filepath.Join(workspaceDir, "node_modules")); nmErr == nil && strings.Contains(string(pkgBytes), `"build"`) {
			return "npm run build"
		}
	}
	branch := strings.TrimSpace(targetBranch)
	if branch == "" {
		branch = "main"
	}
	return fmt.Sprintf(`changed="$(git diff --name-only origin/%s...HEAD)" && test -n "$changed" && git diff --stat origin/%s...HEAD`, branch, branch)
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("wi-%d-%s", time.Now().UTC().UnixNano(), hex.EncodeToString(b[:]))
}

var _ = errors.Is
