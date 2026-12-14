package workflow

import (
	"fmt"

	"github.com/ouroboros/backend/internal/domain"
)

// State mirrors the variables modeled in specs/TaskLifecycle.tla.
type State struct {
	Mode              domain.Mode
	Phase             domain.Phase
	SpecApproved      bool
	SandboxLease      bool
	PreviewActive     bool
	HeadSHA           string
	VerifiedSHA       string
	ReviewApprovedSHA string
	Retries           int
	MaxRetries        int
	MergeCount        int
	MergedSHA         string
}

func FromWorkItem(item domain.WorkItem) State {
	return State{
		Mode:              item.Mode,
		Phase:             item.Phase,
		SpecApproved:      item.SpecApproved,
		SandboxLease:      item.SandboxLease,
		PreviewActive:     item.PreviewActive,
		HeadSHA:           item.HeadSHA,
		VerifiedSHA:       item.VerifiedSHA,
		ReviewApprovedSHA: item.ReviewApprovedSHA,
		Retries:           item.Retries,
		MaxRetries:        item.MaxRetries,
		MergeCount:        item.MergeCount,
		MergedSHA:         item.MergedSHA,
	}
}

func ApplyToWorkItem(item *domain.WorkItem, s State) {
	item.Mode = s.Mode
	item.Phase = s.Phase
	item.SpecApproved = s.SpecApproved
	item.SandboxLease = s.SandboxLease
	item.PreviewActive = s.PreviewActive
	item.HeadSHA = s.HeadSHA
	item.VerifiedSHA = s.VerifiedSHA
	item.ReviewApprovedSHA = s.ReviewApprovedSHA
	item.Retries = s.Retries
	item.MaxRetries = s.MaxRetries
	item.MergeCount = s.MergeCount
	item.MergedSHA = s.MergedSHA
}

func NewDraft(mode domain.Mode, maxRetries int) (State, error) {
	s := State{
		Mode:       mode,
		Phase:      domain.PhaseDraft,
		MaxRetries: maxRetries,
	}
	if err := CheckInvariants(s); err != nil {
		return State{}, err
	}
	return s, nil
}

func transitionError(action string, s State, reason string) error {
	return fmt.Errorf("%w: cannot %s from phase %s (%s)", domain.ErrConflict, action, s.Phase, reason)
}

func commitAndCheck(next State) (State, error) {
	if err := CheckInvariants(next); err != nil {
		return State{}, fmt.Errorf("%w: invariant violated: %v", domain.ErrConflict, err)
	}
	return next, nil
}

// Enqueue maps Enqueue in specs/TaskLifecycle.tla.
func Enqueue(s State) (State, error) {
	if s.Phase != domain.PhaseDraft {
		return State{}, transitionError("enqueue", s, "expected Draft")
	}
	s.Phase = domain.PhaseQueued
	return commitAndCheck(s)
}

// Dequeue maps DequeueGated / DequeueAuto in specs/TaskLifecycle.tla.
func Dequeue(s State) (State, error) {
	if s.Phase != domain.PhaseQueued {
		return State{}, transitionError("dequeue", s, "expected Queued")
	}
	switch s.Mode {
	case domain.ModeGated:
		s.Phase = domain.PhaseSpecPending
	case domain.ModeAuto:
		s.Phase = domain.PhaseCoding
		s.SandboxLease = true
	default:
		return State{}, transitionError("dequeue", s, "invalid mode")
	}
	return commitAndCheck(s)
}

// Start preserves one-shot Draft -> Active transition by chaining Enqueue and Dequeue.
func Start(s State) (State, error) {
	queued, err := Enqueue(s)
	if err != nil {
		return State{}, err
	}
	return Dequeue(queued)
}

// ApproveSpec maps ApproveSpec in specs/TaskLifecycle.tla.
func ApproveSpec(s State) (State, error) {
	if s.Phase != domain.PhaseSpecPending {
		return State{}, transitionError("approve-spec", s, "expected SpecPending")
	}
	s.Phase = domain.PhaseSpecApproved
	s.SpecApproved = true
	return commitAndCheck(s)
}

// StartCoding maps StartCoding in specs/TaskLifecycle.tla.
func StartCoding(s State) (State, error) {
	if s.Phase != domain.PhaseSpecApproved {
		return State{}, transitionError("start-coding", s, "expected SpecApproved")
	}
	s.Phase = domain.PhaseCoding
	s.SandboxLease = true
	return commitAndCheck(s)
}

// FinishCoding maps FinishCoding in specs/TaskLifecycle.tla.
func FinishCoding(s State, newHeadSHA string) (State, error) {
	if s.Phase != domain.PhaseCoding || !s.SandboxLease {
		return State{}, transitionError("finish-coding", s, "expected Coding with active sandbox lease")
	}
	if newHeadSHA == "" {
		return State{}, fmt.Errorf("%w: headSha cannot be empty", domain.ErrValidation)
	}
	s.HeadSHA = newHeadSHA
	s.SandboxLease = false
	s.ReviewApprovedSHA = ""
	s.Phase = domain.PhaseVerifying
	return commitAndCheck(s)
}

// CodingBlocked maps CodingBlocked in specs/TaskLifecycle.tla.
func CodingBlocked(s State) (State, error) {
	if s.Phase != domain.PhaseCoding {
		return State{}, transitionError("coding-blocked", s, "expected Coding")
	}
	s.SandboxLease = false
	s.Phase = domain.PhaseBlocked
	return commitAndCheck(s)
}

// VerifyPass maps VerifyPassGated and VerifyPassAuto in specs/TaskLifecycle.tla.
func VerifyPass(s State) (State, error) {
	if s.Phase != domain.PhaseVerifying || s.HeadSHA == "" {
		return State{}, transitionError("verify-pass", s, "expected Verifying with non-empty headSha")
	}
	s.VerifiedSHA = s.HeadSHA
	switch s.Mode {
	case domain.ModeGated:
		s.PreviewActive = true
		s.Phase = domain.PhaseReviewPending
	case domain.ModeAuto:
		s.ReviewApprovedSHA = s.HeadSHA
		s.PreviewActive = false
		s.Phase = domain.PhaseMerging
	default:
		return State{}, transitionError("verify-pass", s, "invalid mode")
	}
	return commitAndCheck(s)
}

// VerifyFail maps VerifyFailRetry and VerifyFailExhausted in specs/TaskLifecycle.tla.
func VerifyFail(s State) (State, error) {
	if s.Phase != domain.PhaseVerifying {
		return State{}, transitionError("verify-fail", s, "expected Verifying")
	}
	s.PreviewActive = false
	if s.Retries < s.MaxRetries {
		s.Retries++
		s.SandboxLease = true
		s.Phase = domain.PhaseCoding
	} else {
		s.Phase = domain.PhaseBlocked
	}
	return commitAndCheck(s)
}

// VerifySandboxBlocked maps VerifySandboxBlocked in specs/TaskLifecycle.tla.
func VerifySandboxBlocked(s State) (State, error) {
	if s.Phase != domain.PhaseVerifying {
		return State{}, transitionError("verify-sandbox-blocked", s, "expected Verifying")
	}
	s.SandboxLease = false
	s.PreviewActive = false
	s.Phase = domain.PhaseBlocked
	return commitAndCheck(s)
}

// HumanUnblockRetry maps HumanUnblockRetry in specs/TaskLifecycle.tla.
func HumanUnblockRetry(s State) (State, error) {
	if s.Phase != domain.PhaseBlocked {
		return State{}, transitionError("unblock", s, "expected Blocked")
	}
	if s.Mode == domain.ModeGated && !s.SpecApproved {
		return State{}, transitionError("unblock", s, "gated mode requires spec approval")
	}
	s.Retries = 0
	s.SandboxLease = true
	s.PreviewActive = false
	s.Phase = domain.PhaseCoding
	return commitAndCheck(s)
}

// HumanRequestChanges maps HumanRequestChanges in specs/TaskLifecycle.tla.
func HumanRequestChanges(s State) (State, error) {
	if s.Phase != domain.PhaseReviewPending {
		return State{}, transitionError("request-changes", s, "expected ReviewPending")
	}
	s.PreviewActive = false
	s.ReviewApprovedSHA = ""
	s.Retries = 0
	s.SandboxLease = true
	s.Phase = domain.PhaseCoding
	return commitAndCheck(s)
}

// HumanApproveReview maps HumanApproveReview in specs/TaskLifecycle.tla.
func HumanApproveReview(s State, expectedSHA string) (State, error) {
	if s.Phase == domain.PhaseDone && s.MergeCount == 1 {
		if expectedSHA != "" && expectedSHA != s.MergedSHA {
			return State{}, transitionError("approve-review", s, "already merged different SHA")
		}
		return s, nil
	}
	if s.Phase != domain.PhaseReviewPending || !s.PreviewActive || s.HeadSHA == "" || s.VerifiedSHA != s.HeadSHA {
		return State{}, transitionError("approve-review", s, "requires ReviewPending with active preview matching verified headSha")
	}
	if expectedSHA != "" && expectedSHA != s.VerifiedSHA {
		return State{}, transitionError("approve-review", s, "expectedSha does not match verifiedSha")
	}
	s.ReviewApprovedSHA = s.VerifiedSHA
	s.Phase = domain.PhaseMerging
	return commitAndCheck(s)
}

// MergeCommit maps MergeCommit and MergeIdempotentReplay in specs/TaskLifecycle.tla.
func MergeCommit(s State) (State, error) {
	if s.Phase == domain.PhaseDone && s.MergeCount == 1 {
		return s, nil
	}
	if s.Phase != domain.PhaseMerging || s.MergeCount != 0 {
		return State{}, transitionError("merge-commit", s, "expected Merging with mergeCount=0")
	}
	if s.HeadSHA == "" || s.VerifiedSHA != s.HeadSHA || s.ReviewApprovedSHA != s.VerifiedSHA {
		return State{}, transitionError("merge-commit", s, "SHA verification failed")
	}
	s.MergeCount = 1
	s.MergedSHA = s.HeadSHA
	s.PreviewActive = false
	s.SandboxLease = false
	s.Phase = domain.PhaseDone
	return commitAndCheck(s)
}

// MergeConflictOrFail maps MergeConflictOrFail in specs/TaskLifecycle.tla.
func MergeConflictOrFail(s State) (State, error) {
	if s.Phase != domain.PhaseMerging || s.MergeCount != 0 {
		return State{}, transitionError("merge-conflict", s, "expected Merging with mergeCount=0")
	}
	s.PreviewActive = false
	s.ReviewApprovedSHA = ""
	s.Phase = domain.PhaseBlocked
	return commitAndCheck(s)
}

// CrashRecover maps CrashRecover in specs/TaskLifecycle.tla.
func CrashRecover(s State) (State, error) {
	if s.Phase != domain.PhaseCoding && s.Phase != domain.PhaseVerifying {
		return State{}, transitionError("crash-recover", s, "expected Coding or Verifying")
	}
	s.SandboxLease = false
	s.PreviewActive = false
	s.Phase = domain.PhaseBlocked
	return commitAndCheck(s)
}

// Cancel maps Cancel in specs/TaskLifecycle.tla.
func Cancel(s State) (State, error) {
	if domain.IsTerminalPhase(s.Phase) {
		return State{}, transitionError("cancel", s, "already terminal")
	}
	s.SandboxLease = false
	s.PreviewActive = false
	s.ReviewApprovedSHA = ""
	s.Phase = domain.PhaseCanceled
	return commitAndCheck(s)
}

// MarkFailed maps MarkFailed in specs/TaskLifecycle.tla.
func MarkFailed(s State) (State, error) {
	if s.Phase != domain.PhaseBlocked {
		return State{}, transitionError("mark-failed", s, "expected Blocked")
	}
	s.SandboxLease = false
	s.PreviewActive = false
	s.ReviewApprovedSHA = ""
	s.Phase = domain.PhaseFailed
	return commitAndCheck(s)
}

// CheckInvariants enforces every safety invariant defined in specs/TaskLifecycle.tla.
func CheckInvariants(s State) error {
	if !domain.IsValidMode(s.Mode) {
		return fmt.Errorf("TypeOK: invalid mode %q", s.Mode)
	}
	if !domain.IsValidPhase(s.Phase) {
		return fmt.Errorf("TypeOK: invalid phase %q", s.Phase)
	}
	if s.MaxRetries < 0 || s.Retries < 0 || s.Retries > s.MaxRetries {
		return fmt.Errorf("TypeOK: retries %d out of range [0..%d]", s.Retries, s.MaxRetries)
	}
	if s.MergeCount != 0 && s.MergeCount != 1 {
		return fmt.Errorf("TypeOK: invalid mergeCount %d", s.MergeCount)
	}

	if s.Mode == domain.ModeGated {
		switch s.Phase {
		case domain.PhaseCoding, domain.PhaseVerifying, domain.PhaseReviewPending, domain.PhaseMerging, domain.PhaseDone:
			if !s.SpecApproved {
				return fmt.Errorf("GatedRequiresSpecApproval: phase %s without spec approval", s.Phase)
			}
		}
	}

	if s.Phase == domain.PhaseMerging || s.Phase == domain.PhaseDone {
		if s.HeadSHA == "" || s.VerifiedSHA != s.HeadSHA || s.ReviewApprovedSHA != s.HeadSHA {
			return fmt.Errorf("NoMergeWithoutVerifiedApproval: head=%q verified=%q approved=%q", s.HeadSHA, s.VerifiedSHA, s.ReviewApprovedSHA)
		}
	}

	if (s.MergeCount == 1) != (s.Phase == domain.PhaseDone) {
		return fmt.Errorf("IdempotentMerge: mergeCount=%d phase=%s", s.MergeCount, s.Phase)
	}
	if s.MergeCount == 1 && (s.MergedSHA != s.VerifiedSHA || s.MergedSHA != s.ReviewApprovedSHA) {
		return fmt.Errorf("IdempotentMerge: mergedSha=%q verified=%q approved=%q", s.MergedSHA, s.VerifiedSHA, s.ReviewApprovedSHA)
	}

	if domain.IsTerminalPhase(s.Phase) && (s.SandboxLease || s.PreviewActive) {
		return fmt.Errorf("NoResourceLeakOnTerminal: phase=%s lease=%v preview=%v", s.Phase, s.SandboxLease, s.PreviewActive)
	}

	if s.Phase == domain.PhaseQueued && (s.SandboxLease || s.PreviewActive || s.MergeCount != 0) {
		return fmt.Errorf("QueuedHasNoResources: lease=%v preview=%v mergeCount=%d", s.SandboxLease, s.PreviewActive, s.MergeCount)
	}

	if s.SandboxLease && s.Phase != domain.PhaseCoding {
		return fmt.Errorf("SandboxLeaseOnlyInCoding: lease=true in phase=%s", s.Phase)
	}

	if s.PreviewActive {
		if (s.Phase != domain.PhaseReviewPending && s.Phase != domain.PhaseMerging) || s.HeadSHA == "" || s.VerifiedSHA != s.HeadSHA {
			return fmt.Errorf("PreviewMatchesVerifiedHead: phase=%s head=%q verified=%q", s.Phase, s.HeadSHA, s.VerifiedSHA)
		}
	}

	if s.Mode == domain.ModeAuto && s.Phase == domain.PhaseReviewPending {
		return fmt.Errorf("AutoNeverEntersReviewPending: auto mode cannot enter ReviewPending")
	}

	return nil
}
