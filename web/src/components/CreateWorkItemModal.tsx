import { useState, type FormEvent } from "react";
import type {
  CreateProjectRequest,
  CreateWorkItemRequest,
  Mode,
  ProjectRepo,
  WorkItem,
  WorkItemType,
} from "../api/contract";

interface Props {
  open: boolean;
  projects: ProjectRepo[];
  baseItem?: WorkItem | null;
  initialType?: WorkItemType;
  onClose: () => void;
  onSubmit: (req: CreateWorkItemRequest) => Promise<void>;
  onSaveProject: (req: CreateProjectRequest) => Promise<ProjectRepo>;
}

function stripFollowUpSuffix(raw: string): string {
  return raw.replace(/（(?:继续迭代|功能迭代|Bug 修复)）$/, "");
}

function defaultFollowUpTitle(baseTitle: string, nextType: WorkItemType): string {
  const stem = stripFollowUpSuffix(baseTitle);
  return nextType === "bugfix" ? `${stem}（Bug 修复）` : `${stem}（功能迭代）`;
}

export function CreateWorkItemModal({
  open,
  projects,
  baseItem,
  initialType = "feature",
  onClose,
  onSubmit,
  onSaveProject,
}: Props) {
  const [selectedProjectId, setSelectedProjectId] = useState("");
  const [itemType, setItemType] = useState<WorkItemType>(initialType);
  const [title, setTitle] = useState(() =>
    baseItem ? defaultFollowUpTitle(baseItem.title, initialType) : "",
  );
  const [description, setDescription] = useState("");
  const [repoUrl, setRepoUrl] = useState(() => baseItem?.repoUrl ?? "");
  const [targetBranch, setTargetBranch] = useState(() => baseItem?.targetBranch || "main");
  const [autoInitRepo, setAutoInitRepo] = useState(true);
  const [saveAsProject, setSaveAsProject] = useState(false);
  const [projectName, setProjectName] = useState("");
  const [mode, setMode] = useState<Mode>(() =>
    initialType === "bugfix" ? "auto" : (baseItem ? baseItem.mode : "gated"),
  );
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  if (!open) {
    return null;
  }

  function handleItemTypeChange(nextType: WorkItemType) {
    setItemType(nextType);
    if (nextType === "bugfix") {
      setMode("auto");
    } else {
      setMode(baseItem ? baseItem.mode : "gated");
    }
    if (baseItem) {
      const baseStem = stripFollowUpSuffix(baseItem.title);
      if (!title.trim() || title.startsWith(baseStem)) {
        setTitle(defaultFollowUpTitle(baseItem.title, nextType));
      }
    }
  }

  function handleSelectProject(id: string) {
    setSelectedProjectId(id);
    const found = projects.find((p) => p.id === id);
    if (found) {
      setRepoUrl(found.repoUrl);
      setTargetBranch(found.targetBranch);
      setAutoInitRepo(found.autoInitRepo);
    }
  }

  async function handleSubmit(ev: FormEvent<HTMLFormElement>) {
    ev.preventDefault();
    setError(null);
    const trimmedTitle = title.trim();
    const trimmedDesc = description.trim();
    const trimmedRepo = repoUrl.trim();
    const trimmedBranch = targetBranch.trim();

    if (!trimmedTitle || !trimmedDesc || !trimmedRepo) {
      setError("请填写需求标题、需求描述和目标 Git 仓库地址。");
      return;
    }

    setSubmitting(true);
    try {
      if (saveAsProject) {
        const pName = projectName.trim() || trimmedRepo.split("/").filter(Boolean).pop() || "未命名项目";
        await onSaveProject({
          name: pName,
          repoUrl: trimmedRepo,
          autoInitRepo,
          ...(trimmedBranch ? { targetBranch: trimmedBranch } : {}),
        });
      }
      const contextLabel = itemType === "bugfix" ? "Bug 修复" : "功能迭代";
      const requirementHeading = itemType === "bugfix" ? "Bug 现象与修复要求" : "本次功能迭代要求";
      const finalDescription = baseItem
        ? `[子工单 · ${contextLabel} | 基于工单 ${baseItem.id}（${baseItem.title}${baseItem.mergedSha ? `，已合入 ${baseItem.mergedSha.slice(0, 8)}` : ""}）]\n父工单需求：${baseItem.description}\n\n${requirementHeading}：${trimmedDesc}`
        : trimmedDesc;
      const payload: CreateWorkItemRequest = {
        title: trimmedTitle,
        description: finalDescription,
        repoUrl: trimmedRepo,
        autoInitRepo,
        mode,
        itemType,
        source: { kind: "web" },
        ...(trimmedBranch ? { targetBranch: trimmedBranch } : {}),
        ...(baseItem ? { parentWorkItemId: baseItem.id } : {}),
      };
      await onSubmit(payload);
      setTitle("");
      setDescription("");
      setSaveAsProject(false);
      setProjectName("");
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : "提交失败");
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="modal-backdrop" data-testid="create-work-item-modal">
      <section className="modal-card" data-testid="create-work-item-panel">
        <div className="panel-header">
          <div>
            <h2 className="panel-title">
              {baseItem ? "基于工单开启子工单" : "新建研发工单（Work Item）"}
            </h2>
            <div className="muted" style={{ fontSize: 12 }}>
              {baseItem
                ? "已自动带入父工单仓库、分支与上下文，选择功能迭代或 Bug 修复即可启动子工单"
                : "选择已保存项目仓库或输入路径，区分功能需求或 Bug 修复启动自治流水线"}
            </div>
          </div>
          <button
            type="button"
            className="btn"
            data-testid="btn-close-create-modal"
            onClick={onClose}
          >
            关闭
          </button>
        </div>

        {baseItem && (
          <div className="followup-banner" data-testid="followup-context-banner">
            <div>
              <strong>父工单基线：</strong>
              <code>{baseItem.id}</code> · {baseItem.title}
              {baseItem.mergedSha && (
                <>
                  {" "}
                  · merged=<code>{baseItem.mergedSha.slice(0, 8)}</code>
                </>
              )}
            </div>
            <div className="muted" style={{ fontSize: 12, marginTop: 4 }}>
              将基于 <code>{baseItem.targetBranch}</code> 最新代码执行子工单（提交时自动附带父工单上下文；Bug 修复默认全自动直通完成）。
            </div>
          </div>
        )}

        <form className="form-grid" onSubmit={handleSubmit} noValidate>
          {projects.length > 0 && (
            <div className="field">
              <label htmlFor="wi-saved-project">从常用项目仓库快速填充</label>
              <select
                id="wi-saved-project"
                data-testid="select-saved-project"
                value={selectedProjectId}
                onChange={(e) => handleSelectProject(e.target.value)}
              >
                <option value="">-- 手动填写或选择已保存项目 --</option>
                {projects.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} ({p.repoUrl})
                  </option>
                ))}
              </select>
            </div>
          )}

          <div className="field-row-2">
            <div className="field">
              <label htmlFor="wi-repo">目标 Git 仓库（本地目录 / 裸仓 / 远程 URL）</label>
              <input
                id="wi-repo"
                data-testid="input-repo-url"
                placeholder="/Volumes/.../project 或 https://..."
                value={repoUrl}
                onChange={(e) => setRepoUrl(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor="wi-branch">目标分支</label>
              <input
                id="wi-branch"
                data-testid="input-target-branch"
                value={targetBranch}
                onChange={(e) => setTargetBranch(e.target.value)}
              />
            </div>
          </div>

          <div className="actions-row" style={{ marginTop: 0, gap: 16 }}>
            <label className="tree-filter-toggle">
              <input
                type="checkbox"
                data-testid="toggle-auto-init-repo"
                checked={autoInitRepo}
                onChange={(e) => setAutoInitRepo(e.target.checked)}
              />
              <span>本地目录非 Git 仓库或为空仓时自动初始化 Git</span>
            </label>
            <label className="tree-filter-toggle">
              <input
                type="checkbox"
                data-testid="toggle-save-as-project"
                checked={saveAsProject}
                onChange={(e) => setSaveAsProject(e.target.checked)}
              />
              <span>保存为常用项目仓库</span>
            </label>
          </div>

          {saveAsProject && (
            <div className="field">
              <label htmlFor="wi-project-name">项目显示名称</label>
              <input
                id="wi-project-name"
                data-testid="input-save-project-name"
                placeholder="例如：课程管理系统"
                value={projectName}
                onChange={(e) => setProjectName(e.target.value)}
              />
            </div>
          )}

          <div className="field">
            <label>工单类型（Work Item Type）</label>
            <div className="mode-group">
              <label className={`mode-option ${itemType === "feature" ? "selected" : ""}`}>
                <input
                  type="radio"
                  name="itemType"
                  value="feature"
                  data-testid="item-type-feature"
                  checked={itemType === "feature"}
                  onChange={() => handleItemTypeChange("feature")}
                />
                <span>功能需求 / 功能迭代 (feature)</span>
              </label>
              <label className={`mode-option ${itemType === "bugfix" ? "selected" : ""}`}>
                <input
                  type="radio"
                  name="itemType"
                  value="bugfix"
                  data-testid="item-type-bugfix"
                  checked={itemType === "bugfix"}
                  onChange={() => handleItemTypeChange("bugfix")}
                />
                <span>Bug 修复 (bugfix)</span>
              </label>
            </div>
          </div>

          <div className="field">
            <label htmlFor="wi-title">需求标题</label>
            <input
              id="wi-title"
              data-testid="input-title"
              placeholder="例如：新增客户案例横幅并更新首页"
              value={title}
              onChange={(e) => setTitle(e.target.value)}
            />
          </div>

          <div className="field">
            <label htmlFor="wi-desc">
              {baseItem
                ? itemType === "bugfix"
                  ? "Bug 现象、复现路径与修复预期"
                  : "本次功能迭代要求 / 新增能力"
                : itemType === "bugfix"
                  ? "Bug 现象与验证标准"
                  : "需求描述与验收预期"}
            </label>
            <textarea
              id="wi-desc"
              data-testid="input-description"
              placeholder={
                baseItem
                  ? itemType === "bugfix"
                    ? "描述具体报错或异常表现，Agent 将先定位根因并自动修复回归..."
                    : "只需输入你希望调整或新增的功能点，父工单上下文会自动附带..."
                  : "描述期望改造、架构约束与可验证标准..."
              }
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
          </div>

          <div className="field">
            <label>执行模式（Approval Gate）</label>
            <div className="mode-group">
              <label className={`mode-option ${mode === "gated" ? "selected" : ""}`}>
                <input
                  type="radio"
                  name="mode"
                  value="gated"
                  data-testid="mode-gated"
                  checked={mode === "gated"}
                  onChange={() => setMode("gated")}
                />
                <span>先审方案 + 预览审批 (gated)</span>
              </label>
              <label className={`mode-option ${mode === "auto" ? "selected" : ""}`}>
                <input
                  type="radio"
                  name="mode"
                  value="auto"
                  data-testid="mode-auto"
                  checked={mode === "auto"}
                  onChange={() => setMode("auto")}
                />
                <span>全自动直通合并 (auto)</span>
              </label>
            </div>
            {itemType === "bugfix" && (
              <div className="muted" style={{ fontSize: 12, marginTop: 4 }} data-testid="bugfix-auto-hint">
                Bug 修复默认启用全自动模式（auto）并注入根因定位与回归验证模板，仍可手动切换为 gated。
              </div>
            )}
          </div>

          {error && (
            <div className="error-banner" data-testid="create-error">
              {error}
            </div>
          )}

          <div className="actions-row" style={{ justifyContent: "flex-end" }}>
            <button type="button" className="btn" onClick={onClose}>
              取消
            </button>
            <button
              type="submit"
              className="btn btn-primary"
              data-testid="submit-work-item"
              disabled={submitting}
            >
              {submitting ? "创建并启动中..." : "创建并启动工单"}
            </button>
          </div>
        </form>
      </section>
    </div>
  );
}
