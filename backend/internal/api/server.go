package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/ouroboros/backend/internal/domain"
	"github.com/ouroboros/backend/internal/gitops"
	"github.com/ouroboros/backend/internal/orchestrator"
)

type Server struct {
	orch   *orchestrator.Orchestrator
	webDir string
	mux    *http.ServeMux
}

func NewServer(orch *orchestrator.Orchestrator, webDir string) *Server {
	s := &Server{
		orch:   orch,
		webDir: webDir,
		mux:    http.NewServeMux(),
	}
	s.routes()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/settings", s.handleGetSettings)
	s.mux.HandleFunc("PUT /api/v1/settings", s.handleUpdateSettings)
	s.mux.HandleFunc("GET /api/v1/projects", s.handleListProjects)
	s.mux.HandleFunc("POST /api/v1/projects", s.handleCreateProject)
	s.mux.HandleFunc("DELETE /api/v1/projects/{id}", s.handleDeleteProject)
	s.mux.HandleFunc("GET /api/v1/work-items", s.handleListWorkItems)
	s.mux.HandleFunc("POST /api/v1/work-items", s.handleCreateWorkItem)
	s.mux.HandleFunc("GET /api/v1/work-items/{id}", s.handleGetWorkItem)
	s.mux.HandleFunc("DELETE /api/v1/work-items/{id}", s.handleDeleteWorkItem)
	s.mux.HandleFunc("POST /api/v1/work-items/{id}/rerun", s.handleRerunWorkItem)
	s.mux.HandleFunc("GET /api/v1/work-items/{id}/events", s.handleStreamEvents)
	s.mux.HandleFunc("GET /api/v1/work-items/{id}/files", s.handleGetFileTree)
	s.mux.HandleFunc("GET /api/v1/work-items/{id}/file", s.handleReadFile)
	s.mux.HandleFunc("POST /api/v1/work-items/{id}/approve-spec", s.handleApproveSpec)
	s.mux.HandleFunc("POST /api/v1/work-items/{id}/approve-review", s.handleApproveReview)
	s.mux.HandleFunc("POST /api/v1/work-items/{id}/request-changes", s.handleRequestChanges)
	s.mux.HandleFunc("POST /api/v1/work-items/{id}/unblock", s.handleUnblock)
	s.mux.HandleFunc("POST /api/v1/work-items/{id}/mark-failed", s.handleMarkFailed)
	s.mux.HandleFunc("POST /api/v1/work-items/{id}/cancel", s.handleCancel)
	s.mux.HandleFunc("POST /api/v1/work-items/{id}/prioritize", s.handlePrioritizeWorkItem)
	s.mux.HandleFunc("GET /api/v1/work-items/{id}/preview-screenshot", s.handlePreviewScreenshot)
	s.mux.HandleFunc("GET /api/v1/work-items/{id}/artifacts/{name}", s.handleGetArtifact)
	s.mux.HandleFunc("/", s.handleStatic)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, domain.HealthResponse{
		Status:        "ok",
		SandboxDriver: s.orch.SandboxName(),
		AgentAdapter:  s.orch.AgentName(),
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.orch.GetSettings())
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var req domain.UpdateSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	settings, err := s.orch.UpdateSettings(req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleGetFileTree(w http.ResponseWriter, r *http.Request) {
	tree, err := s.orch.GetFileTree(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tree)
}

func (s *Server) handleReadFile(w http.ResponseWriter, r *http.Request) {
	filePath := r.URL.Query().Get("path")
	content, err := s.orch.ReadFile(r.PathValue("id"), filePath)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, content)
}

func (s *Server) handleListWorkItems(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"items": s.orch.ListWorkItems(),
	})
}

func (s *Server) handleCreateWorkItem(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateWorkItemRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	item, err := s.orch.CreateWorkItem(r.Context(), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleGetWorkItem(w http.ResponseWriter, r *http.Request) {
	item, err := s.orch.GetWorkItem(r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleDeleteWorkItem(w http.ResponseWriter, r *http.Request) {
	if err := s.orch.DeleteWorkItem(r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleRerunWorkItem(w http.ResponseWriter, r *http.Request) {
	item, err := s.orch.RerunWorkItem(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

func (s *Server) handleListProjects(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"items": s.orch.ListProjects(),
	})
}

func (s *Server) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req domain.CreateProjectRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	proj, err := s.orch.CreateProject(r.Context(), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, proj)
}

func (s *Server) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if err := s.orch.DeleteProject(r.PathValue("id")); err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) handleApproveSpec(w http.ResponseWriter, r *http.Request) {
	item, err := s.orch.ApproveSpec(r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleApproveReview(w http.ResponseWriter, r *http.Request) {
	var req domain.ApproveReviewRequest
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}
	item, err := s.orch.ApproveReview(r.Context(), r.PathValue("id"), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleRequestChanges(w http.ResponseWriter, r *http.Request) {
	var req domain.RequestChangesRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return
	}
	item, err := s.orch.RequestChanges(r.PathValue("id"), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleUnblock(w http.ResponseWriter, r *http.Request) {
	var req domain.UnblockRequest
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON payload")
			return
		}
	}
	item, err := s.orch.Unblock(r.PathValue("id"), req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleMarkFailed(w http.ResponseWriter, r *http.Request) {
	item, err := s.orch.MarkFailed(r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleCancel(w http.ResponseWriter, r *http.Request) {
	item, err := s.orch.Cancel(r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handlePrioritizeWorkItem(w http.ResponseWriter, r *http.Request) {
	item, err := s.orch.PrioritizeWorkItem(r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handlePreviewScreenshot(w http.ResponseWriter, r *http.Request) {
	data, ctype, err := s.orch.PreviewScreenshot(r.PathValue("id"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleGetArtifact(w http.ResponseWriter, r *http.Request) {
	data, ctype, err := s.orch.GetArtifact(r.PathValue("id"), r.PathValue("name"))
	if err != nil {
		writeDomainError(w, err)
		return
	}
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleStreamEvents(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	history, ch, unsub, err := s.orch.SubscribeEvents(id)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	defer unsub()

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	lastSeq := 0
	for _, evt := range history {
		if err := writeSSEEvent(w, evt); err != nil {
			return
		}
		lastSeq = evt.Seq
	}
	flusher.Flush()
	if r.URL.Query().Get("once") == "1" {
		return
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case evt := <-ch:
			if evt.Seq <= lastSeq {
				continue
			}
			lastSeq = evt.Seq
			if err := writeSSEEvent(w, evt); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func writeSSEEvent(w http.ResponseWriter, evt domain.WorkItemEvent) error {
	payload, err := json.Marshal(evt)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "id: %d\nevent: work_item_event\ndata: %s\n\n", evt.Seq, payload)
	return err
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeError(w, http.StatusNotFound, "api route not found")
		return
	}
	if strings.TrimSpace(s.webDir) == "" {
		writeError(w, http.StatusNotFound, "web bundle not configured")
		return
	}
	cleanPath := filepath.Clean(strings.TrimPrefix(r.URL.Path, "/"))
	if cleanPath == "." {
		cleanPath = "index.html"
	}
	fullPath := filepath.Join(s.webDir, cleanPath)
	if info, err := os.Stat(fullPath); err == nil && !info.IsDir() {
		http.ServeFile(w, r, fullPath)
		return
	}
	indexPath := filepath.Join(s.webDir, "index.html")
	if info, err := os.Stat(indexPath); err == nil && !info.IsDir() {
		http.ServeFile(w, r, indexPath)
		return
	}
	writeError(w, http.StatusNotFound, "index.html not found")
}

func writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrValidation), errors.Is(err, gitops.ErrUnsafePath):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, domain.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, domain.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, domain.ErrorResponse{Error: msg})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
