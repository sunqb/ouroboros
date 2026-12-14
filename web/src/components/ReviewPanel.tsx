import { useState } from "react";
import type { WorkItem, WorkItemArtifact, WorkItemType } from "../api/contract";

interface Props {
  item: WorkItem;
  busy: boolean;
  onApproveReview: () => void;
  onRequestChanges: (feedback: string) => void;
  onFollowUp?: (initialType?: WorkItemType) => void;
  showDiff?: boolean;
}

export function DiffViewer({ diff, targetBranch }: { diff: string; targetBranch: string }) {
  const lines = diff.split("\n");
  return (
    <section className="panel" data-testid="diff-panel">
      <div className="panel-header">
        <h3 className="panel-title">代码变更 Diff（相对于 {targetBranch}）</h3>
      </div>
      <pre className="code-block" data-testid="diff-viewer">
        {lines.map((line, idx) => {
          let cls = "diff-line";
          if (line.startsWith("+") && !line.startsWith("+++")) {
            cls += " diff-add";
          } else if (line.startsWith("-") && !line.startsWith("---")) {
            cls += " diff-del";
          } else if (line.startsWith("@@")) {
            cls += " diff-hunk";
          }
          return (
            <span key={idx} className={cls}>
              {line}
            </span>
          );
        })}
      </pre>
    </section>
  );
}

export function ReviewPanel({ item, busy, onApproveReview, onRequestChanges, onFollowUp, showDiff = true }: Props) {
  const [feedback, setFeedback] = useState("");
  const [localError, setLocalError] = useState<string | null>(null);
  const [activeArtifact, setActiveArtifact] = useState<WorkItemArtifact | null>(null);

  if (item.phase !== "ReviewPending" && item.phase !== "Merging" && item.phase !== "Done") {
    return null;
  }

  function handleReject() {
    const trimmed = feedback.trim();
    if (!trimmed) {
      setLocalError("打回重做前请填写评审意见。");
      return;
    }
    setLocalError(null);
    onRequestChanges(trimmed);
    setFeedback("");
  }

  return (
    <section className="panel" data-testid="review-panel">
      <div className="panel-header">
        <h3 className="panel-title">验收证据与 Merge Gate</h3>
        <span className="pill ok">
          verifiedSha: {item.verifiedSha ? item.verifiedSha.slice(0, 10) : "-"}
        </span>
      </div>

      {item.phase === "Done" && (
        <div
          className="preview-box"
          style={{ borderColor: "#065f46", background: "rgba(16, 185, 129, 0.08)", marginBottom: 14 }}
          data-testid="merged-done-banner"
        >
          <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
            <div>
              <strong>
                已通过 Merge Gate 自动合并到 <code>{item.targetBranch}</code>
              </strong>
              <div style={{ fontSize: 13 }} data-testid="merged-sha-value">
                mergedSha=<code>{item.mergedSha}</code> · mergeCount=<code>{item.mergeCount}</code> ·
                沙箱与临时预览已强制销毁回收
              </div>
            </div>
            {onFollowUp && (
              <div className="actions-row" style={{ marginTop: 0 }}>
                <button
                  type="button"
                  className="btn btn-primary"
                  data-testid="btn-done-followup"
                  disabled={busy}
                  onClick={() => onFollowUp("feature")}
                >
                  + 功能迭代子工单
                </button>
                <button
                  type="button"
                  className="btn btn-warn"
                  data-testid="btn-done-bugfix"
                  disabled={busy}
                  onClick={() => onFollowUp("bugfix")}
                >
                  + Bug 自动修复子工单
                </button>
              </div>
            )}
          </div>
        </div>
      )}

      {item.phase === "Done" && item.artifacts && item.artifacts.length > 0 && (
        <div style={{ marginBottom: 14 }} data-testid="delivery-artifacts-gallery">
          <div className="kv-label" style={{ marginBottom: 8 }}>
            交付界面截图与功能运行图（{item.artifacts.length} 张）
          </div>
          <div className="artifact-grid">
            {item.artifacts.map((art, idx) => (
              <div key={art.id} className="artifact-card" data-testid={`artifact-card-${idx}`}>
                <button
                  type="button"
                  className="artifact-thumb-btn"
                  onClick={() => setActiveArtifact(art)}
                  title="点击放大查看"
                >
                  <img
                    src={art.url}
                    alt={art.title}
                    className="artifact-thumb"
                    data-testid={`artifact-img-${idx}`}
                  />
                </button>
                <div className="artifact-meta">
                  <div style={{ display: "flex", alignItems: "center", justifyContent: "space-between", gap: 6 }}>
                    <span className={`pill ${art.degraded ? "warn" : art.kind === "runtime_preview" ? "ok" : "active"}`}>
                      {art.degraded
                        ? "降级摘要"
                        : art.kind === "runtime_preview"
                          ? "真实运行截图"
                          : "功能截图"}
                    </span>
                    <a
                      href={art.url}
                      target="_blank"
                      rel="noreferrer"
                      className="link-btn"
                      style={{ fontSize: 12 }}
                    >
                      新窗口打开
                    </a>
                  </div>
                  <div className="artifact-title">{art.title}</div>
                  {art.note && (
                    <div className="degraded-note" data-testid="artifact-degraded-note">
                      {art.note}
                    </div>
                  )}
                  {art.sourcePath && (
                    <div className="muted" style={{ fontSize: 11 }}>
                      来源：<code>{art.sourcePath}</code>
                    </div>
                  )}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {activeArtifact && (
        <div className="modal-backdrop" data-testid="artifact-lightbox" onClick={() => setActiveArtifact(null)}>
          <section className="modal-card" style={{ maxWidth: 960 }} onClick={(e) => e.stopPropagation()}>
            <div className="panel-header">
              <div>
                <h3 className="panel-title">{activeArtifact.title}</h3>
                {activeArtifact.sourcePath && (
                  <div className="muted" style={{ fontSize: 12 }}>
                    工作区路径：<code>{activeArtifact.sourcePath}</code>
                  </div>
                )}
              </div>
              <div className="actions-row" style={{ marginTop: 0 }}>
                <a
                  href={activeArtifact.url}
                  target="_blank"
                  rel="noreferrer"
                  className="btn"
                >
                  新窗口打开原图
                </a>
                <button
                  type="button"
                  className="btn btn-primary"
                  data-testid="btn-close-lightbox"
                  onClick={() => setActiveArtifact(null)}
                >
                  关闭预览
                </button>
              </div>
            </div>
            <img
              src={activeArtifact.url}
              alt={activeArtifact.title}
              className="lightbox-img"
            />
          </section>
        </div>
      )}

      {item.previewActive && item.previewUrl && (
        <div className="preview-box" style={{ marginBottom: 14 }} data-testid="ephemeral-preview-box">
          <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center", gap: 12, flexWrap: "wrap" }}>
            <strong>临时预览环境（Ephemeral Preview）已就绪</strong>
            <a
              href={item.previewUrl}
              target="_blank"
              rel="noreferrer"
              className="btn btn-primary"
              data-testid="preview-link"
            >
              打开临时预览 ({item.previewUrl})
            </a>
          </div>
          {item.previewCaptureWarning && (
            <div className="degraded-note" style={{ marginTop: 10 }} data-testid="preview-capture-warning">
              {item.previewCaptureWarning}
            </div>
          )}
          {item.previewScreenshotUrl && (
            <img
              src={item.previewScreenshotUrl}
              alt="临时预览证据图"
              className="preview-shot"
              data-testid="preview-screenshot"
            />
          )}
        </div>
      )}

      {item.verifyReport && (
        <div style={{ marginBottom: 14 }}>
          <div className="kv-label" style={{ marginBottom: 6 }}>
            确定性门禁报告
          </div>
          <pre className="code-block" data-testid="verify-report">
            {item.verifyReport}
          </pre>
        </div>
      )}

      {showDiff && item.diff && (
        <div style={{ marginBottom: 14 }}>
          <div className="kv-label" style={{ marginBottom: 6 }}>
            代码变更 Diff（相对于 {item.targetBranch}）
          </div>
          <pre className="code-block" data-testid="diff-viewer">
            {item.diff}
          </pre>
        </div>
      )}

      {item.phase === "ReviewPending" && (
        <>
          <div className="field">
            <label htmlFor="review-feedback">评审意见（打回重做时必填）</label>
            <textarea
              id="review-feedback"
              data-testid="input-review-feedback"
              placeholder="例如：请在首页突出显示 SLA 保障徽章..."
              value={feedback}
              onChange={(e) => setFeedback(e.target.value)}
            />
          </div>
          {localError && <div className="error-banner" style={{ marginTop: 8 }}>{localError}</div>}
          <div className="actions-row">
            <button
              type="button"
              className="btn btn-warn"
              data-testid="btn-request-changes"
              disabled={busy}
              onClick={handleReject}
            >
              打回重做
            </button>
            <button
              type="button"
              className="btn btn-success"
              data-testid="btn-approve-review"
              disabled={busy}
              onClick={onApproveReview}
            >
              批准并合并（Merge Gate）
            </button>
          </div>
        </>
      )}
    </section>
  );
}
