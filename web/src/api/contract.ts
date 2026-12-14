export const MODES = ["gated", "auto"] as const;
export type Mode = (typeof MODES)[number];

export const PHASES = [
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
  "Canceled",
] as const;
export type Phase = (typeof PHASES)[number];

export const SANDBOX_DRIVERS = ["local", "docker"] as const;
export type SandboxDriver = (typeof SANDBOX_DRIVERS)[number];

export const SOURCE_KINDS = ["web"] as const;
export type SourceKind = (typeof SOURCE_KINDS)[number];

export const AGENT_ADAPTERS = ["claude", "codex", "pi", "dsh", "mock"] as const;
export type AgentAdapter = (typeof AGENT_ADAPTERS)[number];

export const WORK_ITEM_TYPES = ["feature", "bugfix"] as const;
export type WorkItemType = (typeof WORK_ITEM_TYPES)[number];

export type EventKind = "status" | "log" | "verify" | "preview" | "merge" | "error";

export interface WorkItemSource {
  kind: SourceKind;
  externalRef?: string;
  snapshotRev?: string;
}

export interface ExecutionStep {
  id: string;
  name: string;
  phase: Phase;
  command: string;
  status: "running" | "passed" | "failed";
  exitCode: number;
  startedAt: string;
  finishedAt?: string;
  durationMs: number;
  output?: string;
}

export interface WorkItemArtifact {
  id: string;
  name: string;
  title: string;
  kind: "runtime_preview" | "workspace_screenshot";
  url: string;
  contentType: string;
  sourcePath?: string;
  size: number;
  degraded?: boolean;
  note?: string;
  createdAt: string;
}

export interface ProjectRepo {
  id: string;
  name: string;
  repoUrl: string;
  targetBranch: string;
  autoInitRepo: boolean;
  createdAt: string;
}

export interface CreateProjectRequest {
  name: string;
  repoUrl: string;
  targetBranch?: string;
  autoInitRepo: boolean;
}

export interface WorkItem {
  id: string;
  title: string;
  description: string;
  repoUrl: string;
  targetBranch: string;
  workBranch: string;
  parentWorkItemId?: string;
  itemType?: WorkItemType;
  mode: Mode;
  phase: Phase;
  agentAdapter?: string;
  sandboxDriver?: SandboxDriver;
  queuePriority?: number;
  queuePosition?: number;
  previewCaptureWarning?: string;
  source: WorkItemSource;
  specPlan?: string;
  specApproved: boolean;
  sandboxLease: boolean;
  previewActive: boolean;
  previewUrl?: string;
  previewScreenshotUrl?: string;
  headSha?: string;
  verifiedSha?: string;
  reviewApprovedSha?: string;
  mergedSha?: string;
  mergeCount: number;
  retries: number;
  maxRetries: number;
  diff?: string;
  verifyReport?: string;
  blockedReason?: string;
  reviewFeedback?: string;
  steps?: ExecutionStep[];
  artifacts?: WorkItemArtifact[];
  createdAt: string;
  updatedAt: string;
}

export interface WorkItemEvent {
  seq: number;
  workItemId: string;
  timestamp: string;
  phase: Phase;
  kind: EventKind;
  message: string;
}

export interface CreateWorkItemRequest {
  title: string;
  description: string;
  repoUrl: string;
  targetBranch?: string;
  autoInitRepo?: boolean;
  mode: Mode;
  maxRetries?: number;
  source?: WorkItemSource;
  parentWorkItemId?: string;
  itemType?: WorkItemType;
}

export interface UnblockRequest {
  note?: string;
  agentAdapter?: AgentAdapter;
}

export interface HealthResponse {
  status: string;
  sandboxDriver: string;
  agentAdapter: AgentAdapter;
}

export interface SettingsResponse {
  agentAdapter: AgentAdapter;
  sandboxDriver: SandboxDriver;
  configPath?: string;
  supportedAgents: AgentAdapter[];
  supportedSandboxDrivers?: SandboxDriver[];
  dockerImage?: string;
  dockerMemory?: string;
  dockerCpus?: string;
  maxConcurrency: number;
}

export interface UpdateSettingsRequest {
  agentAdapter?: AgentAdapter;
  sandboxDriver?: SandboxDriver;
  dockerImage?: string;
  dockerMemory?: string;
  dockerCpus?: string;
  maxConcurrency?: number;
}

export interface FileTreeNode {
  name: string;
  path: string;
  isDir: boolean;
  size?: number;
  changed: boolean;
  children?: FileTreeNode[];
}

export interface FileTreeResponse {
  workItemId: string;
  truncated: boolean;
  nodes: FileTreeNode[];
}

export interface FileContentResponse {
  path: string;
  content: string;
  size: number;
  truncated: boolean;
}

export function isTerminalPhase(phase: Phase): boolean {
  return phase === "Done" || phase === "Failed" || phase === "Canceled";
}
