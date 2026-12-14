import type { WorkItem } from "../api/contract";

interface Props {
  item: WorkItem;
  busy: boolean;
  onApproveSpec: () => void;
}

export function SpecApprovalPanel({ item, busy, onApproveSpec }: Props) {
  if (item.phase !== "SpecPending") {
    return null;
  }

  return (
    <section className="panel" data-testid="spec-approval-panel">
      <div className="panel-header">
        <h3 className="panel-title">方案审批闸门（Approval Gate）</h3>
        <span className="pill warn">等待确认，尚未启动编码容器</span>
      </div>
      {!item.specPlan && item.blockedReason ? (
        <div className="error-banner" style={{ marginBottom: 12 }} data-testid="spec-error">
          方案生成失败：{item.blockedReason}（请切换可用 Agent 后点击「重跑」或「取消」）
        </div>
      ) : (
        <pre className="code-block" data-testid="spec-plan-text">
          {item.specPlan || "正在生成改动计划与验收标准..."}
        </pre>
      )}
      <div className="actions-row">
        <button
          type="button"
          className="btn btn-success"
          data-testid="btn-approve-spec"
          disabled={busy || !item.specPlan}
          onClick={onApproveSpec}
        >
          批准方案并开始编码
        </button>
      </div>
    </section>
  );
}
