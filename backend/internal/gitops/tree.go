package gitops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ouroboros/backend/internal/domain"
)

var (
	ErrUnsafePath = errors.New("unsafe workspace path")
)

var ignoredTreeDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".venv":        true,
	"venv":         true,
	"dist":         true,
	"build":        true,
}

func BuildFileTree(ctx context.Context, workspaceDir, targetBranch string, maxNodes int) ([]domain.FileTreeNode, bool, error) {
	if maxNodes <= 0 {
		maxNodes = 500
	}
	info, err := os.Stat(workspaceDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []domain.FileTreeNode{}, false, nil
		}
		return nil, false, err
	}
	if !info.IsDir() {
		return []domain.FileTreeNode{}, false, nil
	}

	changed := collectChangedPaths(ctx, workspaceDir, targetBranch)
	count := 0
	truncated := false
	nodes, err := walkTreeDir(workspaceDir, "", changed, &count, maxNodes, &truncated)
	if err != nil {
		return nil, false, err
	}
	return nodes, truncated, nil
}

func collectChangedPaths(ctx context.Context, workspaceDir, targetBranch string) map[string]bool {
	changed := make(map[string]bool)
	if targetBranch != "" {
		if out, err := runGit(ctx, workspaceDir, "diff", "--name-only", "origin/"+targetBranch+"...HEAD"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				if p := filepath.ToSlash(strings.TrimSpace(line)); p != "" {
					changed[p] = true
				}
			}
		}
	}
	if out, err := runGit(ctx, workspaceDir, "status", "--porcelain"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			if len(line) < 4 {
				continue
			}
			p := filepath.ToSlash(strings.TrimSpace(line[3:]))
			if idx := strings.Index(p, " -> "); idx >= 0 {
				p = strings.TrimSpace(p[idx+4:])
			}
			if p != "" {
				changed[p] = true
			}
		}
	}
	return changed
}

func walkTreeDir(absRoot, relDir string, changed map[string]bool, count *int, maxNodes int, truncated *bool) ([]domain.FileTreeNode, error) {
	fullDir := absRoot
	if relDir != "" {
		fullDir = filepath.Join(absRoot, filepath.FromSlash(relDir))
	}
	entries, err := os.ReadDir(fullDir)
	if err != nil {
		return nil, err
	}

	sort.Slice(entries, func(i, j int) bool {
		di, dj := entries[i].IsDir(), entries[j].IsDir()
		if di != dj {
			return di
		}
		return entries[i].Name() < entries[j].Name()
	})

	var nodes []domain.FileTreeNode
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() && ignoredTreeDirs[name] {
			continue
		}
		if *count >= maxNodes {
			*truncated = true
			break
		}
		*count++

		relPath := name
		if relDir != "" {
			relPath = relDir + "/" + name
		}

		if entry.IsDir() {
			children, err := walkTreeDir(absRoot, relPath, changed, count, maxNodes, truncated)
			if err != nil {
				return nil, err
			}
			dirChanged := false
			for _, c := range children {
				if c.Changed {
					dirChanged = true
					break
				}
			}
			nodes = append(nodes, domain.FileTreeNode{
				Name:     name,
				Path:     relPath,
				IsDir:    true,
				Changed:  dirChanged,
				Children: children,
			})
			continue
		}

		var size int64
		if info, err := entry.Info(); err == nil {
			size = info.Size()
		}
		nodes = append(nodes, domain.FileTreeNode{
			Name:    name,
			Path:    relPath,
			IsDir:   false,
			Size:    size,
			Changed: changed[relPath],
		})
	}
	return nodes, nil
}

func ReadWorkspaceFile(workspaceDir, relPath string, maxBytes int64) (domain.FileContentResponse, error) {
	if maxBytes <= 0 {
		maxBytes = 128 * 1024
	}
	cleanRel := filepath.ToSlash(strings.TrimSpace(relPath))
	if cleanRel == "" || strings.HasPrefix(cleanRel, "/") || filepath.IsAbs(relPath) {
		return domain.FileContentResponse{}, fmt.Errorf("%w: invalid relative path %q", ErrUnsafePath, relPath)
	}
	cleaned := filepath.Clean(filepath.FromSlash(cleanRel))
	slashCleaned := filepath.ToSlash(cleaned)
	if slashCleaned == "." || slashCleaned == ".." || strings.HasPrefix(slashCleaned, "../") {
		return domain.FileContentResponse{}, fmt.Errorf("%w: path escapes workspace", ErrUnsafePath)
	}
	if slashCleaned == ".git" || strings.HasPrefix(slashCleaned, ".git/") {
		return domain.FileContentResponse{}, fmt.Errorf("%w: .git directory is forbidden", ErrUnsafePath)
	}

	absRoot, err := filepath.Abs(workspaceDir)
	if err != nil {
		return domain.FileContentResponse{}, err
	}
	target := filepath.Join(absRoot, cleaned)
	relCheck, err := filepath.Rel(absRoot, target)
	if err != nil || relCheck == ".." || strings.HasPrefix(filepath.ToSlash(relCheck), "../") {
		return domain.FileContentResponse{}, fmt.Errorf("%w: path escapes workspace", ErrUnsafePath)
	}

	if realRoot, rootErr := filepath.EvalSymlinks(absRoot); rootErr == nil {
		if realTarget, tgtErr := filepath.EvalSymlinks(target); tgtErr == nil {
			realRel, relErr := filepath.Rel(realRoot, realTarget)
			if relErr != nil || realRel == ".." || strings.HasPrefix(filepath.ToSlash(realRel), "../") {
				return domain.FileContentResponse{}, fmt.Errorf("%w: symlink escapes workspace", ErrUnsafePath)
			}
		}
	}

	info, err := os.Stat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return domain.FileContentResponse{}, domain.ErrNotFound
		}
		return domain.FileContentResponse{}, err
	}
	if info.IsDir() {
		return domain.FileContentResponse{}, fmt.Errorf("%w: target is a directory", ErrUnsafePath)
	}

	f, err := os.Open(target)
	if err != nil {
		return domain.FileContentResponse{}, err
	}
	defer func() { _ = f.Close() }()

	buf, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return domain.FileContentResponse{}, err
	}
	truncated := int64(len(buf)) > maxBytes
	if truncated {
		buf = buf[:maxBytes]
	}

	return domain.FileContentResponse{
		Path:      slashCleaned,
		Content:   string(buf),
		Size:      info.Size(),
		Truncated: truncated,
	}, nil
}
