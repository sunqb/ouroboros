package gitops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

var (
	ErrInvalidRepo   = errors.New("invalid git repository")
	ErrSHAMismatch   = errors.New("head sha mismatch")
	ErrMergeConflict = errors.New("merge conflict")
	ErrNoChanges     = errors.New("coding produced no file changes")
)

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var out bytes.Buffer
	var errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return out.String(), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, msg)
	}
	return out.String(), nil
}

func isRemoteRepoURL(repoURL string) bool {
	trimmed := strings.TrimSpace(repoURL)
	return strings.HasPrefix(trimmed, "https://") ||
		strings.HasPrefix(trimmed, "http://") ||
		strings.HasPrefix(trimmed, "ssh://") ||
		strings.HasPrefix(trimmed, "git@") ||
		strings.HasPrefix(trimmed, "file://")
}

func ValidateRepo(ctx context.Context, repoURL string) error {
	return EnsureRepoReady(ctx, repoURL, "", false)
}

func EnsureRepoReady(ctx context.Context, repoURL, targetBranch string, autoInit bool) error {
	trimmed := strings.TrimSpace(repoURL)
	if trimmed == "" {
		return fmt.Errorf("%w: empty repoUrl", ErrInvalidRepo)
	}
	if isRemoteRepoURL(trimmed) {
		return nil
	}
	info, err := os.Stat(trimmed)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%w: local path %q does not exist", ErrInvalidRepo, trimmed)
	}

	branch := strings.TrimSpace(targetBranch)
	if branch == "" {
		branch = "main"
	}

	isRepoRoot := isStandaloneGitRepo(ctx, trimmed)
	if !isRepoRoot {
		if !autoInit {
			return fmt.Errorf("%w: %q is not a git repository (enable autoInitRepo or run git init)", ErrInvalidRepo, trimmed)
		}
		if err := initGitRepo(ctx, trimmed, branch); err != nil {
			return fmt.Errorf("%w: auto init %q failed: %v", ErrInvalidRepo, trimmed, err)
		}
	}

	if _, err := runGit(ctx, trimmed, "rev-parse", "--verify", "HEAD"); err != nil {
		if !autoInit {
			return fmt.Errorf("%w: %q has no commits yet (enable autoInitRepo or create an initial commit)", ErrInvalidRepo, trimmed)
		}
		isBareOut, _ := runGit(ctx, trimmed, "rev-parse", "--is-bare-repository")
		if strings.TrimSpace(isBareOut) == "true" {
			return fmt.Errorf("%w: bare repository %q has no commits yet", ErrInvalidRepo, trimmed)
		}
		if err := ensureLocalGitIdentityIfMissing(ctx, trimmed); err != nil {
			return fmt.Errorf("%w: set git identity in %q: %v", ErrInvalidRepo, trimmed, err)
		}
		if err := ensureSeedFileIfEmpty(trimmed); err != nil {
			return fmt.Errorf("%w: seed empty repo %q: %v", ErrInvalidRepo, trimmed, err)
		}
		if _, err := runGit(ctx, trimmed, "symbolic-ref", "HEAD", "refs/heads/"+branch); err != nil {
			return fmt.Errorf("%w: set HEAD branch %q: %v", ErrInvalidRepo, branch, err)
		}
		if _, err := CommitAll(ctx, trimmed, "chore: initial commit"); err != nil {
			return fmt.Errorf("%w: initial commit in %q: %v", ErrInvalidRepo, trimmed, err)
		}
	}

	if strings.TrimSpace(targetBranch) != "" {
		if _, err := runGit(ctx, trimmed, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
			branchesOut, _ := runGit(ctx, trimmed, "for-each-ref", "--format=%(refname:short)", "refs/heads/")
			avail := strings.Join(strings.Fields(branchesOut), ", ")
			if avail == "" {
				avail = "(none)"
			}
			return fmt.Errorf("%w: target branch %q not found in %q (available: %s)", ErrInvalidRepo, branch, trimmed, avail)
		}
	}
	return nil
}

func isStandaloneGitRepo(ctx context.Context, dir string) bool {
	out, err := runGit(ctx, dir, "rev-parse", "--git-dir")
	if err != nil {
		return false
	}
	gitDir := filepath.ToSlash(filepath.Clean(strings.TrimSpace(out)))
	return gitDir == "." || gitDir == ".git"
}

func initGitRepo(ctx context.Context, dir, branch string) error {
	if _, err := runGit(ctx, dir, "init", "-b", branch); err == nil {
		return nil
	}
	if _, err := runGit(ctx, dir, "init"); err != nil {
		return err
	}
	_, err := runGit(ctx, dir, "symbolic-ref", "HEAD", "refs/heads/"+branch)
	return err
}

func ensureLocalGitIdentityIfMissing(ctx context.Context, dir string) error {
	if nameOut, err := runGit(ctx, dir, "config", "user.name"); err != nil || strings.TrimSpace(nameOut) == "" {
		if _, err := runGit(ctx, dir, "config", "user.name", "Ouroboros Bot"); err != nil {
			return err
		}
	}
	if emailOut, err := runGit(ctx, dir, "config", "user.email"); err != nil || strings.TrimSpace(emailOut) == "" {
		if _, err := runGit(ctx, dir, "config", "user.email", "ouroboros@local.invalid"); err != nil {
			return err
		}
	}
	return nil
}

func ensureSeedFileIfEmpty(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}
		return nil
	}
	return os.WriteFile(filepath.Join(dir, "README.md"), []byte("# "+filepath.Base(dir)+"\n"), 0o644)
}

func isLocalNonBareRepo(ctx context.Context, repoURL string) bool {
	if isRemoteRepoURL(repoURL) {
		return false
	}
	out, err := runGit(ctx, repoURL, "rev-parse", "--is-bare-repository")
	if err != nil {
		return false
	}
	return strings.TrimSpace(out) == "false"
}

func PrepareWorkspace(ctx context.Context, repoURL, targetBranch, workBranch, workspaceDir string) error {
	if _, err := os.Stat(filepath.Join(workspaceDir, ".git")); err == nil {
		if _, err := runGit(ctx, workspaceDir, "fetch", "origin", targetBranch); err != nil {
			return err
		}
		if _, err := runGit(ctx, workspaceDir, "checkout", workBranch); err != nil {
			return err
		}
		return ensureGitIdentity(ctx, workspaceDir)
	}

	if err := os.MkdirAll(filepath.Dir(workspaceDir), 0o755); err != nil {
		return fmt.Errorf("create workspace parent: %w", err)
	}
	if _, err := runGit(ctx, "", "clone", "--branch", targetBranch, repoURL, workspaceDir); err != nil {
		return err
	}
	if err := ensureGitIdentity(ctx, workspaceDir); err != nil {
		return err
	}
	if _, err := runGit(ctx, workspaceDir, "checkout", "-b", workBranch); err != nil {
		return err
	}
	return nil
}

func ensureGitIdentity(ctx context.Context, dir string) error {
	if _, err := runGit(ctx, dir, "config", "user.name", "Ouroboros Bot"); err != nil {
		return err
	}
	if _, err := runGit(ctx, dir, "config", "user.email", "ouroboros@local.invalid"); err != nil {
		return err
	}
	return nil
}

func CommitAllRequireChanges(ctx context.Context, workspaceDir, message string) (string, error) {
	return CommitOrAcceptNewCommits(ctx, workspaceDir, "", "", "", message, false)
}

func CommitOrAcceptNewCommits(ctx context.Context, workspaceDir, beforeSHA, targetBranch, workBranch, message string, allowExistingBranchDiff bool) (string, error) {
	if wb := strings.TrimSpace(workBranch); wb != "" {
		branchOut, err := runGit(ctx, workspaceDir, "rev-parse", "--abbrev-ref", "HEAD")
		if err == nil && strings.TrimSpace(branchOut) != wb {
			if _, coErr := runGit(ctx, workspaceDir, "checkout", "-B", wb); coErr != nil {
				return "", coErr
			}
		}
	}

	if _, err := runGit(ctx, workspaceDir, "add", "-A"); err != nil {
		return "", err
	}
	status, err := runGit(ctx, workspaceDir, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(status) != "" {
		if _, err := runGit(ctx, workspaceDir, "commit", "-m", message); err != nil {
			return "", err
		}
		return HeadSHA(ctx, workspaceDir)
	}

	headSHA, err := HeadSHA(ctx, workspaceDir)
	if err != nil {
		return "", err
	}

	if bsha := strings.TrimSpace(beforeSHA); bsha != "" && headSHA != bsha {
		changed, diffErr := runGit(ctx, workspaceDir, "diff", "--name-only", bsha+"..HEAD")
		if diffErr == nil && strings.TrimSpace(changed) != "" {
			return headSHA, nil
		}
	}

	if allowExistingBranchDiff && strings.TrimSpace(targetBranch) != "" {
		_, _ = runGit(ctx, workspaceDir, "fetch", "origin", targetBranch)
		changed, diffErr := runGit(ctx, workspaceDir, "diff", "--name-only", "origin/"+targetBranch+"...HEAD")
		if diffErr == nil && strings.TrimSpace(changed) != "" {
			return headSHA, nil
		}
	}

	return "", ErrNoChanges
}

func CommitAll(ctx context.Context, workspaceDir, message string) (string, error) {
	if _, err := runGit(ctx, workspaceDir, "add", "-A"); err != nil {
		return "", err
	}
	status, err := runGit(ctx, workspaceDir, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(status) != "" {
		if _, err := runGit(ctx, workspaceDir, "commit", "-m", message); err != nil {
			return "", err
		}
	}
	shaOut, err := runGit(ctx, workspaceDir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(shaOut), nil
}

func HeadSHA(ctx context.Context, workspaceDir string) (string, error) {
	out, err := runGit(ctx, workspaceDir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

func DiffAgainstTarget(ctx context.Context, workspaceDir, targetBranch string) (string, error) {
	if _, err := runGit(ctx, workspaceDir, "fetch", "origin", targetBranch); err != nil {
		return "", err
	}
	return runGit(ctx, workspaceDir, "diff", "origin/"+targetBranch+"...HEAD")
}

func ProtectedMerge(ctx context.Context, repoURL, workspaceDir, targetBranch, workBranch, expectedSHA string) (string, error) {
	if !isRemoteRepoURL(repoURL) {
		if absRepo, err := filepath.Abs(repoURL); err == nil {
			repoURL = absRepo
		}
	}
	head, err := HeadSHA(ctx, workspaceDir)
	if err != nil {
		return "", err
	}
	if head != expectedSHA {
		return "", fmt.Errorf("%w: workspace head %s != expected %s", ErrSHAMismatch, head, expectedSHA)
	}

	if isLocalNonBareRepo(ctx, repoURL) {
		return protectedMergeLocalNonBare(ctx, repoURL, workspaceDir, targetBranch, workBranch, expectedSHA)
	}

	if _, err := runGit(ctx, workspaceDir, "push", "-u", "origin", workBranch); err != nil {
		return "", err
	}

	mergeDir, err := os.MkdirTemp("", "ouroboros-merge-*")
	if err != nil {
		return "", fmt.Errorf("create merge temp dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(mergeDir) }()

	if _, err := runGit(ctx, "", "clone", "--branch", targetBranch, repoURL, mergeDir); err != nil {
		return "", err
	}
	if err := ensureGitIdentity(ctx, mergeDir); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, mergeDir, "fetch", "origin", workBranch); err != nil {
		return "", err
	}
	fetchedSHAOut, err := runGit(ctx, mergeDir, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(fetchedSHAOut) != expectedSHA {
		return "", fmt.Errorf("%w: remote branch sha %s != expected %s", ErrSHAMismatch, strings.TrimSpace(fetchedSHAOut), expectedSHA)
	}

	if _, err := runGit(ctx, mergeDir, "merge", "--no-ff", "FETCH_HEAD", "-m", fmt.Sprintf("Merge %s (%s)", workBranch, expectedSHA[:min(8, len(expectedSHA))])); err != nil {
		_, _ = runGit(ctx, mergeDir, "merge", "--abort")
		return "", fmt.Errorf("%w: %v", ErrMergeConflict, err)
	}
	if _, err := runGit(ctx, mergeDir, "push", "origin", targetBranch); err != nil {
		return "", err
	}
	return expectedSHA, nil
}

func hasRealUncommittedChanges(statusOut string) bool {
	for _, rawLine := range strings.Split(statusOut, "\n") {
		line := strings.TrimRight(rawLine, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if len(line) >= 3 && strings.HasPrefix(line, "?? ") {
			path := strings.TrimSpace(line[3:])
			if path == ".DS_Store" || strings.HasSuffix(path, "/.DS_Store") {
				continue
			}
		}
		return true
	}
	return false
}

func protectedMergeLocalNonBare(ctx context.Context, targetRepoDir, workspaceDir, targetBranch, workBranch, expectedSHA string) (string, error) {
	absWorkspaceDir, err := filepath.Abs(workspaceDir)
	if err != nil {
		return "", fmt.Errorf("resolve workspace absolute path: %w", err)
	}
	statusOut, err := runGit(ctx, targetRepoDir, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if hasRealUncommittedChanges(statusOut) {
		return "", fmt.Errorf("%w: target local repo %q has uncommitted changes", ErrMergeConflict, targetRepoDir)
	}
	if err := ensureLocalGitIdentityIfMissing(ctx, targetRepoDir); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, targetRepoDir, "fetch", absWorkspaceDir, workBranch); err != nil {
		return "", err
	}
	fetchedSHAOut, err := runGit(ctx, targetRepoDir, "rev-parse", "FETCH_HEAD")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(fetchedSHAOut) != expectedSHA {
		return "", fmt.Errorf("%w: workspace branch sha %s != expected %s", ErrSHAMismatch, strings.TrimSpace(fetchedSHAOut), expectedSHA)
	}
	if _, err := runGit(ctx, targetRepoDir, "checkout", targetBranch); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, targetRepoDir, "merge", "--no-ff", "FETCH_HEAD", "-m", fmt.Sprintf("Merge %s (%s)", workBranch, expectedSHA[:min(8, len(expectedSHA))])); err != nil {
		_, _ = runGit(ctx, targetRepoDir, "merge", "--abort")
		return "", fmt.Errorf("%w: %v", ErrMergeConflict, err)
	}
	return expectedSHA, nil
}

func EnsureBareRepoWithMain(baseDir string) (bareRepo string, seedErr error) {
	ctx := context.Background()
	bareRepo = filepath.Join(baseDir, "bare.git")
	if _, err := runGit(ctx, "", "init", "--bare", bareRepo); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, bareRepo, "symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
		return "", err
	}
	seedDir := filepath.Join(baseDir, "seed")
	if _, err := runGit(ctx, "", "clone", bareRepo, seedDir); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, seedDir, "checkout", "-b", "main"); err != nil {
		return "", err
	}
	if err := ensureGitIdentity(ctx, seedDir); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(seedDir, "README.md"), []byte("# Sample App\n"), 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(seedDir, "index.html"), []byte("<!doctype html><html><body><h1>Sample App</h1></body></html>\n"), 0o644); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, seedDir, "add", "-A"); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, seedDir, "commit", "-m", "init"); err != nil {
		return "", err
	}
	if _, err := runGit(ctx, seedDir, "push", "-u", "origin", "main"); err != nil {
		return "", err
	}
	return bareRepo, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
