import type { WorkItemEvent } from "../api/contract";

interface Props {
  events: WorkItemEvent[];
}

export function LogStream({ events }: Props) {
  return (
    <section className="panel" data-testid="log-stream-panel">
      <div className="panel-header">
        <h3 className="panel-title">实时执行轨迹（SSE）</h3>
        <span className="pill">{events.length} 条事件</span>
      </div>
      <div className="log-list" data-testid="event-list">
        {events.length === 0 ? (
          <div className="muted">暂无事件</div>
        ) : (
          events.map((evt) => (
            <div key={evt.seq} className="log-row">
              <span className="muted">
                #{evt.seq} {evt.kind}
              </span>
              <span>{evt.phase}</span>
              <span>{evt.message}</span>
            </div>
          ))
        )}
      </div>
    </section>
  );
}
