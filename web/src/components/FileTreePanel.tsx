import { useCallback, useEffect, useState } from "react";
import { getWorkItemFileContent, getWorkItemFiles } from "../api/client";
import type { FileContentResponse, FileTreeNode } from "../api/contract";

interface Props {
  workItemId: string;
  refreshKey: string;
}

function filterChangedNodes(nodes: FileTreeNode[]): FileTreeNode[] {
  const out: FileTreeNode[] = [];
  for (const node of nodes) {
    if (!node.changed) {
      continue;
    }
    if (node.isDir && node.children) {
      out.push({
        ...node,
        children: filterChangedNodes(node.children),
      });
    } else {
      out.push(node);
    }
  }
  return out;
}

export function FileTreePanel({ workItemId, refreshKey }: Props) {
  const [nodes, setNodes] = useState<FileTreeNode[]>([]);
  const [truncated, setTruncated] = useState(false);
  const [onlyChanged, setOnlyChanged] = useState(false);
  const [collapsedDirs, setCollapsedDirs] = useState<Record<string, boolean>>({});
  const [selectedPath, setSelectedPath] = useState<string | null>(null);
  const [fileContent, setFileContent] = useState<FileContentResponse | null>(null);
  const [loadingTree, setLoadingTree] = useState(false);
  const [loadingFile, setLoadingFile] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const loadTree = useCallback(async () => {
    setLoadingTree(true);
    setError(null);
    try {
      const res = await getWorkItemFiles(workItemId);
      setNodes(res.nodes ?? []);
      setTruncated(res.truncated);
    } catch (err) {
      setError(err instanceof Error ? err.message : "加载目录树失败");
    } finally {
      setLoadingTree(false);
    }
  }, [workItemId]);

  const openFile = useCallback(
    async (relPath: string) => {
      setSelectedPath(relPath);
      setLoadingFile(true);
      setError(null);
      try {
        const res = await getWorkItemFileContent(workItemId, relPath);
        setFileContent(res);
      } catch (err) {
        setError(err instanceof Error ? err.message : "读取文件失败");
      } finally {
        setLoadingFile(false);
      }
    },
    [workItemId],
  );

  useEffect(() => {
    setSelectedPath(null);
    setFileContent(null);
    void loadTree();
  }, [workItemId, loadTree]);

  useEffect(() => {
    void loadTree();
    if (selectedPath) {
      void openFile(selectedPath);
    }
  }, [refreshKey, loadTree, openFile, selectedPath]);

  function toggleDir(path: string) {
    setCollapsedDirs((prev) => ({
      ...prev,
      [path]: !prev[path],
    }));
  }

  function renderNodes(list: FileTreeNode[], depth: number) {
    return list.map((node) => {
      const isCollapsed = Boolean(collapsedDirs[node.path]);
      const testId = `file-tree-item-${node.path}`;
      if (node.isDir) {
        return (
          <div key={node.path}>
            <button
              type="button"
              className="tree-row"
              data-testid={testId}
              style={{ paddingLeft: `${8 + depth * 14}px` }}
              onClick={() => toggleDir(node.path)}
            >
              <span className="tree-icon">{isCollapsed ? "▸" : "▾"}</span>
              <span className="tree-name">{node.name}/</span>
              {node.changed && <span className="tree-badge-mod">M</span>}
            </button>
            {!isCollapsed && node.children && node.children.length > 0 && (
              <div>{renderNodes(node.children, depth + 1)}</div>
            )}
          </div>
        );
      }

      return (
        <button
          key={node.path}
          type="button"
          className={`tree-row ${selectedPath === node.path ? "selected" : ""}`}
          data-testid={testId}
          style={{ paddingLeft: `${8 + depth * 14}px` }}
          onClick={() => void openFile(node.path)}
        >
          <span className="tree-icon">·</span>
          <span className="tree-name">{node.name}</span>
          {node.changed && <span className="tree-badge-mod">M</span>}
        </button>
      );
    });
  }

  const displayedNodes = onlyChanged ? filterChangedNodes(nodes) : nodes;

  return (
    <section className="panel" data-testid="file-tree-panel">
      <div className="panel-header">
        <div style={{ display: "flex", alignItems: "center", gap: 8 }}>
          <h3 className="panel-title">工作区文件目录树</h3>
          {truncated && <span className="pill warn">已截断前 500 项</span>}
        </div>
        <div className="actions-row" style={{ marginTop: 0 }}>
          <label className="tree-filter-toggle">
            <input
              type="checkbox"
              data-testid="toggle-only-changed"
              checked={onlyChanged}
              onChange={(e) => setOnlyChanged(e.target.checked)}
            />
            <span>仅看改动</span>
          </label>
          <button
            type="button"
            className="btn"
            data-testid="btn-refresh-tree"
            disabled={loadingTree}
            onClick={() => void loadTree()}
          >
            {loadingTree ? "刷新中..." : "刷新"}
          </button>
        </div>
      </div>

      {error && (
        <div className="error-banner" style={{ marginBottom: 10 }}>
          {error}
        </div>
      )}

      <div className="tree-split">
        <div className="tree-sidebar" data-testid="file-tree-list">
          {displayedNodes.length === 0 ? (
            <div className="muted" style={{ padding: 10, fontSize: 12 }}>
              {loadingTree ? "扫描工作区..." : "暂无可展示文件"}
            </div>
          ) : (
            renderNodes(displayedNodes, 0)
          )}
        </div>

        <div className="tree-preview">
          {loadingFile ? (
            <div className="muted" style={{ fontSize: 12 }}>
              读取文件内容...
            </div>
          ) : fileContent ? (
            <>
              <div className="tree-preview-header">
                <code data-testid="file-preview-path">{fileContent.path}</code>
                <span className="muted" style={{ fontSize: 12 }}>
                  {fileContent.size} bytes
                  {fileContent.truncated ? "（已截断）" : ""}
                </span>
              </div>
              <pre className="code-block" data-testid="file-content-preview">
                {fileContent.content}
              </pre>
            </>
          ) : (
            <div className="muted" style={{ fontSize: 12 }}>
              点击左侧文件查看源码预览
            </div>
          )}
        </div>
      </div>
    </section>
  );
}
