--------------------------- MODULE TaskLifecycle ---------------------------
EXTENDS Naturals

CONSTANTS MaxRetries, MaxCommits

VARIABLES
  mode,
  phase,
  specApproved,
  sandboxLease,
  previewActive,
  headSha,
  verifiedSha,
  reviewApprovedSha,
  retries,
  mergeCount,
  mergedSha

vars == <<
  mode,
  phase,
  specApproved,
  sandboxLease,
  previewActive,
  headSha,
  verifiedSha,
  reviewApprovedSha,
  retries,
  mergeCount,
  mergedSha
>>

Phases == {
  "Draft",
  "Queued",
  "SpecPending",
  "SpecApproved",
  "Coding",
  "Verifying",
  "ReviewPending",
  "Blocked",
  "Merging",
  "Done",
  "Failed",
  "Canceled"
}

TerminalPhases == {"Done", "Failed", "Canceled"}

Init ==
  /\ mode \in {"gated", "auto"}
  /\ phase = "Draft"
  /\ specApproved = FALSE
  /\ sandboxLease = FALSE
  /\ previewActive = FALSE
  /\ headSha = 0
  /\ verifiedSha = 0
  /\ reviewApprovedSha = 0
  /\ retries = 0
  /\ mergeCount = 0
  /\ mergedSha = 0

Enqueue ==
  /\ phase = "Draft"
  /\ phase' = "Queued"
  /\ UNCHANGED <<mode, specApproved, sandboxLease, previewActive, headSha, verifiedSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

DequeueGated ==
  /\ phase = "Queued"
  /\ mode = "gated"
  /\ phase' = "SpecPending"
  /\ UNCHANGED <<mode, specApproved, sandboxLease, previewActive, headSha, verifiedSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

DequeueAuto ==
  /\ phase = "Queued"
  /\ mode = "auto"
  /\ phase' = "Coding"
  /\ sandboxLease' = TRUE
  /\ UNCHANGED <<mode, specApproved, previewActive, headSha, verifiedSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

ApproveSpec ==
  /\ phase = "SpecPending"
  /\ phase' = "SpecApproved"
  /\ specApproved' = TRUE
  /\ UNCHANGED <<mode, sandboxLease, previewActive, headSha, verifiedSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

StartCoding ==
  /\ phase = "SpecApproved"
  /\ phase' = "Coding"
  /\ sandboxLease' = TRUE
  /\ UNCHANGED <<mode, specApproved, previewActive, headSha, verifiedSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

FinishCoding ==
  /\ phase = "Coding"
  /\ sandboxLease = TRUE
  /\ headSha < MaxCommits
  /\ headSha' = headSha + 1
  /\ sandboxLease' = FALSE
  /\ reviewApprovedSha' = 0
  /\ phase' = "Verifying"
  /\ UNCHANGED <<mode, specApproved, previewActive, verifiedSha, retries, mergeCount, mergedSha>>

CodingBlocked ==
  /\ phase = "Coding"
  /\ sandboxLease' = FALSE
  /\ phase' = "Blocked"
  /\ UNCHANGED <<mode, specApproved, previewActive, headSha, verifiedSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

VerifyPassGated ==
  /\ phase = "Verifying"
  /\ mode = "gated"
  /\ headSha > 0
  /\ verifiedSha' = headSha
  /\ previewActive' = TRUE
  /\ phase' = "ReviewPending"
  /\ UNCHANGED <<mode, specApproved, sandboxLease, headSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

VerifyPassAuto ==
  /\ phase = "Verifying"
  /\ mode = "auto"
  /\ headSha > 0
  /\ verifiedSha' = headSha
  /\ reviewApprovedSha' = headSha
  /\ previewActive' = FALSE
  /\ phase' = "Merging"
  /\ UNCHANGED <<mode, specApproved, sandboxLease, headSha, retries, mergeCount, mergedSha>>

VerifyFailRetry ==
  /\ phase = "Verifying"
  /\ retries < MaxRetries
  /\ headSha < MaxCommits
  /\ retries' = retries + 1
  /\ sandboxLease' = TRUE
  /\ previewActive' = FALSE
  /\ phase' = "Coding"
  /\ UNCHANGED <<mode, specApproved, headSha, verifiedSha, reviewApprovedSha, mergeCount, mergedSha>>

VerifyFailExhausted ==
  /\ phase = "Verifying"
  /\ (retries = MaxRetries \/ headSha = MaxCommits)
  /\ previewActive' = FALSE
  /\ phase' = "Blocked"
  /\ UNCHANGED <<mode, specApproved, sandboxLease, headSha, verifiedSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

VerifySandboxBlocked ==
  /\ phase = "Verifying"
  /\ previewActive' = FALSE
  /\ sandboxLease' = FALSE
  /\ phase' = "Blocked"
  /\ UNCHANGED <<mode, specApproved, headSha, verifiedSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

HumanUnblockRetry ==
  /\ phase = "Blocked"
  /\ headSha < MaxCommits
  /\ (mode = "auto" \/ specApproved)
  /\ retries' = 0
  /\ sandboxLease' = TRUE
  /\ previewActive' = FALSE
  /\ phase' = "Coding"
  /\ UNCHANGED <<mode, specApproved, headSha, verifiedSha, reviewApprovedSha, mergeCount, mergedSha>>

HumanRequestChanges ==
  /\ phase = "ReviewPending"
  /\ headSha < MaxCommits
  /\ previewActive' = FALSE
  /\ reviewApprovedSha' = 0
  /\ retries' = 0
  /\ sandboxLease' = TRUE
  /\ phase' = "Coding"
  /\ UNCHANGED <<mode, specApproved, headSha, verifiedSha, mergeCount, mergedSha>>

HumanApproveReview ==
  /\ phase = "ReviewPending"
  /\ previewActive = TRUE
  /\ verifiedSha = headSha
  /\ headSha > 0
  /\ reviewApprovedSha' = verifiedSha
  /\ phase' = "Merging"
  /\ UNCHANGED <<mode, specApproved, sandboxLease, previewActive, headSha, verifiedSha, retries, mergeCount, mergedSha>>

MergeCommit ==
  /\ phase = "Merging"
  /\ reviewApprovedSha = verifiedSha
  /\ verifiedSha = headSha
  /\ headSha > 0
  /\ mergeCount = 0
  /\ mergeCount' = mergeCount + 1
  /\ mergedSha' = headSha
  /\ previewActive' = FALSE
  /\ sandboxLease' = FALSE
  /\ phase' = "Done"
  /\ UNCHANGED <<mode, specApproved, headSha, verifiedSha, reviewApprovedSha, retries>>

MergeIdempotentReplay ==
  /\ phase = "Done"
  /\ mergeCount = 1
  /\ UNCHANGED vars

MergeConflictOrFail ==
  /\ phase = "Merging"
  /\ mergeCount = 0
  /\ previewActive' = FALSE
  /\ reviewApprovedSha' = 0
  /\ phase' = "Blocked"
  /\ UNCHANGED <<mode, specApproved, sandboxLease, headSha, verifiedSha, retries, mergeCount, mergedSha>>

CrashRecover ==
  /\ phase \in {"Coding", "Verifying"}
  /\ sandboxLease' = FALSE
  /\ previewActive' = FALSE
  /\ phase' = "Blocked"
  /\ UNCHANGED <<mode, specApproved, headSha, verifiedSha, reviewApprovedSha, retries, mergeCount, mergedSha>>

Cancel ==
  /\ phase \notin TerminalPhases
  /\ sandboxLease' = FALSE
  /\ previewActive' = FALSE
  /\ reviewApprovedSha' = 0
  /\ phase' = "Canceled"
  /\ UNCHANGED <<mode, specApproved, headSha, verifiedSha, retries, mergeCount, mergedSha>>

MarkFailed ==
  /\ phase = "Blocked"
  /\ sandboxLease' = FALSE
  /\ previewActive' = FALSE
  /\ reviewApprovedSha' = 0
  /\ phase' = "Failed"
  /\ UNCHANGED <<mode, specApproved, headSha, verifiedSha, retries, mergeCount, mergedSha>>

StutterOnTerminal ==
  /\ phase \in TerminalPhases
  /\ UNCHANGED vars

Next ==
  \/ Enqueue
  \/ DequeueGated
  \/ DequeueAuto
  \/ ApproveSpec
  \/ StartCoding
  \/ FinishCoding
  \/ CodingBlocked
  \/ VerifyPassGated
  \/ VerifyPassAuto
  \/ VerifyFailRetry
  \/ VerifyFailExhausted
  \/ VerifySandboxBlocked
  \/ HumanUnblockRetry
  \/ HumanRequestChanges
  \/ HumanApproveReview
  \/ MergeCommit
  \/ MergeIdempotentReplay
  \/ MergeConflictOrFail
  \/ CrashRecover
  \/ Cancel
  \/ MarkFailed
  \/ StutterOnTerminal

Spec == Init /\ [][Next]_vars

TypeOK ==
  /\ mode \in {"gated", "auto"}
  /\ phase \in Phases
  /\ specApproved \in BOOLEAN
  /\ sandboxLease \in BOOLEAN
  /\ previewActive \in BOOLEAN
  /\ headSha \in 0..MaxCommits
  /\ verifiedSha \in 0..MaxCommits
  /\ reviewApprovedSha \in 0..MaxCommits
  /\ retries \in 0..MaxRetries
  /\ mergeCount \in 0..1
  /\ mergedSha \in 0..MaxCommits

GatedRequiresSpecApproval ==
  (mode = "gated" /\ phase \in {"Coding", "Verifying", "ReviewPending", "Merging", "Done"}) => specApproved

NoMergeWithoutVerifiedApproval ==
  phase \in {"Merging", "Done"} => (headSha > 0 /\ verifiedSha = headSha /\ reviewApprovedSha = headSha)

IdempotentMerge ==
  /\ mergeCount <= 1
  /\ (mergeCount = 1 <=> phase = "Done")
  /\ (mergeCount = 1 => (mergedSha = verifiedSha /\ mergedSha = reviewApprovedSha))

NoResourceLeakOnTerminal ==
  phase \in TerminalPhases => (sandboxLease = FALSE /\ previewActive = FALSE)

QueuedHasNoResources ==
  phase = "Queued" => (sandboxLease = FALSE /\ previewActive = FALSE /\ mergeCount = 0)

SandboxLeaseOnlyInCoding ==
  sandboxLease => phase = "Coding"

PreviewMatchesVerifiedHead ==
  previewActive => (phase \in {"ReviewPending", "Merging"} /\ verifiedSha = headSha /\ headSha > 0)

AutoNeverEntersReviewPending ==
  mode = "auto" => phase /= "ReviewPending"

=============================================================================
