package gitops

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ouroboros/backend/internal/domain"
)

func TestBuildFileTreeAndReadWorkspaceFileSafety(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	bareRepo, err := EnsureBareRepoWithMain(tmp)
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}

	ws := filepath.Join(tmp, "ws-tree")
	if err := PrepareWorkspace(ctx, bareRepo, "main", "ouroboros/wi-tree", ws); err != nil {
		t.Fatalf("PrepareWorkspace: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(ws, "src"), 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws, "src", "app.ts"), []byte("export const ready = true;\n"), 0o644); err != nil {
		t.Fatalf("write src/app.ts: %v", err)
	}
	if _, err := CommitAll(ctx, ws, "add src/app.ts"); err != nil {
		t.Fatalf("CommitAll: %v", err)
	}

	nodes, truncated, err := BuildFileTree(ctx, ws, "main", 500)
	if err != nil || truncated {
		t.Fatalf("BuildFileTree failed: truncated=%v err=%v", truncated, err)
	}

	var foundSrc, foundIndex bool
	for _, n := range nodes {
		if n.Name == ".git" {
			t.Fatal(".git directory must be excluded from file tree")
		}
		if n.Path == "src" && n.IsDir && n.Changed {
			foundSrc = true
			if len(n.Children) != 1 || n.Children[0].Path != "src/app.ts" || !n.Children[0].Changed {
				t.Fatalf("unexpected src children: %+v", n.Children)
			}
		}
		if n.Path == "index.html" && !n.IsDir && !n.Changed {
			foundIndex = true
		}
	}
	if !foundSrc || !foundIndex {
		t.Fatalf("expected changed src/ and unchanged index.html, got %+v", nodes)
	}

	fileResp, err := ReadWorkspaceFile(ws, "src/app.ts", 1024)
	if err != nil || !strings.Contains(fileResp.Content, "export const ready = true;") {
		t.Fatalf("ReadWorkspaceFile failed: %+v err=%v", fileResp, err)
	}

	for _, unsafe := range []string{"../secret", "/etc/passwd", ".git/config", "src"} {
		if _, err := ReadWorkspaceFile(ws, unsafe, 1024); !errors.Is(err, ErrUnsafePath) {
			t.Fatalf("expected ErrUnsafePath for %q, got %v", unsafe, err)
		}
	}
	if _, err := ReadWorkspaceFile(ws, "missing.txt", 1024); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}
}
