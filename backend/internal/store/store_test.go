package store

import (
	"errors"
	"testing"
	"time"

	"github.com/ouroboros/backend/internal/domain"
)

func TestStoreCRUDAndPersistenceAcrossReload(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New store failed: %v", err)
	}

	now := time.Now().UTC()
	item := domain.WorkItem{
		ID:           "wi-1",
		Title:        "Add health endpoint",
		Description:  "Expose /health",
		RepoURL:      "/tmp/repo",
		TargetBranch: "main",
		WorkBranch:   "ouroboros/wi-1",
		Mode:         domain.ModeGated,
		Phase:        domain.PhaseSpecPending,
		Source:       domain.WorkItemSource{Kind: domain.SourceKindWeb},
		MaxRetries:   2,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.Create(item); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := s.AppendEvent("wi-1", domain.PhaseSpecPending, domain.EventStatus, "created"); err != nil {
		t.Fatalf("AppendEvent failed: %v", err)
	}
	if _, err := s.Update("wi-1", func(wi *domain.WorkItem) error {
		wi.SpecApproved = true
		wi.Phase = domain.PhaseSpecApproved
		return nil
	}); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	// Reload from disk and assert state & events survived.
	reloaded, err := New(dir)
	if err != nil {
		t.Fatalf("Reload store failed: %v", err)
	}
	got, err := reloaded.Get("wi-1")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !got.SpecApproved || got.Phase != domain.PhaseSpecApproved {
		t.Fatalf("unexpected reloaded item: %+v", got)
	}
	evts, err := reloaded.ListEvents("wi-1")
	if err != nil || len(evts) != 1 || evts[0].Seq != 1 {
		t.Fatalf("unexpected reloaded events: %+v err=%v", evts, err)
	}
	if _, err := reloaded.Get("missing"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	proj := domain.ProjectRepo{
		ID:           "proj-1",
		Name:         "Demo Project",
		RepoURL:      "/tmp/demo",
		TargetBranch: "main",
		AutoInitRepo: true,
		CreatedAt:    now,
	}
	if err := reloaded.CreateProject(proj); err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if len(reloaded.ListProjects()) != 1 {
		t.Fatalf("expected 1 project, got %d", len(reloaded.ListProjects()))
	}
	if err := reloaded.DeleteProject("proj-1"); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if err := reloaded.Delete("wi-1"); err != nil {
		t.Fatalf("Delete work item: %v", err)
	}
	if _, err := reloaded.Get("wi-1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}
