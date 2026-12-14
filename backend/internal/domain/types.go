package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

type Mode string

const (
	ModeGated Mode = "gated"
	ModeAuto  Mode = "auto"
)

type Phase string

const (
	PhaseDraft         Phase = "Draft"
	PhaseQueued        Phase = "Queued"
	PhaseSpecPending   Phase = "SpecPending"
	PhaseSpecApproved  Phase = "SpecApproved"
	PhaseCoding        Phase = "Coding"
	PhaseVerifying     Phase = "Verifying"
	PhaseReviewPending Phase = "ReviewPending"
	PhaseBlocked       Phase = "Blocked"
	PhaseMerging       Phase = "Merging"
	PhaseDone          Phase = "Done"
	PhaseFailed        Phase = "Failed"
	PhaseCanceled      Phase = "Canceled"
)

var AllPhases = []Phase{
	PhaseDraft,
	PhaseQueued,
	PhaseSpecPending,
	PhaseSpecApproved,
	PhaseCoding,
	PhaseVerifying,
	PhaseReviewPending,
	PhaseBlocked,
	PhaseMerging,
	PhaseDone,
	PhaseFailed,
	PhaseCanceled,
}

var SupportedSandboxDrivers = []string{"local", "docker"}

func IsValidSandboxDriver(s string) bool {
	return s == "local" || s == "docker"
}

type SourceKind string

const (
	SourceKindWeb SourceKind = "web"
)

type ItemType string

const (
	ItemTypeFeature ItemType = "feature"
	ItemTypeBugfix  ItemType = "bugfix"
)

type EventKind string

const (
	EventStatus  EventKind = "status"
	EventLog     EventKind = "log"
	EventVerify  EventKind = "verify"
	EventPreview EventKind = "preview"
	EventMerge   EventKind = "merge"
	EventError   EventKind = "error"
)

type WorkItemSource struct {
	Kind        SourceKind `json:"kind"`
	ExternalRef string     `json:"externalRef,omitempty"`
	SnapshotRev string     `json:"snapshotRev,omitempty"`
}

type ExecutionStep struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Phase      Phase      `json:"phase"`
	Command    string     `json:"command"`
	Status     string     `json:"status"`
	ExitCode   int        `json:"exitCode"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	DurationMs int64      `json:"durationMs"`
	Output     string     `json:"output,omitempty"`
}

type WorkItemArtifact struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Title       string    `json:"title"`
	Kind        string    `json:"kind"`
	URL         string    `json:"url"`
	ContentType string    `json:"contentType"`
	SourcePath  string    `json:"sourcePath,omitempty"`
	Size        int64     `json:"size"`
	Degraded    bool      `json:"degraded,omitempty"`
	Note        string    `json:"note,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

type ProjectRepo struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	RepoURL      string    `json:"repoUrl"`
	TargetBranch string    `json:"targetBranch"`
	AutoInitRepo bool      `json:"autoInitRepo"`
	CreatedAt    time.Time `json:"createdAt"`
}

type CreateProjectRequest struct {
	Name         string `json:"name"`
	RepoURL      string `json:"repoUrl"`
	TargetBranch string `json:"targetBranch,omitempty"`
	AutoInitRepo bool   `json:"autoInitRepo"`
}

type WorkItem struct {
	ID                    string             `json:"id"`
	Title                 string             `json:"title"`
	Description           string             `json:"description"`
	RepoURL               string             `json:"repoUrl"`
	TargetBranch          string             `json:"targetBranch"`
	WorkBranch            string             `json:"workBranch"`
	ParentWorkItemID      string             `json:"parentWorkItemId,omitempty"`
	ItemType              ItemType           `json:"itemType"`
	Mode                  Mode               `json:"mode"`
	Phase                 Phase              `json:"phase"`
	AgentAdapter          string             `json:"agentAdapter,omitempty"`
	SandboxDriver         string             `json:"sandboxDriver,omitempty"`
	QueuePriority         int                `json:"queuePriority,omitempty"`
	QueuePosition         int                `json:"queuePosition,omitempty"`
	PreviewCaptureWarning string             `json:"previewCaptureWarning,omitempty"`
	Source                WorkItemSource     `json:"source"`
	SpecPlan              string             `json:"specPlan,omitempty"`
	SpecApproved          bool               `json:"specApproved"`
	SandboxLease          bool               `json:"sandboxLease"`
	PreviewActive         bool               `json:"previewActive"`
	PreviewURL            string             `json:"previewUrl,omitempty"`
	PreviewScreenshotURL  string             `json:"previewScreenshotUrl,omitempty"`
	HeadSHA               string             `json:"headSha,omitempty"`
	VerifiedSHA           string             `json:"verifiedSha,omitempty"`
	ReviewApprovedSHA     string             `json:"reviewApprovedSha,omitempty"`
	MergedSHA             string             `json:"mergedSha,omitempty"`
	MergeCount            int                `json:"mergeCount"`
	Retries               int                `json:"retries"`
	MaxRetries            int                `json:"maxRetries"`
	Diff                  string             `json:"diff,omitempty"`
	VerifyReport          string             `json:"verifyReport,omitempty"`
	BlockedReason         string             `json:"blockedReason,omitempty"`
	ReviewFeedback        string             `json:"reviewFeedback,omitempty"`
	Steps                 []ExecutionStep    `json:"steps,omitempty"`
	Artifacts             []WorkItemArtifact `json:"artifacts,omitempty"`
	CreatedAt             time.Time          `json:"createdAt"`
	UpdatedAt             time.Time          `json:"updatedAt"`
}

type WorkItemEvent struct {
	Seq        int       `json:"seq"`
	WorkItemID string    `json:"workItemId"`
	Timestamp  time.Time `json:"timestamp"`
	Phase      Phase     `json:"phase"`
	Kind       EventKind `json:"kind"`
	Message    string    `json:"message"`
}

type CreateWorkItemRequest struct {
	Title            string          `json:"title"`
	Description      string          `json:"description"`
	RepoURL          string          `json:"repoUrl"`
	TargetBranch     string          `json:"targetBranch,omitempty"`
	Mode             Mode            `json:"mode"`
	AutoInitRepo     bool            `json:"autoInitRepo,omitempty"`
	MaxRetries       *int            `json:"maxRetries,omitempty"`
	Source           *WorkItemSource `json:"source,omitempty"`
	ParentWorkItemID string          `json:"parentWorkItemId,omitempty"`
	ItemType         ItemType        `json:"itemType,omitempty"`
}

type ApproveReviewRequest struct {
	ExpectedSHA string `json:"expectedSha,omitempty"`
}

type RequestChangesRequest struct {
	Feedback string `json:"feedback"`
}

type UnblockRequest struct {
	Note         string `json:"note,omitempty"`
	AgentAdapter string `json:"agentAdapter,omitempty"`
}

type HealthResponse struct {
	Status        string `json:"status"`
	SandboxDriver string `json:"sandboxDriver"`
	AgentAdapter  string `json:"agentAdapter"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}

type SettingsResponse struct {
	AgentAdapter            string   `json:"agentAdapter"`
	SandboxDriver           string   `json:"sandboxDriver"`
	ConfigPath              string   `json:"configPath,omitempty"`
	SupportedAgents         []string `json:"supportedAgents"`
	SupportedSandboxDrivers []string `json:"supportedSandboxDrivers"`
	DockerImage             string   `json:"dockerImage,omitempty"`
	DockerMemory            string   `json:"dockerMemory,omitempty"`
	DockerCPUs              string   `json:"dockerCpus,omitempty"`
	MaxConcurrency          int      `json:"maxConcurrency"`
}

type UpdateSettingsRequest struct {
	AgentAdapter   string `json:"agentAdapter,omitempty"`
	SandboxDriver  string `json:"sandboxDriver,omitempty"`
	DockerImage    string `json:"dockerImage,omitempty"`
	DockerMemory   string `json:"dockerMemory,omitempty"`
	DockerCPUs     string `json:"dockerCpus,omitempty"`
	MaxConcurrency *int   `json:"maxConcurrency,omitempty"`
}

type FileTreeNode struct {
	Name     string         `json:"name"`
	Path     string         `json:"path"`
	IsDir    bool           `json:"isDir"`
	Size     int64          `json:"size,omitempty"`
	Changed  bool           `json:"changed"`
	Children []FileTreeNode `json:"children,omitempty"`
}

type FileTreeResponse struct {
	WorkItemID string         `json:"workItemId"`
	Truncated  bool           `json:"truncated"`
	Nodes      []FileTreeNode `json:"nodes"`
}

type FileContentResponse struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated"`
}

var (
	ErrValidation = errors.New("validation failed")
	ErrNotFound   = errors.New("work item not found")
	ErrConflict   = errors.New("invalid state transition")
)

func IsValidPhase(p Phase) bool {
	for _, candidate := range AllPhases {
		if candidate == p {
			return true
		}
	}
	return false
}

func IsTerminalPhase(p Phase) bool {
	return p == PhaseDone || p == PhaseFailed || p == PhaseCanceled
}

func IsValidMode(m Mode) bool {
	return m == ModeGated || m == ModeAuto
}

func IsValidSourceKind(k SourceKind) bool {
	return k == SourceKindWeb
}

func IsValidItemType(t ItemType) bool {
	return t == ItemTypeFeature || t == ItemTypeBugfix
}

func NormalizeAndValidateCreateRequest(req CreateWorkItemRequest) (CreateWorkItemRequest, error) {
	req.Title = strings.TrimSpace(req.Title)
	req.Description = strings.TrimSpace(req.Description)
	req.RepoURL = strings.TrimSpace(req.RepoURL)
	req.TargetBranch = strings.TrimSpace(req.TargetBranch)
	req.ParentWorkItemID = strings.TrimSpace(req.ParentWorkItemID)
	req.ItemType = ItemType(strings.TrimSpace(string(req.ItemType)))
	if req.ItemType == "" {
		req.ItemType = ItemTypeFeature
	}
	if !IsValidItemType(req.ItemType) {
		return req, fmt.Errorf("%w: itemType must be feature or bugfix", ErrValidation)
	}

	if req.Title == "" {
		return req, fmt.Errorf("%w: title is required", ErrValidation)
	}
	if req.Description == "" {
		return req, fmt.Errorf("%w: description is required", ErrValidation)
	}
	if req.RepoURL == "" {
		return req, fmt.Errorf("%w: repoUrl is required", ErrValidation)
	}
	if req.TargetBranch == "" {
		req.TargetBranch = "main"
	}
	if req.Mode == "" && req.ItemType == ItemTypeBugfix {
		req.Mode = ModeAuto
	}
	if !IsValidMode(req.Mode) {
		return req, fmt.Errorf("%w: mode must be gated or auto", ErrValidation)
	}
	if req.MaxRetries == nil {
		defaultRetries := 2
		req.MaxRetries = &defaultRetries
	} else if *req.MaxRetries < 0 || *req.MaxRetries > 10 {
		return req, fmt.Errorf("%w: maxRetries must be between 0 and 10", ErrValidation)
	}

	if req.Source == nil {
		req.Source = &WorkItemSource{Kind: SourceKindWeb}
	} else {
		if req.Source.Kind == "" {
			req.Source.Kind = SourceKindWeb
		}
		if !IsValidSourceKind(req.Source.Kind) {
			return req, fmt.Errorf("%w: unsupported source.kind %q", ErrValidation, req.Source.Kind)
		}
		req.Source.ExternalRef = strings.TrimSpace(req.Source.ExternalRef)
		req.Source.SnapshotRev = strings.TrimSpace(req.Source.SnapshotRev)
	}

	return req, nil
}
