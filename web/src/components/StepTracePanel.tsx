import { useState } from "react";
import type { ExecutionStep } from "../api/contract";

interface Props {
  steps: ExecutionStep[];
}

export function StepTracePanel({ steps }: Props) {
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [copiedId, setCopiedId] = useState<string | null>(null);

  function toggleStep(id: string) {
    setExpanded((prev) => ({
      ...prev,
      [id]: !prev[id],
    }));
  }

  async function copyOutput(step: ExecutionStep) {
    const text = `Command: ${step.command}\nExitCode: ${step.exitCode}\nDuration: ${step.durationMs}ms\n\n${step.output ?? ""}`;
    try {
      await navigator.clipboard.writeText(text);
      setCopiedId(step.id);
      window.setTimeout(() => setCopiedId(null), 1500);
    } catch {
      // Clipboard unavailable in headless environments
    }
  }

  return (
    <section className="panel" data-testid="step-trace-panel">
      <div className="panel-header">
        <h3 className="panel-title">步骤级执行追踪（Step Trace）</h3>
        <span className="pill">{steps.length} 个步骤</span>
      </div>

      {steps.length === 0 ? (
        <div className="muted" style={{ fontSize: 13 }}>
          尚无步骤记录，等待执行引擎启动。
        </div>
      ) : (
        <div className="step-trace-list">
          {steps.map((step) => {
            const isOpen = expanded[step.id] ?? step.status === "failed";
            const badgeCls =
              step.status === "passed"
                ? "pill ok"
                : step.status === "failed"
                  ? "pill danger"
                  : "pill active";
            return (
              <div key={step.id} className="step-trace-card" data-testid={`step-trace-${step.id}`}>
                <button
                  type="button"
                  className="step-trace-head"
                  onClick={() => toggleStep(step.id)}
                >
                  <div className="step-trace-left">
                    <span>{isOpen ? "▾" : "▸"}</span>
                    <strong>{step.name}</strong>
                    <span className="muted" style={{ fontSize: 12 }}>
                      {step.phase}
                    </span>
                  </div>
                  <div className="step-trace-right">
                    <span className="muted" style={{ fontSize: 12 }}>
                      exit={step.exitCode} · {step.durationMs}ms
                    </span>
                    <span className={badgeCls}>{step.status}</span>
                  </div>
                </button>
                {isOpen && (
                  <div className="step-trace-body">
                    <div className="step-trace-cmd-row">
                      <code>$ {step.command}</code>
                      <button
                        type="button"
                        className="btn"
                        style={{ padding: "4px 8px", fontSize: 11 }}
                        onClick={() => void copyOutput(step)}
                      >
                        {copiedId === step.id ? "已复制" : "复制日志"}
                      </button>
                    </div>
                    {step.output && (
                      <pre className="code-block" style={{ marginTop: 8 }}>
                        {step.output}
                      </pre>
                    )}
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </section>
  );
}
