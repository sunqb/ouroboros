package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ouroboros/backend/internal/agent"
	"github.com/ouroboros/backend/internal/domain"
	"github.com/ouroboros/backend/internal/gitops"
	"github.com/ouroboros/backend/internal/orchestrator"
	"github.com/ouroboros/backend/internal/preview"
	"github.com/ouroboros/backend/internal/sandbox"
	"github.com/ouroboros/backend/internal/store"
)

func TestAPICreateValidationHealthAndSSE(t *testing.T) {
	dataDir := t.TempDir()
	bareRepo, err := gitops.EnsureBareRepoWithMain(t.TempDir())
	if err != nil {
		t.Fatalf("EnsureBareRepoWithMain: %v", err)
	}
	st, err := store.New(dataDir)
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	orch := orchestrator.New(st, sandbox.NewLocalDriver(), agent.NewMockAdapter(), preview.NewManager(), dataDir)
	defer orch.Shutdown()

	srv := NewServer(orch, "")

	// Health check
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 health, got %d", rec.Code)
	}

	// Empty payload -> 400
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/work-items", bytes.NewBufferString(`{"title":"","description":"","repoUrl":"","mode":"gated"}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 validation error, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Valid create -> 201
	payload, _ := json.Marshal(domain.CreateWorkItemRequest{
		Title:       "API Test Item",
		Description: "Add badge",
		RepoURL:     bareRepo,
		Mode:        domain.ModeGated,
	})
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/work-items", bytes.NewReader(payload))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 created, got %d body=%s", rec.Code, rec.Body.String())
	}
	var created domain.WorkItem
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created: %v", err)
	}

	// Missing item -> 404
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/work-items/missing", nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", rec.Code)
	}

	// SSE stream delivers history event.
	ts := httptest.NewServer(srv)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/api/v1/work-items/" + created.ID + "/events")
	if err != nil {
		t.Fatalf("GET events: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	scanner := bufio.NewScanner(resp.Body)
	foundData := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "data: ") {
			foundData = true
			break
		}
	}
	if !foundData {
		t.Fatal("expected at least one SSE data line")
	}

	// Settings GET / PUT
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /settings failed: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewBufferString(`{"agentAdapter":"dsh"}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"dsh"`) {
		t.Fatalf("PUT /settings failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewBufferString(`{"agentAdapter":"bad"}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for bad adapter, got %d", rec.Code)
	}

	// File tree & unsafe path rejection
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/work-items/"+created.ID+"/files", nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /files failed: %d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/work-items/"+created.ID+"/file?path=../secret", nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unsafe file path, got %d body=%s", rec.Code, rec.Body.String())
	}

	// Projects CRUD
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/projects", bytes.NewBufferString(`{"name":"Bare Demo","repoUrl":"`+bareRepo+`","targetBranch":"main"}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /projects failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var proj domain.ProjectRepo
	_ = json.Unmarshal(rec.Body.Bytes(), &proj)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/api/v1/projects", nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Bare Demo") {
		t.Fatalf("GET /projects failed: %d body=%s", rec.Code, rec.Body.String())
	}

	// Rerun & Delete work item
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/work-items/"+created.ID+"/rerun", nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /rerun failed: %d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/work-items/"+created.ID, nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /work-items failed: %d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/projects/"+proj.ID, nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /projects failed: %d body=%s", rec.Code, rec.Body.String())
	}
}
