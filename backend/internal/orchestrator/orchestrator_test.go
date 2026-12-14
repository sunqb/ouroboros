package orchestrator

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ouroboros/backend/internal/agent"
	"github.com/ouroboros/backend/internal/config"
	"github.com/ouroboros/backend/internal/domain"
	"github.com/ouroboros/backend/internal/gitops"
	"github.com/ouroboros/backend/internal/preview"
	"github.com/ouroboros/backend/internal/sandbox"
	"github.com/ouroboros/backend/internal/store"
)

func waitForPhase(t *testing.T, orch *Orchestrator, id string, targets ...domain.Phase) domain.WorkItem {
	t.Helper()
	deadline := time.Now().Add(35 * time.Second)
	for {
		item, err := orch.GetWorkItem(id)
		if err != nil {
			t.Fatalf("GetWorkItem: %v", err)
		}
		for _, target := range targets {
			if item.Phase == target {
				return item
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for phases %v; current=%s blockedReason=%s steps=%+v", targets, item.Phase, item.BlockedReason, item.Steps)
		}
		time.Sleep(40 * time.Millisecond)
	}
}

func TestOrchestratorGatedFullFlowWithRetryFeedbackAndIdempotentMerge(t *testing.T) {
	dataDir := t.TempDir()
	repoTmp := t.TempDir()
	bareRepo, err := gitops.EnsureBareRepoWithMain(repoTmp)
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}

	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	pv := preview.NewManager()
	orch := New(st, sandbox.NewLocalDriver(), agent.NewMockAdapter(), pv, dataDir)
	defer orch.Shutdown()

	maxRetries := 2
	created, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Refresh Landing",
		Description:  "Update homepage banner [fail-once]",
		RepoURL:      bareRepo,
		TargetBranch: "main",
		Mode:         domain.ModeGated,
		MaxRetries:   &maxRetries,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem: %v", err)
	}
	if created.Phase != domain.PhaseSpecPending || created.Source.Kind != domain.SourceKindWeb {
		t.Fatalf("unexpected created state: %+v", created)
	}

	// Wait for SpecPlan to populate while staying in SpecPending.
	deadline := time.Now().Add(10 * time.Second)
	for {
		item, _ := orch.GetWorkItem(created.ID)
		if item.SpecPlan != "" {
			if item.Phase != domain.PhaseSpecPending {
				t.Fatalf("gated item moved past SpecPending without approval: %s", item.Phase)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for spec plan")
		}
		time.Sleep(30 * time.Millisecond)
	}

	// Approve spec -> fails once then retries and reaches ReviewPending with active preview.
	if _, err := orch.ApproveSpec(created.ID); err != nil {
		t.Fatalf("ApproveSpec: %v", err)
	}
	reviewed := waitForPhase(t, orch, created.ID, domain.PhaseReviewPending)
	if reviewed.Retries != 1 || !reviewed.PreviewActive || reviewed.PreviewURL == "" {
		t.Fatalf("expected 1 retry and active preview, got %+v", reviewed)
	}
	firstPreviewURL := reviewed.PreviewURL
	resp, err := http.Get(firstPreviewURL)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("preview URL not reachable: %v", err)
	}
	_ = resp.Body.Close()

	// Request changes -> old preview destroyed, new preview reflects feedback.
	if _, err := orch.RequestChanges(created.ID, domain.RequestChangesRequest{Feedback: "Highlight SLA badge"}); err != nil {
		t.Fatalf("RequestChanges: %v", err)
	}
	if _, err := http.Get(firstPreviewURL); err == nil {
		t.Fatal("expected first preview URL to be stopped after RequestChanges")
	}
	reviewed2 := waitForPhase(t, orch, created.ID, domain.PhaseReviewPending)
	if reviewed2.HeadSHA == reviewed.HeadSHA || !strings.Contains(reviewed2.Diff, "Highlight SLA badge") {
		t.Fatalf("expected updated diff with feedback, got sha1=%s sha2=%s diff=%s", reviewed.HeadSHA, reviewed2.HeadSHA, reviewed2.Diff)
	}
	secondPreviewURL := reviewed2.PreviewURL

	// Approve review -> protected merge -> Done and preview destroyed.
	doneItem, err := orch.ApproveReview(context.Background(), created.ID, domain.ApproveReviewRequest{ExpectedSHA: reviewed2.VerifiedSHA})
	if err != nil {
		t.Fatalf("ApproveReview: %v", err)
	}
	if doneItem.Phase != domain.PhaseDone || doneItem.MergeCount != 1 || doneItem.MergedSHA != reviewed2.VerifiedSHA || doneItem.PreviewActive {
		t.Fatalf("unexpected Done state: %+v", doneItem)
	}
	if _, err := http.Get(secondPreviewURL); err == nil {
		t.Fatal("expected preview URL to be destroyed after Done")
	}

	// Idempotent replay of ApproveReview must succeed without duplicating merge.
	replayed, err := orch.ApproveReview(context.Background(), created.ID, domain.ApproveReviewRequest{ExpectedSHA: reviewed2.VerifiedSHA})
	if err != nil || replayed.MergeCount != 1 {
		t.Fatalf("expected idempotent replay, got %+v err=%v", replayed, err)
	}

	// Confirm bare main has the merged content.
	verifyClone := filepath.Join(t.TempDir(), "verify")
	if out, err := exec.Command("git", "clone", "--branch", "main", bareRepo, verifyClone).CombinedOutput(); err != nil {
		t.Fatalf("clone verify failed: %v (%s)", err, string(out))
	}
	htmlBytes, err := os.ReadFile(filepath.Join(verifyClone, "index.html"))
	if err != nil || !strings.Contains(string(htmlBytes), "Highlight SLA badge") {
		t.Fatalf("merged bare repo missing feedback update: %s err=%v", string(htmlBytes), err)
	}
}

func assertNeverEnteredReviewPending(t *testing.T, orch *Orchestrator, id string) {
	t.Helper()
	evts, err := orch.ListEvents(id)
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	for _, e := range evts {
		if e.Phase == domain.PhaseReviewPending {
			t.Fatalf("auto work item %s unexpectedly entered ReviewPending: %+v", id, e)
		}
	}
}

func TestOrchestratorAutoModeCancelAndCrashRecovery(t *testing.T) {
	dataDir := t.TempDir()
	repoTmp := t.TempDir()
	bareRepo, err := gitops.EnsureBareRepoWithMain(repoTmp)
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}

	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	pv := preview.NewManager()
	orch := New(st, sandbox.NewLocalDriver(), agent.NewMockAdapter(), pv, dataDir)
	defer orch.Shutdown()

	// Auto mode: blocked item -> human unblock -> finishes directly to Done without ReviewPending.
	blockedItem, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:       "Blocked Flow",
		Description: "Require token [block]",
		RepoURL:     bareRepo,
		Mode:        domain.ModeAuto,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem: %v", err)
	}
	blockedItem = waitForPhase(t, orch, blockedItem.ID, domain.PhaseBlocked)
	if blockedItem.SandboxLease {
		t.Fatal("expected sandbox lease released when Blocked")
	}

	if _, err := orch.Unblock(blockedItem.ID, domain.UnblockRequest{Note: "Use mock token"}); err != nil {
		t.Fatalf("Unblock: %v", err)
	}
	doneAuto := waitForPhase(t, orch, blockedItem.ID, domain.PhaseDone)
	if doneAuto.MergeCount != 1 || doneAuto.PreviewActive {
		t.Fatalf("expected auto item merged to Done without active preview, got %+v", doneAuto)
	}
	assertNeverEnteredReviewPending(t, orch, blockedItem.ID)

	// Gated item canceled at ReviewPending must destroy preview.
	gatedItem, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:       "Cancel Preview Flow",
		Description: "Create preview then cancel",
		RepoURL:     bareRepo,
		Mode:        domain.ModeGated,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem gated: %v", err)
	}
	for {
		it, _ := orch.GetWorkItem(gatedItem.ID)
		if it.SpecPlan != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := orch.ApproveSpec(gatedItem.ID); err != nil {
		t.Fatalf("ApproveSpec: %v", err)
	}
	reviewed := waitForPhase(t, orch, gatedItem.ID, domain.PhaseReviewPending)
	previewURL := reviewed.PreviewURL

	canceled, err := orch.Cancel(gatedItem.ID)
	if err != nil || canceled.Phase != domain.PhaseCanceled || canceled.PreviewActive {
		t.Fatalf("Cancel failed: %+v err=%v", canceled, err)
	}
	if _, err := http.Get(previewURL); err == nil {
		t.Fatal("expected preview URL stopped on Cancel")
	}

	// Simulate crash recovery on persisted Coding item.
	now := time.Now().UTC()
	if err := st.Create(domain.WorkItem{
		ID:           "wi-crashed",
		Title:        "Crashed",
		Description:  "Interrupted",
		RepoURL:      bareRepo,
		TargetBranch: "main",
		WorkBranch:   "ouroboros/wi-crashed",
		Mode:         domain.ModeAuto,
		Phase:        domain.PhaseCoding,
		Source:       domain.WorkItemSource{Kind: domain.SourceKindWeb},
		SandboxLease: true,
		MaxRetries:   2,
		CreatedAt:    now,
		UpdatedAt:    now,
	}); err != nil {
		t.Fatalf("seed crashed item: %v", err)
	}
	if err := orch.RecoverOnStartup(context.Background()); err != nil {
		t.Fatalf("RecoverOnStartup: %v", err)
	}
	recovered, _ := st.Get("wi-crashed")
	if recovered.Phase != domain.PhaseBlocked || recovered.SandboxLease {
		t.Fatalf("expected crashed item recovered to Blocked without lease, got %+v", recovered)
	}
}

func TestOrchestratorHotSwitchAgentAndWorkspaceTree(t *testing.T) {
	dataDir := t.TempDir()
	cfgPath := filepath.Join(t.TempDir(), "ouroboros.json")
	cfg := config.Default()
	cfg.AgentAdapter = "mock"
	if err := config.Save(cfgPath, cfg); err != nil {
		t.Fatalf("config.Save: %v", err)
	}

	bareRepo, err := gitops.EnsureBareRepoWithMain(t.TempDir())
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}
	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), agent.NewMockAdapter(), preview.NewManager(), dataDir)
	orch.SetConfig(cfgPath, cfg)
	defer orch.Shutdown()

	settings, err := orch.UpdateAgentAdapter("pi")
	if err != nil || settings.AgentAdapter != "pi" || orch.AgentName() != "pi" {
		t.Fatalf("UpdateAgentAdapter(pi) failed: %+v err=%v", settings, err)
	}
	persisted, err := config.Load(cfgPath)
	if err != nil || persisted.AgentAdapter != "pi" {
		t.Fatalf("expected persisted pi in config, got %+v err=%v", persisted, err)
	}
	if _, err := orch.UpdateAgentAdapter("invalid-agent"); err == nil {
		t.Fatal("expected invalid agent error")
	}

	_, _ = orch.UpdateAgentAdapter("mock")
	item, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:       "Tree Test",
		Description: "Update landing",
		RepoURL:     bareRepo,
		Mode:        domain.ModeAuto,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem: %v", err)
	}
	_ = waitForPhase(t, orch, item.ID, domain.PhaseDone)
	assertNeverEnteredReviewPending(t, orch, item.ID)

	tree, err := orch.GetFileTree(context.Background(), item.ID)
	if err != nil || len(tree.Nodes) == 0 {
		t.Fatalf("GetFileTree failed: %+v err=%v", tree, err)
	}
	foundChangedIndex := false
	for _, n := range tree.Nodes {
		if n.Path == "index.html" && n.Changed {
			foundChangedIndex = true
		}
	}
	if !foundChangedIndex {
		t.Fatalf("expected changed index.html in tree: %+v", tree.Nodes)
	}

	fileResp, err := orch.ReadFile(item.ID, "index.html")
	if err != nil || !strings.Contains(fileResp.Content, "Tree Test") {
		t.Fatalf("ReadFile failed: %+v err=%v", fileResp, err)
	}
}

func TestOrchestratorPlainLocalDirAutoInitAndMerge(t *testing.T) {
	dataDir := t.TempDir()
	plainDir := filepath.Join(t.TempDir(), "autoproject_demo_1")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatalf("mkdir plainDir: %v", err)
	}

	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), agent.NewMockAdapter(), preview.NewManager(), dataDir)
	defer orch.Shutdown()

	created, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Auto Init Demo",
		Description:  "Build demo page from empty directory",
		RepoURL:      plainDir,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem on plain dir failed: %v", err)
	}

	done := waitForPhase(t, orch, created.ID, domain.PhaseDone)
	if done.MergeCount != 1 || done.MergedSHA == "" {
		t.Fatalf("expected auto item to complete Done automatically, got %+v", done)
	}
	assertNeverEnteredReviewPending(t, orch, created.ID)

	mergedHTML, err := os.ReadFile(filepath.Join(plainDir, "index.html"))
	if err != nil || !strings.Contains(string(mergedHTML), "Auto Init Demo") {
		t.Fatalf("expected merged index.html in original plain dir, got %q err=%v", string(mergedHTML), err)
	}

	if len(done.Steps) < 2 {
		t.Fatalf("expected recorded execution steps, got %+v", done.Steps)
	}
}

type noopTestAdapter struct{}

func (noopTestAdapter) Name() string { return "noop-test" }
func (noopTestAdapter) GenerateSpec(_ context.Context, _ agent.SpecRequest) (agent.SpecResult, error) {
	return agent.SpecResult{Plan: "noop"}, nil
}
func (noopTestAdapter) ExecuteCoding(_ context.Context, _ agent.CodingRequest, emit func(string)) (agent.CodingResult, error) {
	if emit != nil {
		emit("exiting without editing files")
	}
	return agent.CodingResult{Summary: "did nothing", Command: "noop-cli", Output: "exiting without editing files", ExitCode: 0}, nil
}

func TestOrchestratorRejectsNoOpAgentAndSupportsRerunDeleteAndProjects(t *testing.T) {
	dataDir := t.TempDir()
	plainDir := filepath.Join(t.TempDir(), "proj_repo")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatalf("mkdir plainDir: %v", err)
	}

	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), noopTestAdapter{}, preview.NewManager(), dataDir)
	defer orch.Shutdown()

	// Project registry create/list/delete
	proj, err := orch.CreateProject(context.Background(), domain.CreateProjectRequest{
		Name:         "Demo Project",
		RepoURL:      plainDir,
		TargetBranch: "main",
		AutoInitRepo: true,
	})
	if err != nil || len(orch.ListProjects()) != 1 {
		t.Fatalf("CreateProject failed: %+v err=%v", proj, err)
	}

	// No-Op agent must be blocked even when exit=0.
	noopItem, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Silent No-Op Test",
		Description:  "Should block when zero files change",
		RepoURL:      plainDir,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem noop: %v", err)
	}
	blocked := waitForPhase(t, orch, noopItem.ID, domain.PhaseBlocked)
	if !strings.Contains(blocked.BlockedReason, "no file changes") {
		t.Fatalf("expected no file changes reason, got %q", blocked.BlockedReason)
	}

	// Switch to mock, rerun -> queues while noopItem is Blocked; MarkFailed releases partition -> rerun completes Done.
	_, _ = orch.UpdateAgentAdapter("mock")
	rerun, err := orch.RerunWorkItem(context.Background(), noopItem.ID)
	if err != nil {
		t.Fatalf("RerunWorkItem: %v", err)
	}
	if rerun.Phase != domain.PhaseQueued {
		t.Fatalf("expected rerun to wait in Queued while Blocked item holds partition, got %s", rerun.Phase)
	}
	if _, err := orch.MarkFailed(noopItem.ID); err != nil {
		t.Fatalf("MarkFailed noopItem: %v", err)
	}
	done := waitForPhase(t, orch, rerun.ID, domain.PhaseDone)
	if done.MergeCount != 1 {
		t.Fatalf("expected rerun to finish Done, got %+v", done)
	}

	if err := orch.DeleteWorkItem(noopItem.ID); err != nil {
		t.Fatalf("DeleteWorkItem: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "workspaces", noopItem.ID)); !os.IsNotExist(err) {
		t.Fatalf("expected workspace cleaned on delete, err=%v", err)
	}
	if err := orch.DeleteProject(proj.ID); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
}

func TestOrchestratorBlockedUnblockAgentSwitchMarkFailedAndRerun(t *testing.T) {
	dataDir := t.TempDir()
	plainDir := filepath.Join(t.TempDir(), "recovery_repo")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatalf("mkdir plainDir: %v", err)
	}

	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), noopTestAdapter{}, preview.NewManager(), dataDir)
	defer orch.Shutdown()

	// 1. Failing/noop adapter blocks -> Unblock with AgentAdapter="mock" switches active adapter and completes Done.
	item1, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Recover With Agent Switch",
		Description:  "Should block then unblock with mock",
		RepoURL:      plainDir,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem 1: %v", err)
	}
	blocked1 := waitForPhase(t, orch, item1.ID, domain.PhaseBlocked)
	if blocked1.AgentAdapter != "noop-test" || blocked1.BlockedReason == "" {
		t.Fatalf("expected noop-test blocked item with reason, got %+v", blocked1)
	}

	if _, err := orch.Unblock(blocked1.ID, domain.UnblockRequest{Note: "switch to mock", AgentAdapter: "mock"}); err != nil {
		t.Fatalf("Unblock with agent switch failed: %v", err)
	}
	done1 := waitForPhase(t, orch, blocked1.ID, domain.PhaseDone)
	if done1.AgentAdapter != "mock" || done1.MergeCount != 1 {
		t.Fatalf("expected unblocked item switched to mock and merged Done, got %+v", done1)
	}

	// 2. Blocked -> MarkFailed enters terminal Failed with leases released.
	item2, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:       "Mark Failed Item",
		Description: "Require guidance [block]",
		RepoURL:     plainDir,
		Mode:        domain.ModeAuto,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem 2: %v", err)
	}
	_ = waitForPhase(t, orch, item2.ID, domain.PhaseBlocked)
	failed2, err := orch.MarkFailed(item2.ID)
	if err != nil || failed2.Phase != domain.PhaseFailed || failed2.SandboxLease || failed2.PreviewActive {
		t.Fatalf("expected terminal Failed without leases, got %+v err=%v", failed2, err)
	}

	// 3. Rerun from Failed creates a distinct new item (which hits [block] again cleanly, then Unblock -> Done) and Rerun from Done finishes Done.
	rerunFromFailed, err := orch.RerunWorkItem(context.Background(), failed2.ID)
	if err != nil || rerunFromFailed.ID == failed2.ID {
		t.Fatalf("RerunWorkItem from Failed failed: %+v err=%v", rerunFromFailed, err)
	}
	blockedFromRerun := waitForPhase(t, orch, rerunFromFailed.ID, domain.PhaseBlocked)
	if _, err := orch.Unblock(blockedFromRerun.ID, domain.UnblockRequest{Note: "unblocked after rerun", AgentAdapter: "mock"}); err != nil {
		t.Fatalf("Unblock after rerunFromFailed failed: %v", err)
	}
	doneFromFailed := waitForPhase(t, orch, rerunFromFailed.ID, domain.PhaseDone)
	if doneFromFailed.MergeCount != 1 {
		t.Fatalf("expected rerun from Failed to finish Done after unblock, got %+v", doneFromFailed)
	}

	rerunFromDone, err := orch.RerunWorkItem(context.Background(), done1.ID)
	if err != nil || rerunFromDone.ID == done1.ID {
		t.Fatalf("RerunWorkItem from Done failed: %+v err=%v", rerunFromDone, err)
	}
	doneFromDone := waitForPhase(t, orch, rerunFromDone.ID, domain.PhaseDone)
	if doneFromDone.MergeCount != 1 {
		t.Fatalf("expected rerun from Done to finish Done, got %+v", doneFromDone)
	}
}

type selfCommittingTestAdapter struct{}

func (selfCommittingTestAdapter) Name() string { return "self-committing-test" }
func (selfCommittingTestAdapter) GenerateSpec(_ context.Context, _ agent.SpecRequest) (agent.SpecResult, error) {
	return agent.SpecResult{Plan: "self-commit plan"}, nil
}
func (selfCommittingTestAdapter) ExecuteCoding(_ context.Context, req agent.CodingRequest, emit func(string)) (agent.CodingResult, error) {
	if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "index.html"), []byte("<!doctype html><html><body><h1>Self Committed Course App</h1></body></html>\n"), 0o644); err != nil {
		return agent.CodingResult{}, err
	}
	if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "verify.sh"), []byte("#!/usr/bin/env bash\ntest -s index.html\n"), 0o755); err != nil {
		return agent.CodingResult{}, err
	}
	if out, err := exec.Command("git", "-C", req.WorkspaceDir, "add", "-A").CombinedOutput(); err != nil {
		return agent.CodingResult{}, err
	} else {
		_ = out
	}
	if _, err := exec.Command("git", "-C", req.WorkspaceDir, "commit", "-m", "feat: agent committed changes directly").CombinedOutput(); err != nil {
		return agent.CodingResult{}, err
	}
	if emit != nil {
		emit("agent committed changes cleanly in workspace")
	}
	return agent.CodingResult{Summary: "self committed", Command: "self-commit-cli", ExitCode: 0}, nil
}

func TestOrchestratorAgentSelfCommitAdvancesToDoneAndMergesIntoTargetRepo(t *testing.T) {
	dataDir := t.TempDir()
	targetRepo := filepath.Join(t.TempDir(), "target_local_repo")
	if err := os.MkdirAll(targetRepo, 0o755); err != nil {
		t.Fatalf("mkdir targetRepo: %v", err)
	}

	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), selfCommittingTestAdapter{}, preview.NewManager(), dataDir)
	defer orch.Shutdown()

	created, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Self Commit Course App",
		Description:  "Implement and self commit inside workspace",
		RepoURL:      targetRepo,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem: %v", err)
	}

	done := waitForPhase(t, orch, created.ID, domain.PhaseDone)
	if done.MergeCount != 1 || done.MergedSHA == "" {
		t.Fatalf("expected self-committing agent item merged to Done, got %+v", done)
	}
	assertNeverEnteredReviewPending(t, orch, created.ID)

	mergedHTML, err := os.ReadFile(filepath.Join(targetRepo, "index.html"))
	if err != nil || !strings.Contains(string(mergedHTML), "Self Committed Course App") {
		t.Fatalf("expected target local repo updated with merged index.html, got %q err=%v", string(mergedHTML), err)
	}
	if _, err := os.Stat(filepath.Join(targetRepo, "verify.sh")); err != nil {
		t.Fatalf("expected target local repo contains verify.sh, err=%v", err)
	}
}

func TestOrchestratorRelativeDataDirMergesIntoExternalLocalRepo(t *testing.T) {
	targetRepo := filepath.Join(t.TempDir(), "ext_local_repo")
	if err := os.MkdirAll(targetRepo, 0o755); err != nil {
		t.Fatalf("mkdir targetRepo: %v", err)
	}

	workRoot := t.TempDir()
	t.Chdir(workRoot)
	relDataDir := ".ouroboros-data"

	st, err := store.New(relDataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), agent.NewMockAdapter(), preview.NewManager(), relDataDir)
	defer orch.Shutdown()

	created, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Relative DataDir Merge",
		Description:  "Merge into external local repo when dataDir is relative",
		RepoURL:      targetRepo,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem: %v", err)
	}

	done := waitForPhase(t, orch, created.ID, domain.PhaseDone)
	if done.MergeCount != 1 || done.MergedSHA == "" {
		t.Fatalf("expected Done with mergedSha under relative dataDir, got %+v", done)
	}
	body, err := os.ReadFile(filepath.Join(targetRepo, "index.html"))
	if err != nil || !strings.Contains(string(body), "Relative DataDir Merge") {
		t.Fatalf("expected targetRepo updated, got %q err=%v", string(body), err)
	}
}

func TestOrchestratorFollowUpFromCompletedWorkItemBuildsOnMergedCode(t *testing.T) {
	dataDir := t.TempDir()
	targetRepo := filepath.Join(t.TempDir(), "followup_repo")
	if err := os.MkdirAll(targetRepo, 0o755); err != nil {
		t.Fatalf("mkdir targetRepo: %v", err)
	}

	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), agent.NewMockAdapter(), preview.NewManager(), dataDir)
	defer orch.Shutdown()

	if _, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:            "Invalid Parent",
		Description:      "Should fail validation",
		RepoURL:          targetRepo,
		TargetBranch:     "main",
		Mode:             domain.ModeAuto,
		AutoInitRepo:     true,
		ParentWorkItemID: "wi-nonexistent",
	}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation for missing parentWorkItemId, got %v", err)
	}

	if _, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Invalid Item Type",
		Description:  "Should fail itemType validation",
		RepoURL:      targetRepo,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
		ItemType:     domain.ItemType("invalid-type"),
	}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation for invalid itemType, got %v", err)
	}

	baseItem, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Course App V1",
		Description:  "Build course catalog",
		RepoURL:      targetRepo,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem base: %v", err)
	}
	if baseItem.ItemType != domain.ItemTypeFeature {
		t.Fatalf("expected default ItemType=feature, got %q", baseItem.ItemType)
	}
	baseDone := waitForPhase(t, orch, baseItem.ID, domain.PhaseDone)
	if baseDone.MergeCount != 1 || baseDone.MergedSHA == "" {
		t.Fatalf("expected base item Done, got %+v", baseDone)
	}

	// Open an auto bugfix child item on top of completed base item.
	bugfixChild, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:            "Course App V1（Bug 修复）",
		Description:      "Fix pagination crash on mobile viewport",
		RepoURL:          baseDone.RepoURL,
		TargetBranch:     baseDone.TargetBranch,
		Mode:             domain.ModeAuto,
		AutoInitRepo:     true,
		ParentWorkItemID: baseDone.ID,
		ItemType:         domain.ItemTypeBugfix,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem bugfix child: %v", err)
	}
	if bugfixChild.ParentWorkItemID != baseDone.ID || bugfixChild.ItemType != domain.ItemTypeBugfix {
		t.Fatalf("expected parent=%q itemType=bugfix, got parent=%q itemType=%q", baseDone.ID, bugfixChild.ParentWorkItemID, bugfixChild.ItemType)
	}

	bugfixDone := waitForPhase(t, orch, bugfixChild.ID, domain.PhaseDone)
	if bugfixDone.MergeCount != 1 || bugfixDone.MergedSHA == "" || bugfixDone.MergedSHA == baseDone.MergedSHA {
		t.Fatalf("expected bugfix child merged as a new commit, got %+v (base sha=%s)", bugfixDone, baseDone.MergedSHA)
	}
	assertNeverEnteredReviewPending(t, orch, bugfixChild.ID)

	// Open a feature iteration child item on top of the same base item.
	featureChild, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:            "Course App V1（功能迭代）",
		Description:      "Add search bar and mobile table layout",
		RepoURL:          baseDone.RepoURL,
		TargetBranch:     baseDone.TargetBranch,
		Mode:             baseDone.Mode,
		AutoInitRepo:     true,
		ParentWorkItemID: baseDone.ID,
		ItemType:         domain.ItemTypeFeature,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem feature child: %v", err)
	}
	featureDone := waitForPhase(t, orch, featureChild.ID, domain.PhaseDone)
	if featureDone.MergeCount != 1 || featureDone.ItemType != domain.ItemTypeFeature {
		t.Fatalf("expected feature child merged Done, got %+v", featureDone)
	}

	htmlBytes, err := os.ReadFile(filepath.Join(targetRepo, "index.html"))
	if err != nil || !strings.Contains(string(htmlBytes), "Add search bar and mobile table layout") {
		t.Fatalf("expected follow-up changes merged into targetRepo, got %q err=%v", string(htmlBytes), err)
	}
}

type screenshotProducingTestAdapter struct{}

func (screenshotProducingTestAdapter) Name() string { return "screenshot-test" }
func (screenshotProducingTestAdapter) GenerateSpec(_ context.Context, _ agent.SpecRequest) (agent.SpecResult, error) {
	return agent.SpecResult{Plan: "ui with screenshot"}, nil
}
func (screenshotProducingTestAdapter) ExecuteCoding(_ context.Context, req agent.CodingRequest, _ func(string)) (agent.CodingResult, error) {
	if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "index.html"), []byte("<!doctype html><html><head><title>Visual Course App</title></head><body><h1>Course Dashboard</h1></body></html>\n"), 0o644); err != nil {
		return agent.CodingResult{}, err
	}
	shotsDir := filepath.Join(req.WorkspaceDir, "docs", "screenshots")
	if err := os.MkdirAll(shotsDir, 0o755); err != nil {
		return agent.CodingResult{}, err
	}
	// Minimal valid 1x1 PNG binary
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
	if err := os.WriteFile(filepath.Join(shotsDir, "dashboard.png"), pngBytes, 0o644); err != nil {
		return agent.CodingResult{}, err
	}
	return agent.CodingResult{Summary: "created app and runtime screenshot", Command: "shot-cli", ExitCode: 0}, nil
}

func TestOrchestratorDoneArchivesRuntimePreviewAndWorkspaceScreenshots(t *testing.T) {
	dataDir := t.TempDir()
	targetRepo := filepath.Join(t.TempDir(), "visual_app_repo")
	if err := os.MkdirAll(targetRepo, 0o755); err != nil {
		t.Fatalf("mkdir targetRepo: %v", err)
	}

	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), screenshotProducingTestAdapter{}, preview.NewManager(), dataDir)
	defer orch.Shutdown()

	created, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Visual App Delivery",
		Description:  "Create UI and capture feature screenshots",
		RepoURL:      targetRepo,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem: %v", err)
	}

	done := waitForPhase(t, orch, created.ID, domain.PhaseDone)
	if done.PreviewActive || len(done.Artifacts) < 2 {
		t.Fatalf("expected Done without active preview and >=2 archived artifacts, got preview=%v artifacts=%+v", done.PreviewActive, done.Artifacts)
	}

	var hasRuntime, hasWorkspace bool
	for _, art := range done.Artifacts {
		if art.Kind == "runtime_preview" {
			hasRuntime = true
		}
		if art.Kind == "workspace_screenshot" && art.SourcePath == "docs/screenshots/dashboard.png" {
			hasWorkspace = true
		}
		data, ctype, getErr := orch.GetArtifact(done.ID, art.Name)
		if getErr != nil || len(data) == 0 || !strings.HasPrefix(ctype, "image/") {
			t.Fatalf("GetArtifact(%q) failed: len=%d ctype=%q err=%v", art.Name, len(data), ctype, getErr)
		}
	}
	if !hasRuntime || !hasWorkspace {
		t.Fatalf("expected both runtime_preview and workspace_screenshot artifacts, got %+v", done.Artifacts)
	}

	if _, _, err := orch.GetArtifact(done.ID, "../state.json"); !errors.Is(err, gitops.ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for traversal artifact name, got %v", err)
	}

	if err := orch.DeleteWorkItem(done.ID); err != nil {
		t.Fatalf("DeleteWorkItem: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "artifacts", done.ID)); !os.IsNotExist(err) {
		t.Fatalf("expected artifacts directory removed on delete, err=%v", err)
	}
}

type nonWebVerifyAdapter struct{}

func (nonWebVerifyAdapter) Name() string { return "mock" }

func (nonWebVerifyAdapter) GenerateSpec(_ context.Context, req agent.SpecRequest) (agent.SpecResult, error) {
	return agent.SpecResult{Plan: "Non-web bugfix plan for " + req.Title}, nil
}

func (nonWebVerifyAdapter) ExecuteCoding(_ context.Context, req agent.CodingRequest, _ func(string)) (agent.CodingResult, error) {
	if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "fix.txt"), []byte("fixed "+req.Title+"\n"), 0o644); err != nil {
		return agent.CodingResult{}, err
	}
	if err := os.WriteFile(filepath.Join(req.WorkspaceDir, "verify-status.txt"), []byte("PASS\n"), 0o644); err != nil {
		return agent.CodingResult{}, err
	}
	return agent.CodingResult{Summary: "applied non-web fix", Command: "fix-cli", ExitCode: 0}, nil
}

type failingDockerSandboxStub struct{}

func (failingDockerSandboxStub) Name() string { return "docker" }

func (failingDockerSandboxStub) RunCommand(_ context.Context, _ sandbox.RunSpec) (sandbox.RunResult, error) {
	return sandbox.RunResult{ExitCode: -1, Output: "Cannot connect to the Docker daemon"}, sandbox.ErrSandboxUnavailable
}

func (failingDockerSandboxStub) Cleanup(_ context.Context, _ string) error { return nil }

func (failingDockerSandboxStub) ReconcileAll(_ context.Context) (int, error) { return 0, nil }

func TestOrchestratorPartitionedPriorityQueueCancelPromoteAndRestart(t *testing.T) {
	dataDir := t.TempDir()
	bareRepo, err := gitops.EnsureBareRepoWithMain(t.TempDir())
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}

	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), agent.NewMockAdapter(), preview.NewManager(), dataDir)
	cfg := config.Default()
	cfg.MaxConcurrency = 2
	orch.SetConfig("", cfg)

	// 1. Create gated head item -> holds (bareRepo, main) partition active in SpecPending.
	qHead, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Q-Head Gated",
		Description:  "Hold partition lock",
		RepoURL:      bareRepo,
		TargetBranch: "main",
		Mode:         domain.ModeGated,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem head: %v", err)
	}
	waitForPhase(t, orch, qHead.ID, domain.PhaseSpecPending)

	// 2. Create queued items sharing same (bareRepo, main) partition: feature F1, bugfix B1, feature F2.
	f1, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Q-Feature-1",
		Description:  "Feature first",
		RepoURL:      bareRepo,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		ItemType:     domain.ItemTypeFeature,
	})
	if err != nil || f1.Phase != domain.PhaseQueued {
		t.Fatalf("expected f1 Queued, got item=%+v err=%v", f1, err)
	}
	b1, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Q-Bugfix-1",
		Description:  "Bugfix auto priority",
		RepoURL:      bareRepo,
		TargetBranch: "main",
		ItemType:     domain.ItemTypeBugfix,
	})
	if err != nil || b1.Phase != domain.PhaseQueued || b1.Mode != domain.ModeAuto {
		t.Fatalf("expected b1 Queued+auto, got item=%+v err=%v", b1, err)
	}
	f2, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Q-Feature-2",
		Description:  "Promote target",
		RepoURL:      bareRepo,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		ItemType:     domain.ItemTypeFeature,
	})
	if err != nil || f2.Phase != domain.PhaseQueued {
		t.Fatalf("expected f2 Queued, got item=%+v err=%v", f2, err)
	}

	// Verify queue order: B1 (#1, prio=10) ahead of F1 (#2) and F2 (#3).
	gotB1, _ := orch.GetWorkItem(b1.ID)
	gotF1, _ := orch.GetWorkItem(f1.ID)
	if gotB1.QueuePosition != 1 || gotF1.QueuePosition != 2 {
		t.Fatalf("expected B1=#1 and F1=#2, got B1=%d F1=%d", gotB1.QueuePosition, gotF1.QueuePosition)
	}

	// Promote F2 -> F2 becomes #1 ahead of B1.
	promotedF2, err := orch.PrioritizeWorkItem(f2.ID)
	if err != nil || promotedF2.QueuePosition != 1 {
		t.Fatalf("expected promoted F2 at position 1, got %+v err=%v", promotedF2, err)
	}

	// Cancel B1 while still Queued -> zero workspace created and phase=Canceled.
	canceledB1, err := orch.Cancel(b1.ID)
	if err != nil || canceledB1.Phase != domain.PhaseCanceled {
		t.Fatalf("expected canceled B1, got %+v err=%v", canceledB1, err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "workspaces", b1.ID)); !os.IsNotExist(err) {
		t.Fatalf("expected no workspace created for queued-canceled item, err=%v", err)
	}

	// Cross-repo task on a different repo must run in parallel while bareRepo partition is blocked by qHead.
	otherRepo := filepath.Join(t.TempDir(), "other_repo")
	if err := os.MkdirAll(otherRepo, 0o755); err != nil {
		t.Fatalf("mkdir otherRepo: %v", err)
	}
	other, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Cross Repo Parallel",
		Description:  "Runs in parallel with queued bareRepo items",
		RepoURL:      otherRepo,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem otherRepo: %v", err)
	}
	otherDone := waitForPhase(t, orch, other.ID, domain.PhaseDone)
	if otherDone.MergedSHA == "" {
		t.Fatalf("expected cross-repo task to complete while bareRepo is held, got %+v", otherDone)
	}

	// Simulate server restart while F2 and F1 are still persisted in Queued!
	orch.Shutdown()
	stRestart, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New on restart: %v", err)
	}
	orch2 := New(stRestart, sandbox.NewLocalDriver(), agent.NewMockAdapter(), preview.NewManager(), dataDir)
	orch2.SetConfig("", cfg)
	defer orch2.Shutdown()
	if err := orch2.RecoverOnStartup(context.Background()); err != nil {
		t.Fatalf("RecoverOnStartup: %v", err)
	}

	// While qHead is still SpecPending, F2 & F1 must stay Queued after restart.
	postRestartF2, _ := orch2.GetWorkItem(f2.ID)
	if postRestartF2.Phase != domain.PhaseQueued {
		t.Fatalf("expected F2 to remain Queued while qHead holds partition after restart, got %s", postRestartF2.Phase)
	}

	// Release partition by canceling qHead -> promoted F2 runs before F1, both complete Done!
	if _, err := orch2.Cancel(qHead.ID); err != nil {
		t.Fatalf("Cancel head: %v", err)
	}
	doneF2 := waitForPhase(t, orch2, f2.ID, domain.PhaseDone)
	doneF1 := waitForPhase(t, orch2, f1.ID, domain.PhaseDone)
	if doneF2.UpdatedAt.After(doneF1.UpdatedAt) {
		t.Fatalf("expected promoted F2 (%v) to finish before F1 (%v)", doneF2.UpdatedAt, doneF1.UpdatedAt)
	}
}

func TestOrchestratorGlobalMaxConcurrencyAndDynamicIncrease(t *testing.T) {
	dataDir := t.TempDir()
	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), agent.NewMockAdapter(), preview.NewManager(), dataDir)
	defer orch.Shutdown()

	cfg := config.Default()
	cfg.MaxConcurrency = 1
	orch.SetConfig("", cfg)

	repo1 := filepath.Join(t.TempDir(), "repo_one")
	repo2 := filepath.Join(t.TempDir(), "repo_two")
	if err := os.MkdirAll(repo1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo2, 0o755); err != nil {
		t.Fatal(err)
	}

	w1, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Slot Holder",
		Description:  "Holds global concurrency=1 in SpecPending",
		RepoURL:      repo1,
		TargetBranch: "main",
		Mode:         domain.ModeGated,
		AutoInitRepo: true,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem w1: %v", err)
	}
	waitForPhase(t, orch, w1.ID, domain.PhaseSpecPending)

	w2, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Queued By Global Limit",
		Description:  "Waits until maxConcurrency increases to 2",
		RepoURL:      repo2,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
	})
	if err != nil || w2.Phase != domain.PhaseQueued {
		t.Fatalf("expected w2 Queued due to global maxConcurrency=1, got %+v err=%v", w2, err)
	}

	nextConc := 2
	if _, err := orch.UpdateSettings(domain.UpdateSettingsRequest{MaxConcurrency: &nextConc}); err != nil {
		t.Fatalf("UpdateSettings maxConcurrency=2: %v", err)
	}
	waitForPhase(t, orch, w2.ID, domain.PhaseDone)
}

func TestOrchestratorDockerSandboxFailFastBlockedWithoutLocalFallback(t *testing.T) {
	dataDir := t.TempDir()
	repoDir := filepath.Join(t.TempDir(), "docker_failfast_repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, failingDockerSandboxStub{}, agent.NewMockAdapter(), preview.NewManager(), dataDir)
	defer orch.Shutdown()

	maxRetries := 3
	item, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "Docker FailFast Check",
		Description:  "Verify docker sandbox unavailable does not fallback or consume retries",
		RepoURL:      repoDir,
		TargetBranch: "main",
		Mode:         domain.ModeAuto,
		AutoInitRepo: true,
		MaxRetries:   &maxRetries,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem: %v", err)
	}
	blocked := waitForPhase(t, orch, item.ID, domain.PhaseBlocked)
	if blocked.Retries != 0 || !strings.Contains(blocked.BlockedReason, "Fail-Fast") {
		t.Fatalf("expected Fail-Fast Blocked without retry fallback, got retries=%d reason=%q", blocked.Retries, blocked.BlockedReason)
	}
}

func TestOrchestratorRootBugfixDefaultAutoAndDegradedArtifactNote(t *testing.T) {
	dataDir := t.TempDir()
	repoDir := filepath.Join(t.TempDir(), "cli_bugfix_repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := New(st, sandbox.NewLocalDriver(), nonWebVerifyAdapter{}, preview.NewManager(), dataDir)
	defer orch.Shutdown()

	// Root bugfix omits mode -> defaults to ModeAuto, skips ReviewPending, completes Done with degraded runtime_preview note.
	item, err := orch.CreateWorkItem(context.Background(), domain.CreateWorkItemRequest{
		Title:        "CLI Nil Fix",
		Description:  "Fix crash in CLI parser",
		RepoURL:      repoDir,
		TargetBranch: "main",
		AutoInitRepo: true,
		ItemType:     domain.ItemTypeBugfix,
	})
	if err != nil {
		t.Fatalf("CreateWorkItem root bugfix: %v", err)
	}
	if item.Mode != domain.ModeAuto || item.ItemType != domain.ItemTypeBugfix {
		t.Fatalf("expected root bugfix to default to auto mode, got mode=%s type=%s", item.Mode, item.ItemType)
	}
	done := waitForPhase(t, orch, item.ID, domain.PhaseDone)
	if len(done.Artifacts) == 0 || !done.Artifacts[0].Degraded || done.Artifacts[0].Note == "" {
		t.Fatalf("expected degraded artifact with explicit note for non-web repo, got %+v", done.Artifacts)
	}
}
