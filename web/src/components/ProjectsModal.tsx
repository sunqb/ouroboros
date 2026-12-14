import { useState, type FormEvent } from "react";
import type { CreateProjectRequest, ProjectRepo } from "../api/contract";

interface Props {
  open: boolean;
  projects: ProjectRepo[];
  onClose: () => void;
  onCreate: (req: CreateProjectRequest) => Promise<ProjectRepo>;
  onDelete: (id: string) => Promise<void>;
}

export function ProjectsModal({ open, projects, onClose, onCreate, onDelete }: Props) {
  const [name, setName] = useState("");
  const [repoUrl, setRepoUrl] = useState("");
  const [targetBranch, setTargetBranch] = useState("main");
  const [autoInitRepo, setAutoInitRepo] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (!open) {
    return null;
  }

  async function handleSubmit(ev: FormEvent<HTMLFormElement>) {
    ev.preventDefault();
    setError(null);
    if (!name.trim() || !repoUrl.trim()) {
      setError("请填写项目名称和 Git 仓库地址。");
      return;
    }
    setBusy(true);
    try {
      const trimmedBranch = targetBranch.trim();
      await onCreate({
        name: name.trim(),
        repoUrl: repoUrl.trim(),
        autoInitRepo,
        ...(trimmedBranch ? { targetBranch: trimmedBranch } : {}),
      });
      setName("");
      setRepoUrl("");
    } catch (err) {
      setError(err instanceof Error ? err.message : "添加项目失败");
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="modal-backdrop" data-testid="projects-modal">
      <section className="modal-card">
        <div className="panel-header">
          <div>
            <h2 className="panel-title">常用项目仓库（Project Registry）</h2>
            <div className="muted" style={{ fontSize: 12 }}>
              维护团队常用代码仓库，建单时直接点选复用
            </div>
          </div>
          <button
            type="button"
            className="btn"
            data-testid="btn-close-projects-modal"
            onClick={onClose}
          >
            关闭
          </button>
        </div>

        <form className="form-grid" onSubmit={handleSubmit} noValidate>
          <div className="field-row-2">
            <div className="field">
              <label htmlFor="proj-name">项目名称</label>
              <input
                id="proj-name"
                data-testid="input-project-name"
                placeholder="例如：Ouroboros 示例仓"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor="proj-branch">默认分支</label>
              <input
                id="proj-branch"
                data-testid="input-project-branch"
                value={targetBranch}
                onChange={(e) => setTargetBranch(e.target.value)}
              />
            </div>
          </div>

          <div className="field">
            <label htmlFor="proj-repo">仓库地址 / 本地路径</label>
            <input
              id="proj-repo"
              data-testid="input-project-repo"
              placeholder="/path/to/repo 或 https://..."
              value={repoUrl}
              onChange={(e) => setRepoUrl(e.target.value)}
            />
          </div>

          <label className="tree-filter-toggle">
            <input
              type="checkbox"
              checked={autoInitRepo}
              onChange={(e) => setAutoInitRepo(e.target.checked)}
            />
            <span>本地目录未初始化 Git 时自动初始化</span>
          </label>

          {error && (
            <div className="error-banner" data-testid="project-error">
              {error}
            </div>
          )}

          <div>
            <button
              type="submit"
              className="btn btn-primary"
              data-testid="btn-add-project"
              disabled={busy}
            >
              {busy ? "校验并保存..." : "注册项目仓库"}
            </button>
          </div>
        </form>

        <div style={{ marginTop: 18 }}>
          <div className="kv-label" style={{ marginBottom: 8 }}>
            已注册项目（{projects.length}）
          </div>
          <div className="item-list" data-testid="project-list">
            {projects.length === 0 ? (
              <div className="muted" style={{ fontSize: 13 }}>
                暂无已保存项目仓库。
              </div>
            ) : (
              projects.map((p) => (
                <div key={p.id} className="project-row" data-testid={`project-item-${p.id}`}>
                  <div>
                    <div className="item-card-title">{p.name}</div>
                    <div className="muted" style={{ fontSize: 12 }}>
                      <code>{p.repoUrl}</code> · branch=<code>{p.targetBranch}</code>
                    </div>
                  </div>
                  <button
                    type="button"
                    className="btn btn-danger"
                    data-testid={`btn-delete-project-${p.id}`}
                    onClick={() => void onDelete(p.id)}
                  >
                    删除
                  </button>
                </div>
              ))
            )}
          </div>
        </div>
      </section>
    </div>
  );
}
