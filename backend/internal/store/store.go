package store

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/ouroboros/backend/internal/domain"
)

type persistedState struct {
	Items    map[string]domain.WorkItem        `json:"items"`
	Events   map[string][]domain.WorkItemEvent `json:"events"`
	Projects map[string]domain.ProjectRepo     `json:"projects,omitempty"`
}

type Store struct {
	mu       sync.RWMutex
	filePath string
	state    persistedState
}

func New(dataDir string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	s := &Store{
		filePath: filepath.Join(dataDir, "state.json"),
		state: persistedState{
			Items:    make(map[string]domain.WorkItem),
			Events:   make(map[string][]domain.WorkItemEvent),
			Projects: make(map[string]domain.ProjectRepo),
		},
	}
	if err := s.load(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) load() error {
	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read store file: %w", err)
	}
	if len(raw) == 0 {
		return nil
	}
	var loaded persistedState
	if err := json.Unmarshal(raw, &loaded); err != nil {
		return fmt.Errorf("decode store file: %w", err)
	}
	if loaded.Items == nil {
		loaded.Items = make(map[string]domain.WorkItem)
	}
	for id, item := range loaded.Items {
		if item.ItemType == "" {
			item.ItemType = domain.ItemTypeFeature
			loaded.Items[id] = item
		}
	}
	if loaded.Events == nil {
		loaded.Events = make(map[string][]domain.WorkItemEvent)
	}
	if loaded.Projects == nil {
		loaded.Projects = make(map[string]domain.ProjectRepo)
	}
	s.state = loaded
	return nil
}

func (s *Store) persistLocked() error {
	payload, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode store state: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.filePath), "state-*.json.tmp")
	if err != nil {
		return fmt.Errorf("create temp store file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp store file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp store file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp store file: %w", err)
	}
	if err := os.Rename(tmpPath, s.filePath); err != nil {
		return fmt.Errorf("rename store file: %w", err)
	}
	cleanup = false
	return nil
}

func (s *Store) Create(item domain.WorkItem) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.state.Items[item.ID]; exists {
		return fmt.Errorf("%w: duplicate work item id %q", domain.ErrConflict, item.ID)
	}
	s.state.Items[item.ID] = item
	if _, ok := s.state.Events[item.ID]; !ok {
		s.state.Events[item.ID] = nil
	}
	return s.persistLocked()
}

func (s *Store) Get(id string) (domain.WorkItem, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.state.Items[id]
	if !ok {
		return domain.WorkItem{}, domain.ErrNotFound
	}
	return item, nil
}

func (s *Store) List() []domain.WorkItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.WorkItem, 0, len(s.state.Items))
	for _, item := range s.state.Items {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

func (s *Store) Update(id string, fn func(*domain.WorkItem) error) (domain.WorkItem, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.state.Items[id]
	if !ok {
		return domain.WorkItem{}, domain.ErrNotFound
	}
	if err := fn(&item); err != nil {
		return domain.WorkItem{}, err
	}
	item.UpdatedAt = time.Now().UTC()
	s.state.Items[id] = item
	if err := s.persistLocked(); err != nil {
		return domain.WorkItem{}, err
	}
	return item, nil
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Items[id]; !ok {
		return domain.ErrNotFound
	}
	delete(s.state.Items, id)
	delete(s.state.Events, id)
	return s.persistLocked()
}

func (s *Store) AppendEvent(workItemID string, phase domain.Phase, kind domain.EventKind, message string) (domain.WorkItemEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Items[workItemID]; !ok {
		return domain.WorkItemEvent{}, domain.ErrNotFound
	}
	existing := s.state.Events[workItemID]
	evt := domain.WorkItemEvent{
		Seq:        len(existing) + 1,
		WorkItemID: workItemID,
		Timestamp:  time.Now().UTC(),
		Phase:      phase,
		Kind:       kind,
		Message:    message,
	}
	s.state.Events[workItemID] = append(existing, evt)
	if err := s.persistLocked(); err != nil {
		return domain.WorkItemEvent{}, err
	}
	return evt, nil
}

func (s *Store) ListEvents(workItemID string) ([]domain.WorkItemEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.state.Items[workItemID]; !ok {
		return nil, domain.ErrNotFound
	}
	src := s.state.Events[workItemID]
	out := make([]domain.WorkItemEvent, len(src))
	copy(out, src)
	return out, nil
}

func (s *Store) ListProjects() []domain.ProjectRepo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]domain.ProjectRepo, 0, len(s.state.Projects))
	for _, p := range s.state.Projects {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

func (s *Store) CreateProject(p domain.ProjectRepo) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.state.Projects[p.ID]; exists {
		return fmt.Errorf("%w: duplicate project id %q", domain.ErrConflict, p.ID)
	}
	s.state.Projects[p.ID] = p
	return s.persistLocked()
}

func (s *Store) DeleteProject(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Projects[id]; !ok {
		return domain.ErrNotFound
	}
	delete(s.state.Projects, id)
	return s.persistLocked()
}
