import { useEffect, useState } from "react";
import { AGENT_ADAPTERS, type AgentAdapter, type WorkItem } from "../api/contract";

interface Props {
  item: WorkItem;
  busy: boolean;
  activeAgent: AgentAdapter;
  supportedAgents?: readonly AgentAdapter[];
  onUnblock: (note: string, agentAdapter: AgentAdapter) => void;
  onRerun: () => void;
  onMarkFailed: () => void;
}

export function BlockedPanel({
  item,
  busy,
  activeAgent,
  supportedAgents,
  onUnblock,
  onRerun,
  onMarkFailed,
}: Props) {
  const [note, setNote] = useState("");
  const [selectedAgent, setSelectedAgent] = useState<AgentAdapter>(activeAgent);

  useEffect(() => {
    setSelectedAgent(activeAgent);
  }, [activeAgent, item.id]);

  if (item.phase !== "Blocked") {
    return null;
  }

  const failedSteps = (item.steps ?? []).filter((s) => s.status === "failed");
  const latestFailed = failedSteps[failedSteps.length - 1];
  const latestOutput = latestFailed?.output
    ? latestFailed.output.length > 1200
      ? "...\n" + latestFailed.output.slice(-1200)
      : latestFailed.output
    : "";
  const adapters = supportedAgents && supportedAgents.length > 0 ? supportedAgents : AGENT_ADAPTERS;

  return (
    <section className="panel" data-testid="blocked-panel">
      <div className="panel-header">
        <div>
          <h3 className="panel-title">任务已挂起（Blocked）</h3>
          <div className="muted" style={{ fontSize: 12, marginTop: 2 }}>
            上次执行 Agent: <code>{item.agentAdapter ?? activeAgent}</code> · 当前控制面激活:{" "}
            <code>{activeAgent}</code>
          </div>
        </div>
        <span className="pill danger">容器租约已释放</span>
      </div>
      <pre className="code-block" data-testid="blocked-reason">
        {item.blockedReason || "等待人工补充说明"}
      </pre>
      {latestFailed && (
        <div style={{ marginTop: 10 }} data-testid="blocked-latest-step">
          <div className="kv-label" style={{ marginBottom: 4 }}>
            最近失败步骤：{latestFailed.name}（exit={latestFailed.exitCode} ·{" "}
            {latestFailed.durationMs}ms）
          </div>
          <pre className="code-block" style={{ maxHeight: 160 }}>
            {`$ ${latestFailed.command}${latestOutput ? "\n" + latestOutput : ""}`}
          </pre>
        </div>
      )}
      <div className="field-row-2" style={{ marginTop: 12 }}>
        <div className="field">
          <label htmlFor="unblock-agent">恢复执行使用的 Agent（同时更新控制面设置）</label>
          <select
            id="unblock-agent"
            data-testid="unblock-agent-select"
            value={selectedAgent}
            disabled={busy}
            onChange={(e) => setSelectedAgent(e.target.value as AgentAdapter)}
          >
            {adapters.map((adapter) => (
              <option key={adapter} value={adapter}>
                {adapter}
              </option>
            ))}
          </select>
        </div>
        <div className="field">
          <label htmlFor="unblock-note">补充说明或修复指引</label>
          <input
            id="unblock-note"
            data-testid="input-unblock-note"
            placeholder="输入指令后将重置重试预算并重新编码..."
            value={note}
            onChange={(e) => setNote(e.target.value)}
          />
        </div>
      </div>
      <div className="actions-row">
        <button
          type="button"
          className="btn btn-primary"
          data-testid="btn-unblock"
          disabled={busy}
          onClick={() => onUnblock(note, selectedAgent)}
        >
          补充说明并恢复执行 ({selectedAgent})
        </button>
        <button
          type="button"
          className="btn"
          data-testid="btn-blocked-rerun"
          disabled={busy}
          onClick={onRerun}
        >
          克隆并重跑新工单
        </button>
        <button
          type="button"
          className="btn btn-danger"
          data-testid="btn-mark-failed"
          disabled={busy}
          onClick={onMarkFailed}
        >
          终止为失败
        </button>
      </div>
    </section>
  );
}
