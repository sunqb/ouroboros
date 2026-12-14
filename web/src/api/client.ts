import type {
  AgentAdapter,
  CreateProjectRequest,
  CreateWorkItemRequest,
  FileContentResponse,
  FileTreeResponse,
  HealthResponse,
  ProjectRepo,
  SettingsResponse,
  UpdateSettingsRequest,
  WorkItem,
  WorkItemEvent,
} from "./contract";

async function requestJSON<T>(url: string, init?: RequestInit): Promise<T> {
  const resp = await fetch(url, {
    headers: {
      "Content-Type": "application/json",
      ...(init?.headers ?? {}),
    },
    ...init,
  });
  const text = await resp.text();
  const data = text ? (JSON.parse(text) as Record<string, unknown>) : {};
  if (!resp.ok) {
    const message =
      typeof data.error === "string" && data.error.trim()
        ? data.error
        : `HTTP ${resp.status}`;
    throw new Error(message);
  }
  return data as T;
}

export async function getHealth(): Promise<HealthResponse> {
  return requestJSON<HealthResponse>("/api/v1/health");
}

export async function getSettings(): Promise<SettingsResponse> {
  return requestJSON<SettingsResponse>("/api/v1/settings");
}

export async function updateSettings(payload: UpdateSettingsRequest): Promise<SettingsResponse> {
  return requestJSON<SettingsResponse>("/api/v1/settings", {
    method: "PUT",
    body: JSON.stringify(payload),
  });
}

export async function updateAgentAdapter(agentAdapter: AgentAdapter): Promise<SettingsResponse> {
  return updateSettings({ agentAdapter });
}

export async function getWorkItemFiles(id: string): Promise<FileTreeResponse> {
  return requestJSON<FileTreeResponse>(`/api/v1/work-items/${encodeURIComponent(id)}/files`);
}

export async function getWorkItemFileContent(
  id: string,
  relPath: string,
): Promise<FileContentResponse> {
  return requestJSON<FileContentResponse>(
    `/api/v1/work-items/${encodeURIComponent(id)}/file?path=${encodeURIComponent(relPath)}`,
  );
}

export async function listWorkItems(): Promise<WorkItem[]> {
  const res = await requestJSON<{ items: WorkItem[] }>("/api/v1/work-items");
  return res.items ?? [];
}

export async function getWorkItem(id: string): Promise<WorkItem> {
  return requestJSON<WorkItem>(`/api/v1/work-items/${encodeURIComponent(id)}`);
}

export async function createWorkItem(payload: CreateWorkItemRequest): Promise<WorkItem> {
  return requestJSON<WorkItem>("/api/v1/work-items", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export async function approveSpec(id: string): Promise<WorkItem> {
  return requestJSON<WorkItem>(`/api/v1/work-items/${encodeURIComponent(id)}/approve-spec`, {
    method: "POST",
  });
}

export async function approveReview(id: string, expectedSha?: string): Promise<WorkItem> {
  return requestJSON<WorkItem>(`/api/v1/work-items/${encodeURIComponent(id)}/approve-review`, {
    method: "POST",
    body: JSON.stringify(expectedSha ? { expectedSha } : {}),
  });
}

export async function requestChanges(id: string, feedback: string): Promise<WorkItem> {
  return requestJSON<WorkItem>(`/api/v1/work-items/${encodeURIComponent(id)}/request-changes`, {
    method: "POST",
    body: JSON.stringify({ feedback }),
  });
}

export async function unblockWorkItem(
  id: string,
  note: string,
  agentAdapter?: AgentAdapter,
): Promise<WorkItem> {
  return requestJSON<WorkItem>(`/api/v1/work-items/${encodeURIComponent(id)}/unblock`, {
    method: "POST",
    body: JSON.stringify(agentAdapter ? { note, agentAdapter } : { note }),
  });
}

export async function markFailed(id: string): Promise<WorkItem> {
  return requestJSON<WorkItem>(`/api/v1/work-items/${encodeURIComponent(id)}/mark-failed`, {
    method: "POST",
  });
}

export async function cancelWorkItem(id: string): Promise<WorkItem> {
  return requestJSON<WorkItem>(`/api/v1/work-items/${encodeURIComponent(id)}/cancel`, {
    method: "POST",
  });
}

export async function prioritizeWorkItem(id: string): Promise<WorkItem> {
  return requestJSON<WorkItem>(`/api/v1/work-items/${encodeURIComponent(id)}/prioritize`, {
    method: "POST",
  });
}

export async function deleteWorkItem(id: string): Promise<void> {
  await requestJSON<{ status: string }>(`/api/v1/work-items/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export async function rerunWorkItem(id: string): Promise<WorkItem> {
  return requestJSON<WorkItem>(`/api/v1/work-items/${encodeURIComponent(id)}/rerun`, {
    method: "POST",
  });
}

export async function listProjects(): Promise<ProjectRepo[]> {
  const res = await requestJSON<{ items: ProjectRepo[] }>("/api/v1/projects");
  return res.items ?? [];
}

export async function createProject(payload: CreateProjectRequest): Promise<ProjectRepo> {
  return requestJSON<ProjectRepo>("/api/v1/projects", {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export async function deleteProject(id: string): Promise<void> {
  await requestJSON<{ status: string }>(`/api/v1/projects/${encodeURIComponent(id)}`, {
    method: "DELETE",
  });
}

export function subscribeEvents(
  id: string,
  onEvent: (evt: WorkItemEvent) => void,
): () => void {
  const source = new EventSource(`/api/v1/work-items/${encodeURIComponent(id)}/events`);
  source.addEventListener("work_item_event", (ev) => {
    if (ev instanceof MessageEvent && typeof ev.data === "string") {
      try {
        const parsed = JSON.parse(ev.data) as WorkItemEvent;
        onEvent(parsed);
      } catch {
        // Ignore malformed event line
      }
    }
  });
  return () => {
    source.close();
  };
}
