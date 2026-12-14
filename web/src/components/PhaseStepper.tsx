import { isTerminalPhase, type Phase, type WorkItem, type WorkItemType } from "../api/contract";

const PRIMARY_STEPS: Phase[] = [
  "Queued",
  "SpecPending",
  "Coding",
  "Verifying",
  "ReviewPending",
  "Merging",
  "Done",
];

interface Props {
  item: WorkItem;
  childItems?: WorkItem[];
  busy: boolean;
  onCancel: () => void;
  onPrioritize?: () => void;
  onRerun: () => void;
  onFollowUp: (initialType?: WorkItemType) => void;
  onDelete: () => void;
  onSelectItem?: (id: string) => void;
}

export function phaseBadgeClass(phase: Phase): string {
  switch (phase) {
    case "Done":
      return "pill ok";
    case "Queued":
      return "pill queued";
    case "Blocked":
    case "Failed":
    case "Canceled":
      return "pill danger";
    case "ReviewPending":
    case "SpecPending":
      return "pill warn";
    default:
      return "pill active";
  }
}

export function PhaseStepper({
  item,
  childItems = [],
  busy,
  onCancel,
  onPrioritize,
  onRerun,
  onFollowUp,
  onDelete,
  onSelectItem,
}: Props) {
  const currentIdx = PRIMARY_STEPS.indexOf(item.phase);
  const terminal = isTerminalPhase(item.phase);
  const itemType = item.itemType ?? "feature";

  return (
    <section className="panel" data-testid="phase-stepper-panel">
      <div className="panel-header">
        <div>
          <div style={{ display: "flex", alignItems: "center", gap: 8, flexWrap: "wrap" }}>
            <span
              className={`type-pill ${itemType === "bugfix" ? "bugfix" : "feature"}`}
              data-testid="detail-item-type"
            >
              {itemType === "bugfix" ? "Bug 修复" : "功能迭代"}
            </span>
            <h2 className="panel-title" data-testid="detail-title">
              {item.title}
            </h2>
          </div>
          <div className="muted" style={{ fontSize: 12, marginTop: 4 }}>
            ID: <code>{item.id}</code> · 仓库: <code>{item.repoUrl}</code> · 目标分支:{" "}
            <code>{item.targetBranch}</code>
            {item.parentWorkItemId && (
              <>
                {" · "}父工单:{" "}
                <button
                  type="button"
                  className="link-btn"
                  data-testid="link-parent-item"
                  onClick={() => onSelectItem?.(item.parentWorkItemId!)}
                >
                  <code>{item.parentWorkItemId}</code>
                </button>
              </>
            )}
          </div>
        </div>
        <div className="actions-row" style={{ marginTop: 0 }}>
          <span className={phaseBadgeClass(item.phase)} data-testid="detail-phase">
            {item.phase}
          </span>
          <button
            type="button"
            className="btn btn-primary"
            data-testid="btn-followup-item"
            disabled={busy}
            onClick={() => onFollowUp("feature")}
          >
            + 子工单
          </button>
          <button
            type="button"
            className="btn"
            data-testid="btn-rerun-item"
            disabled={busy}
            onClick={onRerun}
          >
            重跑
          </button>
          {!terminal && (
            <button
              type="button"
              className="btn btn-warn"
              data-testid="btn-cancel-item"
              disabled={busy}
              onClick={onCancel}
            >
              取消
            </button>
          )}
          <button
            type="button"
            className="btn btn-danger"
            data-testid="btn-delete-item"
            disabled={busy}
            onClick={onDelete}
          >
            删除
          </button>
        </div>
      </div>

      <p style={{ margin: "0 0 10px", fontSize: 14 }}>{item.description}</p>

      {item.phase === "Queued" && (
        <div className="queued-banner" data-testid="queued-panel">
          <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
            <div>
              <strong>
                分区串行队列等待中 · 第 #{item.queuePosition || 1} 位
              </strong>
              <span className="pill queued" style={{ marginLeft: 8 }}>
                {(item.queuePriority ?? 0) >= 100
                  ? "置顶插队"
                  : itemType === "bugfix"
                    ? "Bug 优先"
                    : "普通 FIFO"}
              </span>
              <div className="muted" style={{ fontSize: 12, marginTop: 4 }}>
                分区桶：<code>{item.repoUrl}</code> @ <code>{item.targetBranch}</code>（前序任务终结或释放并发槽位后将自动出队执行）
              </div>
            </div>
            <div className="actions-row" style={{ marginTop: 0 }}>
              {onPrioritize && (
                <button
                  type="button"
                  className="btn btn-primary"
                  data-testid="btn-prioritize-item"
                  disabled={busy}
                  onClick={onPrioritize}
                >
                  置顶插队
                </button>
              )}
              <button
                type="button"
                className="btn btn-warn"
                data-testid="btn-cancel-queued-item"
                disabled={busy}
                onClick={onCancel}
              >
                取消排队
              </button>
            </div>
          </div>
        </div>
      )}

      <div className="stepper">
        {PRIMARY_STEPS.map((step, idx) => {
          const isCurrent = item.phase === step;
          const isDone =
            item.phase === "Done" || (currentIdx > idx && currentIdx !== -1);
          const cls = isCurrent
            ? "step-chip current"
            : isDone
              ? "step-chip done"
              : "step-chip";
          return (
            <span key={step} className={cls}>
              {step}
            </span>
          );
        })}
      </div>

      <div className="kv-grid">
        <div className="kv-box">
          <div className="kv-label">模式 / Agent / 沙箱</div>
          <div className="kv-val">
            {item.mode} / {item.agentAdapter ?? "-"} / {item.sandboxDriver ?? "local"}
          </div>
        </div>
        <div className="kv-box">
          <div className="kv-label">沙箱租约 / 预览实例</div>
          <div className="kv-val" data-testid="resource-lease-status">
            sandbox={String(item.sandboxLease)} · preview={String(item.previewActive)}
          </div>
        </div>
        <div className="kv-box">
          <div className="kv-label">自动重试</div>
          <div className="kv-val" data-testid="detail-retries">
            {item.retries} / {item.maxRetries}
          </div>
        </div>
        <div className="kv-box">
          <div className="kv-label">Head / Verified / Merged SHA</div>
          <div className="kv-val" data-testid="detail-shas">
            {item.headSha ? item.headSha.slice(0, 8) : "-"} /{" "}
            {item.verifiedSha ? item.verifiedSha.slice(0, 8) : "-"} /{" "}
            {item.mergedSha ? item.mergedSha.slice(0, 8) : "-"}
          </div>
        </div>
      </div>

      {childItems.length > 0 && (
        <div className="child-items-box" data-testid="child-work-items">
          <div className="kv-label" style={{ marginBottom: 6 }}>
            关联子工单 ({childItems.length})
          </div>
          <div className="child-list">
            {childItems.map((child) => {
              const childType = child.itemType ?? "feature";
              return (
                <button
                  key={child.id}
                  type="button"
                  className="child-row"
                  data-testid={`child-item-${child.id}`}
                  onClick={() => onSelectItem?.(child.id)}
                >
                  <div style={{ display: "flex", alignItems: "center", gap: 8, minWidth: 0 }}>
                    <span className={`type-pill ${childType === "bugfix" ? "bugfix" : "feature"}`}>
                      {childType === "bugfix" ? "Bug" : "功能"}
                    </span>
                    <span className="item-card-title">{child.title}</span>
                  </div>
                  <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
                    <code className="muted" style={{ fontSize: 11 }}>
                      {child.id.slice(0, 18)}
                    </code>
                    <span className={phaseBadgeClass(child.phase)}>{child.phase}</span>
                  </div>
                </button>
              );
            })}
          </div>
        </div>
      )}
    </section>
  );
}
