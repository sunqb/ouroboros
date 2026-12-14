package gitops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareCommitDiffAndProtectedMerge(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	bareRepo, err := EnsureBareRepoWithMain(tmp)
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}

	if err := ValidateRepo(ctx, bareRepo); err != nil {
		t.Fatalf("ValidateRepo valid bare: %v", err)
	}
	if err := ValidateRepo(ctx, filepath.Join(tmp, "missing")); !errors.Is(err, ErrInvalidRepo) {
		t.Fatalf("expected ErrInvalidRepo, got %v", err)
	}

	ws := filepath.Join(tmp, "ws-1")
	if err := PrepareWorkspace(ctx, bareRepo, "main", "ouroboros/wi-1", ws); err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}

	if err := os.WriteFile(filepath.Join(ws, "index.html"), []byte("<!doctype html><html><body><h1>Updated App</h1></body></html>\n"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	sha, err := CommitAll(ctx, ws, "feat: update index")
	if err != nil || len(sha) < 7 {
		t.Fatalf("CommitAll failed: sha=%q err=%v", sha, err)
	}

	diff, err := DiffAgainstTarget(ctx, ws, "main")
	if err != nil || !strings.Contains(diff, "Updated App") {
		t.Fatalf("unexpected diff: %q err=%v", diff, err)
	}

	// Mismatched SHA must be rejected.
	if _, err := ProtectedMerge(ctx, bareRepo, ws, "main", "ouroboros/wi-1", "deadbeef"); !errors.Is(err, ErrSHAMismatch) {
		t.Fatalf("expected ErrSHAMismatch, got %v", err)
	}

	// Matching SHA merges into bare main.
	merged, err := ProtectedMerge(ctx, bareRepo, ws, "main", "ouroboros/wi-1", sha)
	if err != nil || merged != sha {
		t.Fatalf("ProtectedMerge failed: merged=%q err=%v", merged, err)
	}

	// Verify bare main contains the updated file.
	verifyClone := filepath.Join(tmp, "verify")
	if _, err := runGit(ctx, "", "clone", "--branch", "main", bareRepo, verifyClone); err != nil {
		t.Fatalf("clone verify: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(verifyClone, "index.html"))
	if err != nil || !strings.Contains(string(content), "Updated App") {
		t.Fatalf("expected merged content in bare main, got %q err=%v", string(content), err)
	}
}

func TestProtectedMergeDetectsConflict(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	bareRepo, err := EnsureBareRepoWithMain(tmp)
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}

	ws := filepath.Join(tmp, "ws-conflict")
	if err := PrepareWorkspace(ctx, bareRepo, "main", "ouroboros/wi-conflict", ws); err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}

	// Advance main directly with conflicting change on index.html.
	other := filepath.Join(tmp, "other")
	if _, err := runGit(ctx, "", "clone", "--branch", "main", bareRepo, other); err != nil {
		t.Fatalf("clone other: %v", err)
	}
	if err := ensureGitIdentity(ctx, other); err != nil {
		t.Fatalf("identity: %v", err)
	}
	if err := os.WriteFile(filepath.Join(other, "index.html"), []byte("other main change\n"), 0o644); err != nil {
		t.Fatalf("write other: %v", err)
	}
	if _, err := CommitAll(ctx, other, "other main"); err != nil {
		t.Fatalf("commit other: %v", err)
	}
	if _, err := runGit(ctx, other, "push", "origin", "main"); err != nil {
		t.Fatalf("push other: %v", err)
	}

	// Modify same file in task workspace.
	if err := os.WriteFile(filepath.Join(ws, "index.html"), []byte("task change\n"), 0o644); err != nil {
		t.Fatalf("write ws: %v", err)
	}
	sha, err := CommitAll(ctx, ws, "task commit")
	if err != nil {
		t.Fatalf("commit ws: %v", err)
	}

	if _, err := ProtectedMerge(ctx, bareRepo, ws, "main", "ouroboros/wi-conflict", sha); !errors.Is(err, ErrMergeConflict) {
		t.Fatalf("expected ErrMergeConflict, got %v", err)
	}
}

func TestEnsureRepoReadyAutoInitPlainDirAndEmptyGitRepo(t *testing.T) {
	ctx := context.Background()
	plainDir := filepath.Join(t.TempDir(), "plain_demo")
	if err := os.MkdirAll(plainDir, 0o755); err != nil {
		t.Fatalf("mkdir plainDir: %v", err)
	}

	// autoInit=false must reject plain dir.
	if err := EnsureRepoReady(ctx, plainDir, "main", false); !errors.Is(err, ErrInvalidRepo) {
		t.Fatalf("expected ErrInvalidRepo when autoInit=false, got %v", err)
	}

	// autoInit=true initializes git, seeds README.md, and commits main.
	if err := EnsureRepoReady(ctx, plainDir, "main", true); err != nil {
		t.Fatalf("EnsureRepoReady autoInit failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(plainDir, "README.md")); err != nil {
		t.Fatalf("expected seeded README.md: %v", err)
	}

	// Missing targetBranch returns available branches.
	if err := EnsureRepoReady(ctx, plainDir, "develop", true); !errors.Is(err, ErrInvalidRepo) || !strings.Contains(err.Error(), "main") {
		t.Fatalf("expected missing branch error listing main, got %v", err)
	}

	// 0-commit git repo with existing file gets committed cleanly.
	emptyGit := filepath.Join(t.TempDir(), "empty_git")
	if err := os.MkdirAll(emptyGit, 0o755); err != nil {
		t.Fatalf("mkdir emptyGit: %v", err)
	}
	if _, err := runGit(ctx, emptyGit, "init", "-b", "main"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	if err := os.WriteFile(filepath.Join(emptyGit, "hello.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatalf("write hello.txt: %v", err)
	}
	if err := EnsureRepoReady(ctx, emptyGit, "main", true); err != nil {
		t.Fatalf("EnsureRepoReady 0-commit repo failed: %v", err)
	}
}

func TestProtectedMergeIntoLocalNonBareRepo(t *testing.T) {
	ctx := context.Background()
	localRepo := filepath.Join(t.TempDir(), "local_non_bare")
	if err := os.MkdirAll(localRepo, 0o755); err != nil {
		t.Fatalf("mkdir localRepo: %v", err)
	}
	if err := EnsureRepoReady(ctx, localRepo, "main", true); err != nil {
		t.Fatalf("EnsureRepoReady: %v", err)
	}

	ws := filepath.Join(t.TempDir(), "ws-local")
	if err := PrepareWorkspace(ctx, localRepo, "main", "ouroboros/wi-local", ws); err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws, "index.html"), []byte("<h1>Merged Local</h1>\n"), 0o644); err != nil {
		t.Fatalf("write index.html: %v", err)
	}
	sha, err := CommitAll(ctx, ws, "feat: add index")
	if err != nil {
		t.Fatalf("CommitAll: %v", err)
	}

	// Dirty target repo must be rejected safely.
	dirtyFile := filepath.Join(localRepo, "uncommitted.txt")
	if err := os.WriteFile(dirtyFile, []byte("dirty\n"), 0o644); err != nil {
		t.Fatalf("write dirty: %v", err)
	}
	if _, err := ProtectedMerge(ctx, localRepo, ws, "main", "ouroboros/wi-local", sha); !errors.Is(err, ErrMergeConflict) {
		t.Fatalf("expected ErrMergeConflict on dirty local repo, got %v", err)
	}
	_ = os.Remove(dirtyFile)

	// Untracked macOS .DS_Store should not block merge into local non-bare repo.
	if err := os.WriteFile(filepath.Join(localRepo, ".DS_Store"), []byte("finder"), 0o644); err != nil {
		t.Fatalf("write .DS_Store: %v", err)
	}

	// Clean local non-bare repo merges and updates working tree directly.
	merged, err := ProtectedMerge(ctx, localRepo, ws, "main", "ouroboros/wi-local", sha)
	if err != nil || merged != sha {
		t.Fatalf("ProtectedMerge local non-bare failed: merged=%q err=%v", merged, err)
	}
	body, err := os.ReadFile(filepath.Join(localRepo, "index.html"))
	if err != nil || !strings.Contains(string(body), "Merged Local") {
		t.Fatalf("expected local non-bare working tree updated, got %q err=%v", string(body), err)
	}
}

func TestCommitAllRequireChangesRejectsNoOp(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	bareRepo, err := EnsureBareRepoWithMain(tmp)
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}
	ws := filepath.Join(tmp, "ws-noop")
	if err := PrepareWorkspace(ctx, bareRepo, "main", "ouroboros/wi-noop", ws); err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}
	if _, err := CommitAllRequireChanges(ctx, ws, "empty"); !errors.Is(err, ErrNoChanges) {
		t.Fatalf("expected ErrNoChanges when workspace is unchanged, got %v", err)
	}
}

func TestCommitOrAcceptNewCommitsSupportsAgentSelfCommitAndRejectsEmpty(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	bareRepo, err := EnsureBareRepoWithMain(tmp)
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}

	// Scenario A: Agent writes code and self-commits (clean working tree, new HEAD != beforeSHA).
	wsA := filepath.Join(tmp, "ws-self-commit")
	if err := PrepareWorkspace(ctx, bareRepo, "main", "ouroboros/wi-a", wsA); err != nil {
		t.Fatalf("PrepareWorkspace A: %v", err)
	}
	beforeA, err := HeadSHA(ctx, wsA)
	if err != nil {
		t.Fatalf("HeadSHA A: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsA, "app.txt"), []byte("self committed code\n"), 0o644); err != nil {
		t.Fatalf("write app.txt: %v", err)
	}
	selfSHA, err := CommitAll(ctx, wsA, "feat: agent self-commit")
	if err != nil || selfSHA == beforeA {
		t.Fatalf("agent self-commit setup failed: sha=%q before=%q err=%v", selfSHA, beforeA, err)
	}
	gotSHA, err := CommitOrAcceptNewCommits(ctx, wsA, beforeA, "main", "ouroboros/wi-a", "fallback", false)
	if err != nil || gotSHA != selfSHA {
		t.Fatalf("expected self-commit sha %q accepted cleanly, got %q err=%v", selfSHA, gotSHA, err)
	}

	// Scenario B: Empty commit (git commit --allow-empty) produces zero file diff and must be rejected.
	wsB := filepath.Join(tmp, "ws-empty-commit")
	if err := PrepareWorkspace(ctx, bareRepo, "main", "ouroboros/wi-b", wsB); err != nil {
		t.Fatalf("PrepareWorkspace B: %v", err)
	}
	beforeB, _ := HeadSHA(ctx, wsB)
	if _, err := runGit(ctx, wsB, "commit", "--allow-empty", "-m", "empty"); err != nil {
		t.Fatalf("allow-empty commit: %v", err)
	}
	if _, err := CommitOrAcceptNewCommits(ctx, wsB, beforeB, "main", "ouroboros/wi-b", "fallback", false); !errors.Is(err, ErrNoChanges) {
		t.Fatalf("expected ErrNoChanges for allow-empty commit, got %v", err)
	}

	// Scenario C: Unchanged workspace with no commits must return ErrNoChanges.
	if _, err := CommitOrAcceptNewCommits(ctx, wsB, beforeB, "main", "ouroboros/wi-b", "fallback", false); !errors.Is(err, ErrNoChanges) {
		t.Fatalf("expected ErrNoChanges when unchanged, got %v", err)
	}

	// Scenario D: Detached HEAD self-commit realigns back to workBranch.
	wsD := filepath.Join(tmp, "ws-detached")
	if err := PrepareWorkspace(ctx, bareRepo, "main", "ouroboros/wi-d", wsD); err != nil {
		t.Fatalf("PrepareWorkspace D: %v", err)
	}
	beforeD, _ := HeadSHA(ctx, wsD)
	if _, err := runGit(ctx, wsD, "checkout", "--detach"); err != nil {
		t.Fatalf("detach HEAD: %v", err)
	}
	if err := os.WriteFile(filepath.Join(wsD, "detached.txt"), []byte("ok\n"), 0o644); err != nil {
		t.Fatalf("write detached.txt: %v", err)
	}
	detachedSHA, err := CommitAll(ctx, wsD, "feat: detached commit")
	if err != nil {
		t.Fatalf("detached commit: %v", err)
	}
	gotD, err := CommitOrAcceptNewCommits(ctx, wsD, beforeD, "main", "ouroboros/wi-d", "fallback", false)
	if err != nil || gotD != detachedSHA {
		t.Fatalf("expected detached self-commit accepted, got %q err=%v", gotD, err)
	}
	branchNow, err := runGit(ctx, wsD, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || strings.TrimSpace(branchNow) != "ouroboros/wi-d" {
		t.Fatalf("expected HEAD realigned to ouroboros/wi-d, got %q err=%v", branchNow, err)
	}
}

func TestProtectedMergeLocalNonBareWithRelativeWorkspaceDir(t *testing.T) {
	ctx := context.Background()
	targetRepo := filepath.Join(t.TempDir(), "ext_target_repo")
	if err := os.MkdirAll(targetRepo, 0o755); err != nil {
		t.Fatalf("mkdir targetRepo: %v", err)
	}
	if err := EnsureRepoReady(ctx, targetRepo, "main", true); err != nil {
		t.Fatalf("EnsureRepoReady: %v", err)
	}

	workRoot := t.TempDir()
	t.Chdir(workRoot)
	relWs := filepath.Join(".ouroboros-data", "workspaces", "wi-rel")
	if err := PrepareWorkspace(ctx, targetRepo, "main", "ouroboros/wi-rel", relWs); err != nil {
		t.Fatalf("PrepareWorkspace relWs: %v", err)
	}
	if err := os.WriteFile(filepath.Join(relWs, "app.html"), []byte("<h1>Relative Workspace Merged</h1>\n"), 0o644); err != nil {
		t.Fatalf("write app.html: %v", err)
	}
	sha, err := CommitAll(ctx, relWs, "feat: add app.html")
	if err != nil {
		t.Fatalf("CommitAll relWs: %v", err)
	}

	merged, err := ProtectedMerge(ctx, targetRepo, relWs, "main", "ouroboros/wi-rel", sha)
	if err != nil || merged != sha {
		t.Fatalf("ProtectedMerge with relative workspaceDir failed: merged=%q err=%v", merged, err)
	}
	body, err := os.ReadFile(filepath.Join(targetRepo, "app.html"))
	if err != nil || !strings.Contains(string(body), "Relative Workspace Merged") {
		t.Fatalf("expected targetRepo updated from relative workspace, got %q err=%v", string(body), err)
	}
}
