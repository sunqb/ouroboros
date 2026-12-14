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

	// Settings hot-switch sandboxDriver + maxConcurrency
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewBufferString(`{"sandboxDriver":"docker","maxConcurrency":3}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"docker"`) || !strings.Contains(rec.Body.String(), `"maxConcurrency":3`) {
		t.Fatalf("PUT /settings sandbox/concurrency failed: code=%d body=%s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings", bytes.NewBufferString(`{"sandboxDriver":"local","maxConcurrency":1}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reset settings failed: %d", rec.Code)
	}

	// Prioritize queued work item via POST /work-items/{id}/prioritize & root bugfix auto default
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/work-items", bytes.NewBufferString(`{"title":"Hold Slot","description":"Hold slot","repoUrl":"`+bareRepo+`","mode":"gated"}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create slot holder failed: %d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/work-items", bytes.NewBufferString(`{"title":"Queued Feature","description":"Wait in queue","repoUrl":"`+bareRepo+`","mode":"auto"}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create queued feature failed: %d body=%s", rec.Code, rec.Body.String())
	}
	var queuedFeat domain.WorkItem
	_ = json.Unmarshal(rec.Body.Bytes(), &queuedFeat)
	if queuedFeat.Phase != domain.PhaseQueued {
		t.Fatalf("expected Queued phase, got %s", queuedFeat.Phase)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/work-items/"+queuedFeat.ID+"/prioritize", nil)
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"queuePosition":1`) {
		t.Fatalf("POST /prioritize failed: code=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/api/v1/work-items", bytes.NewBufferString(`{"title":"Root Bugfix","description":"Root bug","repoUrl":"`+bareRepo+`","itemType":"bugfix"}`))
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"mode":"auto"`) {
		t.Fatalf("expected root bugfix default auto mode: code=%d body=%s", rec.Code, rec.Body.String())
	}
}
