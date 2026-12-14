import { useCallback, useEffect, useMemo, useState } from "react";
import {
  approveReview,
  approveSpec,
  cancelWorkItem,
  createProject,
  createWorkItem,
  deleteProject,
  deleteWorkItem,
  getHealth,
  getSettings,
  getWorkItem,
  listProjects,
  listWorkItems,
  markFailed,
  prioritizeWorkItem,
  requestChanges,
  rerunWorkItem,
  subscribeEvents,
  unblockWorkItem,
  updateSettings,
} from "./api/client";
import {
  AGENT_ADAPTERS,
  SANDBOX_DRIVERS,
  type AgentAdapter,
  type CreateProjectRequest,
  type CreateWorkItemRequest,
  type HealthResponse,
  type ProjectRepo,
  type SandboxDriver,
  type SettingsResponse,
  type WorkItem,
  type WorkItemEvent,
  type WorkItemType,
} from "./api/contract";
import { BlockedPanel } from "./components/BlockedPanel";
import { CreateWorkItemModal } from "./components/CreateWorkItemModal";
import { FileTreePanel } from "./components/FileTreePanel";
import { LogStream } from "./components/LogStream";
import { PhaseStepper, phaseBadgeClass } from "./components/PhaseStepper";
import { ProjectsModal } from "./components/ProjectsModal";
import { DiffViewer, ReviewPanel } from "./components/ReviewPanel";
import { SpecApprovalPanel } from "./components/SpecApprovalPanel";
import { StepTracePanel } from "./components/StepTracePanel";

type QueueFilter = "all" | "queued" | "active" | "approval" | "blocked" | "done";
type TypeFilter = "all" | WorkItemType;
type DetailTab = "overview" | "logs" | "code" | "preview";

function matchesFilter(item: WorkItem, filter: QueueFilter): boolean {
  switch (filter) {
    case "queued":
      return item.phase === "Queued";
    case "active":
      return item.phase === "Coding" || item.phase === "Verifying" || item.phase === "Merging";
    case "approval":
      return item.phase === "SpecPending" || item.phase === "ReviewPending";
    case "blocked":
      return item.phase === "Blocked" || item.phase === "Failed" || item.phase === "Canceled";
    case "done":
      return item.phase === "Done";
    default:
      return true;
  }
}

export function App() {
  const [health, setHealth] = useState<HealthResponse | null>(null);
  const [settings, setSettings] = useState<SettingsResponse | null>(null);
  const [projects, setProjects] = useState<ProjectRepo[]>([]);
  const [switchingAgent, setSwitchingAgent] = useState(false);

  const [items, setItems] = useState<WorkItem[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [selectedItem, setSelectedItem] = useState<WorkItem | null>(null);
  const [events, setEvents] = useState<WorkItemEvent[]>([]);

  const [queueFilter, setQueueFilter] = useState<QueueFilter>("all");
  const [typeFilter, setTypeFilter] = useState<TypeFilter>("all");
  const [searchQuery, setSearchQuery] = useState("");
  const [activeTab, setActiveTab] = useState<DetailTab>("overview");
  const [createOpen, setCreateOpen] = useState(false);
  const [followUpBaseItem, setFollowUpBaseItem] = useState<WorkItem | null>(null);
  const [followUpInitialType, setFollowUpInitialType] = useState<WorkItemType>("feature");
  const [projectsOpen, setProjectsOpen] = useState(false);

  const [busy, setBusy] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  const refreshList = useCallback(async () => {
    const list = await listWorkItems();
    setItems(list);
    setSelectedId((prev) => {
      if (prev && list.some((it) => it.id === prev)) {
        return prev;
      }
      return list[0]?.id ?? null;
    });
  }, []);

  const refreshProjects = useCallback(async () => {
    const list = await listProjects();
    setProjects(list);
  }, []);

  const refreshDetail = useCallback(async (id: string) => {
    const detail = await getWorkItem(id);
    setSelectedItem(detail);
    setItems((prev) => prev.map((it) => (it.id === detail.id ? detail : it)));
  }, []);

  useEffect(() => {
    void getHealth().then(setHealth).catch(() => {});
    void getSettings().then(setSettings).catch(() => {});
    void refreshProjects().catch(() => {});
    void refreshList().catch(() => {});
    const listTimer = window.setInterval(() => {
      void refreshList().catch(() => {});
    }, 1500);
    return () => {
      window.clearInterval(listTimer);
    };
  }, [refreshList, refreshProjects]);

  useEffect(() => {
    if (!selectedId) {
      setSelectedItem(null);
      setEvents([]);
      return;
    }

    let cancelled = false;
    setEvents([]);
    void refreshDetail(selectedId).catch(() => {});

    const unsub = subscribeEvents(selectedId, (evt) => {
      if (cancelled) {
        return;
      }
      setEvents((prev) => {
        if (prev.some((existing) => existing.seq === evt.seq)) {
          return prev;
        }
        return [...prev, evt];
      });
      void refreshDetail(selectedId).catch(() => {});
    });

    const timer = window.setInterval(() => {
      void refreshDetail(selectedId).catch(() => {});
    }, 1000);

    return () => {
      cancelled = true;
      unsub();
      window.clearInterval(timer);
    };
  }, [selectedId, refreshDetail]);

  const filteredItems = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return items.filter((item) => {
      if (!matchesFilter(item, queueFilter)) {
        return false;
      }
      if (typeFilter !== "all" && (item.itemType ?? "feature") !== typeFilter) {
        return false;
      }
      if (!q) {
        return true;
      }
      return (
        item.title.toLowerCase().includes(q) ||
        item.repoUrl.toLowerCase().includes(q) ||
        item.id.toLowerCase().includes(q)
      );
    });
  }, [items, queueFilter, typeFilter, searchQuery]);

  const selectedChildItems = useMemo(
    () => (selectedItem ? items.filter((it) => it.parentWorkItemId === selectedItem.id) : []),
    [items, selectedItem],
  );

  function openNewCreateModal() {
    setFollowUpBaseItem(null);
    setFollowUpInitialType("feature");
    setCreateOpen(true);
  }

  function openFollowUpModal(item: WorkItem, initialType: WorkItemType = "feature") {
    setFollowUpBaseItem(item);
    setFollowUpInitialType(initialType);
    setCreateOpen(true);
  }

  async function handleCreate(req: CreateWorkItemRequest) {
    setActionError(null);
    const created = await createWorkItem(req);
    setItems((prev) => [created, ...prev]);
    setSelectedId(created.id);
    setSelectedItem(created);
    setQueueFilter("all");
    setTypeFilter("all");
    setSearchQuery("");
    setActiveTab("overview");
  }

  async function handleCreateProject(req: CreateProjectRequest): Promise<ProjectRepo> {
    const created = await createProject(req);
    setProjects((prev) => [created, ...prev]);
    return created;
  }

  async function handleDeleteProject(id: string) {
    await deleteProject(id);
    setProjects((prev) => prev.filter((p) => p.id !== id));
  }

  async function handleAgentChange(nextAdapter: AgentAdapter) {
    setSwitchingAgent(true);
    setActionError(null);
    try {
      const updated = await updateSettings({ agentAdapter: nextAdapter });
      setSettings(updated);
      const nextHealth = await getHealth();
      setHealth(nextHealth);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "切换 Agent 失败");
    } finally {
      setSwitchingAgent(false);
    }
  }

  async function handleSandboxChange(nextDriver: SandboxDriver) {
    setSwitchingAgent(true);
    setActionError(null);
    try {
      const updated = await updateSettings({ sandboxDriver: nextDriver });
      setSettings(updated);
      const nextHealth = await getHealth();
      setHealth(nextHealth);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "切换沙箱失败");
    } finally {
      setSwitchingAgent(false);
    }
  }

  async function handleMaxConcurrencyChange(nextConc: number) {
    setSwitchingAgent(true);
    setActionError(null);
    try {
      const updated = await updateSettings({ maxConcurrency: nextConc });
      setSettings(updated);
      await refreshList();
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "更新并发上限失败");
    } finally {
      setSwitchingAgent(false);
    }
  }

  async function runAction(fn: () => Promise<WorkItem>) {
    setBusy(true);
    setActionError(null);
    try {
      const updated = await fn();
      setSelectedItem(updated);
      setItems((prev) => prev.map((it) => (it.id === updated.id ? updated : it)));
      void refreshList().catch(() => {});
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "操作失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleDeleteSelected(id: string) {
    setBusy(true);
    setActionError(null);
    try {
      await deleteWorkItem(id);
      setItems((prev) => {
        const remaining = prev.filter((it) => it.id !== id);
        setSelectedId(remaining[0]?.id ?? null);
        return remaining;
      });
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "删除失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleRerunSelected(id: string) {
    setBusy(true);
    setActionError(null);
    try {
      const rerun = await rerunWorkItem(id);
      setItems((prev) => [rerun, ...prev]);
      setSelectedId(rerun.id);
      setSelectedItem(rerun);
      setQueueFilter("all");
      setTypeFilter("all");
      setSearchQuery("");
      setActiveTab("overview");
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "重跑失败");
    } finally {
      setBusy(false);
    }
  }

  async function handleUnblockSelected(id: string, note: string, nextAgent: AgentAdapter) {
    setBusy(true);
    setActionError(null);
    try {
      const updated = await unblockWorkItem(id, note, nextAgent);
      setSelectedItem(updated);
      setItems((prev) => prev.map((it) => (it.id === updated.id ? updated : it)));
      void getSettings().then(setSettings).catch(() => {});
      void getHealth().then(setHealth).catch(() => {});
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "恢复执行失败");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div>
      <header className="topbar">
        <div className="brand">
          <div className="brand-mark">O</div>
          <div>
            <h1 className="brand-title">Ouroboros 自治研发控制面</h1>
            <div className="brand-sub">
              Work Item · Approval Gate · Step Trace · Ephemeral Preview · Merge Gate
            </div>
          </div>
        </div>
        <div className="topbar-meta">
          <button
            type="button"
            className="btn"
            data-testid="btn-open-projects"
            onClick={() => setProjectsOpen(true)}
          >
            项目仓库 ({projects.length})
          </button>
          <label className="agent-switcher">
            <span>Agent</span>
            <select
              data-testid="agent-adapter-select"
              value={settings?.agentAdapter ?? health?.agentAdapter ?? "mock"}
              disabled={switchingAgent}
              onChange={(e) => void handleAgentChange(e.target.value as AgentAdapter)}
            >
              {(settings?.supportedAgents ?? AGENT_ADAPTERS).map((adapter) => (
                <option key={adapter} value={adapter}>
                  {adapter}
                </option>
              ))}
            </select>
          </label>
          <label className="agent-switcher">
            <span>沙箱</span>
            <select
              data-testid="sandbox-driver-select"
              value={settings?.sandboxDriver ?? health?.sandboxDriver ?? "local"}
              disabled={switchingAgent}
              onChange={(e) => void handleSandboxChange(e.target.value as SandboxDriver)}
            >
              {(settings?.supportedSandboxDrivers ?? SANDBOX_DRIVERS).map((drv) => (
                <option key={drv} value={drv}>
                  {drv}
                </option>
              ))}
            </select>
          </label>
          <label className="agent-switcher">
            <span>并发</span>
            <select
              data-testid="max-concurrency-select"
              value={String(settings?.maxConcurrency ?? 2)}
              disabled={switchingAgent}
              onChange={(e) => void handleMaxConcurrencyChange(Number(e.target.value))}
            >
              {[1, 2, 3, 4, 6, 8].map((n) => (
                <option key={n} value={n}>
                  {n}
                </option>
              ))}
            </select>
          </label>
          <span className="pill ok" data-testid="health-badge">
            {health
              ? `控制面在线 · sandbox=${health.sandboxDriver} · agent=${health.agentAdapter}`
              : "检查控制面连接..."}
          </span>
          <button
            type="button"
            className="btn btn-primary"
            data-testid="btn-open-create-modal"
            onClick={openNewCreateModal}
          >
            + 新建工单
          </button>
        </div>
      </header>

      <main className="layout">
        <aside>
          <section className="panel" data-testid="work-item-list-panel">
            <div className="panel-header">
              <h2 className="panel-title">任务队列 ({items.length})</h2>
              <button
                type="button"
                className="btn"
                onClick={() => void refreshList()}
              >
                刷新
              </button>
            </div>

            <div className="field" style={{ marginBottom: 10 }}>
              <input
                type="search"
                data-testid="search-work-items"
                placeholder="搜索标题、仓库或 ID..."
                value={searchQuery}
                onChange={(e) => setSearchQuery(e.target.value)}
              />
            </div>

            <div className="filter-tabs" style={{ marginBottom: 8 }}>
              {(
                [
                  ["all", "全部"],
                  ["queued", "排队中"],
                  ["active", "进行中"],
                  ["approval", "待审批"],
                  ["blocked", "异常"],
                  ["done", "已完成"],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  data-testid={`filter-tab-${key}`}
                  className={`filter-chip ${queueFilter === key ? "active" : ""}`}
                  onClick={() => setQueueFilter(key)}
                >
                  {label}
                </button>
              ))}
            </div>

            <div className="filter-tabs" style={{ marginBottom: 12 }}>
              {(
                [
                  ["all", "全部类型"],
                  ["feature", "仅功能"],
                  ["bugfix", "仅 Bug"],
                ] as const
              ).map(([key, label]) => (
                <button
                  key={key}
                  type="button"
                  data-testid={`type-filter-${key}`}
                  className={`filter-chip ${typeFilter === key ? "active" : ""}`}
                  onClick={() => setTypeFilter(key)}
                >
                  {label}
                </button>
              ))}
            </div>

            <div className="item-list" data-testid="work-item-list">
              {filteredItems.length === 0 ? (
                <div className="muted" style={{ fontSize: 13 }}>
                  {items.length === 0
                    ? "暂无工单，点击右上角「+ 新建工单」发起需求。"
                    : "当前筛选条件下无匹配工单。"}
                </div>
              ) : (
                filteredItems.map((item) => {
                  const itemType = item.itemType ?? "feature";
                  return (
                    <button
                      key={item.id}
                      type="button"
                      data-testid={`work-item-card-${item.id}`}
                      className={`item-card ${selectedId === item.id ? "selected" : ""}`}
                      onClick={() => {
                        setSelectedId(item.id);
                        setActiveTab("overview");
                      }}
                    >
                      <div className="item-card-top">
                        <span className="item-card-title">{item.title}</span>
                        <span className={phaseBadgeClass(item.phase)}>{item.phase}</span>
                      </div>
                      <div className="item-card-meta">
                        <span className={`type-pill ${itemType === "bugfix" ? "bugfix" : "feature"}`}>
                          {itemType === "bugfix" ? "Bug" : "功能"}
                        </span>
                        {item.phase === "Queued" && (
                          <span>
                            队列#{item.queuePosition || 1}
                            {(item.queuePriority ?? 0) >= 100 ? "·置顶" : ""}
                          </span>
                        )}
                        {item.parentWorkItemId && <span>子单</span>}
                        <span>{item.mode}</span>
                        <span>{item.agentAdapter ?? "mock"}</span>
                        <span>{item.sandboxDriver ?? "local"}</span>
                        <span>retry:{item.retries}</span>
                        {item.mergedSha && <span>merged:{item.mergedSha.slice(0, 7)}</span>}
                      </div>
                    </button>
                  );
                })
              )}
            </div>
          </section>
        </aside>

        <section>
          {actionError && (
            <div className="error-banner" style={{ marginBottom: 14 }} data-testid="action-error">
              {actionError}
            </div>
          )}
          {!selectedItem ? (
            <div className="panel" data-testid="empty-detail">
              <h2 className="panel-title">欢迎使用 Ouroboros 自治研发控制面</h2>
              <p className="muted" style={{ fontSize: 14 }}>
                从左侧选择任务工单，或点击右上角「+ 新建工单」创建一条新任务；先在「项目仓库」维护常用路径可避免重复输入。
              </p>
              <div className="actions-row">
                <button
                  type="button"
                  className="btn btn-primary"
                  onClick={openNewCreateModal}
                >
                  + 新建第一条工单
                </button>
                <button
                  type="button"
                  className="btn"
                  onClick={() => setProjectsOpen(true)}
                >
                  管理常用项目仓库
                </button>
              </div>
            </div>
          ) : (
            <>
              <PhaseStepper
                item={selectedItem}
                childItems={selectedChildItems}
                busy={busy}
                onCancel={() => void runAction(() => cancelWorkItem(selectedItem.id))}
                onPrioritize={() => void runAction(() => prioritizeWorkItem(selectedItem.id))}
                onRerun={() => void handleRerunSelected(selectedItem.id)}
                onFollowUp={(nextType) => openFollowUpModal(selectedItem, nextType ?? "feature")}
                onDelete={() => void handleDeleteSelected(selectedItem.id)}
                onSelectItem={(targetId) => {
                  setSelectedId(targetId);
                  setQueueFilter("all");
                  setTypeFilter("all");
                  setSearchQuery("");
                  setActiveTab("overview");
                }}
              />

              <div className="workspace-tabs" role="tablist">
                <button
                  type="button"
                  role="tab"
                  data-testid="tab-overview"
                  className={`workspace-tab ${activeTab === "overview" ? "active" : ""}`}
                  onClick={() => setActiveTab("overview")}
                >
                  概览与审批
                </button>
                <button
                  type="button"
                  role="tab"
                  data-testid="tab-logs"
                  className={`workspace-tab ${activeTab === "logs" ? "active" : ""}`}
                  onClick={() => setActiveTab("logs")}
                >
                  执行日志 ({selectedItem.steps?.length ?? 0} 步 / {events.length} 事件)
                </button>
                <button
                  type="button"
                  role="tab"
                  data-testid="tab-code"
                  className={`workspace-tab ${activeTab === "code" ? "active" : ""}`}
                  onClick={() => setActiveTab("code")}
                >
                  代码与目录树
                </button>
                <button
                  type="button"
                  role="tab"
                  data-testid="tab-preview"
                  className={`workspace-tab ${activeTab === "preview" ? "active" : ""}`}
                  onClick={() => setActiveTab("preview")}
                >
                  临时预览与门禁
                </button>
              </div>

              {activeTab === "overview" && (
                <>
                  <SpecApprovalPanel
                    item={selectedItem}
                    busy={busy}
                    onApproveSpec={() => void runAction(() => approveSpec(selectedItem.id))}
                  />
                  <BlockedPanel
                    item={selectedItem}
                    busy={busy}
                    activeAgent={(settings?.agentAdapter ?? health?.agentAdapter ?? "mock") as AgentAdapter}
                    supportedAgents={settings?.supportedAgents ?? AGENT_ADAPTERS}
                    onUnblock={(note, nextAgent) =>
                      void handleUnblockSelected(selectedItem.id, note, nextAgent)
                    }
                    onRerun={() => void handleRerunSelected(selectedItem.id)}
                    onMarkFailed={() => void runAction(() => markFailed(selectedItem.id))}
                  />
                  <ReviewPanel
                    item={selectedItem}
                    busy={busy}
                    showDiff={false}
                    onFollowUp={(nextType) => openFollowUpModal(selectedItem, nextType ?? "feature")}
                    onApproveReview={() =>
                      void runAction(() =>
                        approveReview(selectedItem.id, selectedItem.verifiedSha),
                      )
                    }
                    onRequestChanges={(fb) =>
                      void runAction(() => requestChanges(selectedItem.id, fb))
                    }
                  />
                  {(selectedItem.phase === "Coding" ||
                    selectedItem.phase === "Verifying" ||
                    selectedItem.phase === "Merging") && (
                    <StepTracePanel steps={selectedItem.steps ?? []} />
                  )}
                </>
              )}

              {activeTab === "logs" && (
                <>
                  <StepTracePanel steps={selectedItem.steps ?? []} />
                  <LogStream events={events} />
                </>
              )}

              {activeTab === "code" && (
                <>
                  <FileTreePanel
                    workItemId={selectedItem.id}
                    refreshKey={`${selectedItem.phase}-${selectedItem.headSha ?? ""}`}
                  />
                  {selectedItem.diff && (
                    <DiffViewer
                      diff={selectedItem.diff}
                      targetBranch={selectedItem.targetBranch}
                    />
                  )}
                </>
              )}

              {activeTab === "preview" && (
                <>
                  <ReviewPanel
                    item={selectedItem}
                    busy={busy}
                    showDiff={true}
                    onFollowUp={(nextType) => openFollowUpModal(selectedItem, nextType ?? "feature")}
                    onApproveReview={() =>
                      void runAction(() =>
                        approveReview(selectedItem.id, selectedItem.verifiedSha),
                      )
                    }
                    onRequestChanges={(fb) =>
                      void runAction(() => requestChanges(selectedItem.id, fb))
                    }
                  />
                  {selectedItem.phase !== "ReviewPending" &&
                    selectedItem.phase !== "Merging" &&
                    selectedItem.phase !== "Done" && (
                      <section className="panel muted">
                        当前阶段为 <code>{selectedItem.phase}</code>，门禁全绿后将自动生成预览证据与 Diff 视图。
                      </section>
                    )}
                </>
              )}
            </>
          )}
        </section>
      </main>

      {createOpen && (
        <CreateWorkItemModal
          key={followUpBaseItem ? `followup-${followUpBaseItem.id}-${followUpInitialType}` : "create-new"}
          open={createOpen}
          projects={projects}
          baseItem={followUpBaseItem}
          initialType={followUpInitialType}
          onClose={() => {
            setCreateOpen(false);
            setFollowUpBaseItem(null);
          }}
          onSubmit={handleCreate}
          onSaveProject={handleCreateProject}
        />
      )}

      <ProjectsModal
        open={projectsOpen}
        projects={projects}
        onClose={() => setProjectsOpen(false)}
        onCreate={handleCreateProject}
        onDelete={handleDeleteProject}
      />
    </div>
  );
}
