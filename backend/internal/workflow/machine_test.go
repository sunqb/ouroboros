package workflow

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/ouroboros/backend/internal/domain"
)

func mustStep(t *testing.T, fn func() (State, error)) State {
	t.Helper()
	s, err := fn()
	if err != nil {
		t.Fatalf("unexpected transition error: %v", err)
	}
	return s
}

func TestGatedLifecycleWithRetryRequestChangesAndIdempotentMerge(t *testing.T) {
	s, err := NewDraft(domain.ModeGated, 2)
	if err != nil {
		t.Fatalf("NewDraft failed: %v", err)
	}

	// Unapproved spec cannot jump directly to coding.
	if _, err := StartCoding(s); err == nil {
		t.Fatal("expected StartCoding from Draft to fail")
	}

	s = mustStep(t, func() (State, error) { return Start(s) })
	if s.Phase != domain.PhaseSpecPending || s.SandboxLease {
		t.Fatalf("expected SpecPending without lease, got %+v", s)
	}
	if _, err := StartCoding(s); err == nil {
		t.Fatal("expected StartCoding without ApproveSpec to fail")
	}

	s = mustStep(t, func() (State, error) { return ApproveSpec(s) })
	s = mustStep(t, func() (State, error) { return StartCoding(s) })
	if s.Phase != domain.PhaseCoding || !s.SandboxLease {
		t.Fatalf("expected Coding with lease, got %+v", s)
	}

	// First verify fails -> automatic retry increments Retries and re-acquires lease.
	s = mustStep(t, func() (State, error) { return FinishCoding(s, "sha-1") })
	s = mustStep(t, func() (State, error) { return VerifyFail(s) })
	if s.Phase != domain.PhaseCoding || s.Retries != 1 || !s.SandboxLease {
		t.Fatalf("expected retry 1 in Coding, got %+v", s)
	}

	// Second attempt passes -> ReviewPending with active preview.
	s = mustStep(t, func() (State, error) { return FinishCoding(s, "sha-2") })
	s = mustStep(t, func() (State, error) { return VerifyPass(s) })
	if s.Phase != domain.PhaseReviewPending || !s.PreviewActive || s.VerifiedSHA != "sha-2" {
		t.Fatalf("expected ReviewPending with active preview, got %+v", s)
	}

	// Human requests changes -> preview destroyed, retries reset, back to Coding.
	s = mustStep(t, func() (State, error) { return HumanRequestChanges(s) })
	if s.Phase != domain.PhaseCoding || s.PreviewActive || s.Retries != 0 || !s.SandboxLease {
		t.Fatalf("expected Coding after request-changes, got %+v", s)
	}

	s = mustStep(t, func() (State, error) { return FinishCoding(s, "sha-3") })
	s = mustStep(t, func() (State, error) { return VerifyPass(s) })

	// Mismatched expected SHA must be rejected by Merge Gate.
	if _, err := HumanApproveReview(s, "sha-2"); err == nil {
		t.Fatal("expected SHA mismatch to fail")
	}

	s = mustStep(t, func() (State, error) { return HumanApproveReview(s, "sha-3") })
	s = mustStep(t, func() (State, error) { return MergeCommit(s) })
	if s.Phase != domain.PhaseDone || s.MergeCount != 1 || s.MergedSHA != "sha-3" || s.PreviewActive || s.SandboxLease {
		t.Fatalf("unexpected Done state: %+v", s)
	}

	// Idempotent replay of HumanApproveReview and MergeCommit.
	sReplay, err := HumanApproveReview(s, "sha-3")
	if err != nil || sReplay.MergeCount != 1 {
		t.Fatalf("expected idempotent approve replay, got %+v err=%v", sReplay, err)
	}
	sReplay, err = MergeCommit(sReplay)
	if err != nil || sReplay.MergeCount != 1 {
		t.Fatalf("expected idempotent merge replay, got %+v err=%v", sReplay, err)
	}
}

func TestAutoModeExhaustRetriesRecoverAndCancel(t *testing.T) {
	s := mustStep(t, func() (State, error) { return NewDraft(domain.ModeAuto, 1) })
	s = mustStep(t, func() (State, error) { return Start(s) })
	if s.Phase != domain.PhaseCoding || !s.SandboxLease {
		t.Fatalf("expected auto start into Coding, got %+v", s)
	}

	s = mustStep(t, func() (State, error) { return FinishCoding(s, "sha-1") })
	s = mustStep(t, func() (State, error) { return VerifyFail(s) })
	s = mustStep(t, func() (State, error) { return FinishCoding(s, "sha-2") })
	s = mustStep(t, func() (State, error) { return VerifyFail(s) })
	if s.Phase != domain.PhaseBlocked || s.SandboxLease || s.PreviewActive {
		t.Fatalf("expected Blocked after retries exhausted, got %+v", s)
	}

	s = mustStep(t, func() (State, error) { return HumanUnblockRetry(s) })
	if s.Phase != domain.PhaseCoding || s.Retries != 0 || !s.SandboxLease {
		t.Fatalf("expected unblock reset into Coding, got %+v", s)
	}

	s = mustStep(t, func() (State, error) { return CrashRecover(s) })
	if s.Phase != domain.PhaseBlocked || s.SandboxLease || s.PreviewActive {
		t.Fatalf("expected CrashRecover to release lease into Blocked, got %+v", s)
	}

	s = mustStep(t, func() (State, error) { return Cancel(s) })
	if s.Phase != domain.PhaseCanceled || s.SandboxLease || s.PreviewActive {
		t.Fatalf("expected Canceled without leaks, got %+v", s)
	}
	if _, err := Cancel(s); err == nil {
		t.Fatal("expected canceling terminal state to fail")
	}
}

func TestAutoModeVerifyPassGoesDirectlyToMergingNeverReviewPending(t *testing.T) {
	s := mustStep(t, func() (State, error) { return NewDraft(domain.ModeAuto, 2) })
	s = mustStep(t, func() (State, error) { return Start(s) })
	s = mustStep(t, func() (State, error) { return FinishCoding(s, "sha-auto-1") })
	s = mustStep(t, func() (State, error) { return VerifyPass(s) })

	if s.Phase != domain.PhaseMerging || s.PreviewActive || s.ReviewApprovedSHA != "sha-auto-1" || s.VerifiedSHA != "sha-auto-1" {
		t.Fatalf("expected auto VerifyPass to jump directly to Merging, got %+v", s)
	}

	s = mustStep(t, func() (State, error) { return MergeCommit(s) })
	if s.Phase != domain.PhaseDone || s.MergeCount != 1 || s.MergedSHA != "sha-auto-1" {
		t.Fatalf("expected Done after MergeCommit, got %+v", s)
	}

	// Manually fabricated auto+ReviewPending state must fail invariant check.
	invalid := State{
		Mode:          domain.ModeAuto,
		Phase:         domain.PhaseReviewPending,
		HeadSHA:       "sha-1",
		VerifiedSHA:   "sha-1",
		PreviewActive: true,
		MaxRetries:    2,
	}
	if err := CheckInvariants(invalid); err == nil {
		t.Fatal("expected CheckInvariants to reject ModeAuto in ReviewPending")
	}
}

func TestPropertyRandomInterleavingsPreserveInvariants(t *testing.T) {
	rng := rand.New(rand.NewSource(42))
	modes := []domain.Mode{domain.ModeGated, domain.ModeAuto}

	for trial := 0; trial < 200; trial++ {
		mode := modes[trial%2]
		s, err := NewDraft(mode, rng.Intn(4))
		if err != nil {
			t.Fatalf("NewDraft: %v", err)
		}
		commitSeq := 0
		for step := 0; step < 40; step++ {
			var next State
			var stepErr error
			switch rng.Intn(17) {
			case 0:
				next, stepErr = Enqueue(s)
			case 1:
				next, stepErr = Dequeue(s)
			case 2:
				next, stepErr = ApproveSpec(s)
			case 3:
				next, stepErr = StartCoding(s)
			case 4:
				commitSeq++
				next, stepErr = FinishCoding(s, fmt.Sprintf("sha-%d-%d", trial, commitSeq))
			case 5:
				next, stepErr = CodingBlocked(s)
			case 6:
				next, stepErr = VerifyPass(s)
			case 7:
				next, stepErr = VerifyFail(s)
			case 8:
				next, stepErr = VerifySandboxBlocked(s)
			case 9:
				next, stepErr = HumanUnblockRetry(s)
			case 10:
				next, stepErr = HumanRequestChanges(s)
			case 11:
				next, stepErr = HumanApproveReview(s, s.VerifiedSHA)
			case 12:
				next, stepErr = MergeCommit(s)
			case 13:
				next, stepErr = MergeConflictOrFail(s)
			case 14:
				next, stepErr = CrashRecover(s)
			case 15:
				next, stepErr = Cancel(s)
			case 16:
				next, stepErr = MarkFailed(s)
			}
			if stepErr == nil {
				s = next
			}
			if err := CheckInvariants(s); err != nil {
				t.Fatalf("trial=%d step=%d invariant broken: %v (state=%+v)", trial, step, err, s)
			}
		}
	}
}

func TestEnqueueDequeueCancelAndSandboxFailFast(t *testing.T) {
	s := mustStep(t, func() (State, error) { return NewDraft(domain.ModeGated, 2) })
	s = mustStep(t, func() (State, error) { return Enqueue(s) })
	if s.Phase != domain.PhaseQueued || s.SandboxLease || s.PreviewActive {
		t.Fatalf("expected Queued without leases, got %+v", s)
	}
	if _, err := ApproveSpec(s); err == nil {
		t.Fatal("expected ApproveSpec directly from Queued to fail")
	}

	// Cancel directly from Queued.
	canceled := mustStep(t, func() (State, error) { return Cancel(s) })
	if canceled.Phase != domain.PhaseCanceled {
		t.Fatalf("expected Canceled from Queued, got %s", canceled.Phase)
	}

	// Dequeue auto -> FinishCoding -> VerifySandboxBlocked.
	sa := mustStep(t, func() (State, error) { return NewDraft(domain.ModeAuto, 2) })
	sa = mustStep(t, func() (State, error) { return Enqueue(sa) })
	sa = mustStep(t, func() (State, error) { return Dequeue(sa) })
	if sa.Phase != domain.PhaseCoding || !sa.SandboxLease {
		t.Fatalf("expected Dequeue(auto) -> Coding with lease, got %+v", sa)
	}
	sa = mustStep(t, func() (State, error) { return FinishCoding(sa, "sha-sb-1") })
	sa = mustStep(t, func() (State, error) { return VerifySandboxBlocked(sa) })
	if sa.Phase != domain.PhaseBlocked || sa.SandboxLease || sa.PreviewActive {
		t.Fatalf("expected Blocked without leases after VerifySandboxBlocked, got %+v", sa)
	}

	// QueuedHasNoResources invariant must reject leaked lease in Queued.
	badQueued := State{
		Mode:         domain.ModeGated,
		Phase:        domain.PhaseQueued,
		SandboxLease: true,
		MaxRetries:   2,
	}
	if err := CheckInvariants(badQueued); err == nil {
		t.Fatal("expected CheckInvariants to reject Queued with sandboxLease=true")
	}
}
