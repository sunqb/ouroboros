# 纠正记录

这里只放一张对照表：**一次纠正 → 一条已经强制执行的确定性检查**。纠正包括用户指出的错误，也包括 agent 自己反复踩到的错。

- 不写教训散文，不建 `LESSONS.md`。
- 没有对应检查的条目等于还没落地：要么补检查，要么不要记。
- 检查可以是类型、lint 规则、import 边界、测试名、TLA+ 不变量，或 `scripts/verify.d/` 钩子。
- 检查被删除时，同步删掉该行。

| 日期 | 纠正了什么 | 对应的确定性检查（文件 / 规则 / 测试名） | 状态 |
| --- | --- | --- | --- |
| 2026-12-11 | 非 Playwright 项目下创建 `e2e/` 目录导致 `scripts/verify.sh` 误调 Python `playwright test` 失败 | `scripts/verify.d/10-contract-sync.sh`（存在 `.sstack/require-e2e` 且无 `playwright.config.*` 时禁止存在 `e2e/` 目录，截图统一输出到 `artifacts/evidence/`） | 已强制 |
| 2026-12-11 | 传入尚未 `git init` 的普通本地目录报错被拒，且合并到本地非裸 Git 工作仓会被 `denyCurrentBranch` 拒绝 | `TestEnsureRepoReadyAutoInitPlainDirAndEmptyGitRepo`、`TestProtectedMergeIntoLocalNonBareRepo`、`TestOrchestratorPlainLocalDirAutoInitAndMerge` | 已强制 |
| 2026-12-11 | `auto` 执行模式在门禁通过后停在 `ReviewPending` 未自动合并完成 | `specs/TaskLifecycle.tla`（`AutoNeverEntersReviewPending`）、`TestAutoModeVerifyPassGoesDirectlyToMergingNeverReviewPending`、`TestOrchestratorPlainLocalDirAutoInitAndMerge`、`scripts/verify.d/50-e2e-ego.sh` | 已强制 |
| 2026-12-11 | 硬编码猜测外部 Agent CLI 参数导致 `codex --full-auto` / `claude --max-turns` 与本机版本不兼容 | `scripts/verify.d/15-agent-cli-flags.sh`（解析 4 个适配器 flag 并对照本机 `--help` 离线强检） | 已强制 |
| 2026-12-11 | Sticky 顶栏遮挡按钮点击与 Grid 右栏长内容横向溢出截断 | `scripts/verify.d/10-contract-sync.sh`（CSS `scroll-padding-top`/`scroll-margin-top`/`min-width: 0` 强检）与 `scripts/verify.d/50-e2e-ego.sh`（`scrollWidth <= innerWidth + 1` 运行时断言） | 已强制 |
| 2026-12-11 | 修改 `specs/TaskLifecycle.cfg` 不变量时易遗漏同步 Go 状态机或功能地图 | `scripts/verify.d/10-contract-sync.sh`（校验 `.cfg` 中全部 `INVARIANT` 在 `.tla`、`machine.go`、`docs/features.md` 三端对齐） | 已强制 |
| 2026-12-11 | `dsh` 在 Node 23 下 `import.meta.main` 为空导致 0ms 静默空退出，且 0 文件改动与占位兜底门禁造成假通过 | `TestCommitAllRequireChangesRejectsNoOp`、`TestOrchestratorRejectsNoOpAgentAndSupportsRerunDeleteAndProjects`、`TestFakeProcessExecutionForPiDSHCodexClaude`（`dsh` 零输出报错）、`gitops.CommitAllRequireChanges` | 已强制 |
| 2026-12-11 | `dsh --profile headless` 默认禁用本机已存凭据导致 `MISSING_CREDENTIAL`，且 `turn_end` 错误与 stderr 被吞导致 UI 只显示 `exit status 1` | `TestDSHHeadlessCredentialsPatchAndTurnEndErrorDiagnostics`（验证 `--patch` 启用本机凭据与完整错误提取）、`DSHAdapter.prepareEffectiveAdapter`、`agent.summarizeFailure` | 已强制 |
| 2026-12-11 | `Blocked` 面板无法直接切换 Agent 恢复且重跑在筛选态下不易定位，同时 `50-e2e-ego.sh` 遗漏 `Blocked`/`Unblock`/`MarkFailed`/`Cancel`/`Rerun`/`Search` 等核心功能走查 | `TestOrchestratorBlockedUnblockAgentSwitchMarkFailedAndRerun`、`scripts/verify.d/10-contract-sync.sh`（22 项核心 `data-testid` 防遗漏门禁）与 `scripts/verify.d/50-e2e-ego.sh`（全功能闭环走查） | 已强制 |
| 2026-12-11 | Agent 在隔离工作区完成编码后自行执行 `git commit` 留下干净工作树，被 `CommitAllRequireChanges` 误判为 0 改动阻塞导致停滞且未合入目标仓（且目标仓 `.DS_Store` 误拦本地合并） | `TestCommitOrAcceptNewCommitsSupportsAgentSelfCommitAndRejectsEmpty`、`TestOrchestratorAgentSelfCommitAdvancesToDoneAndMergesIntoTargetRepo`、`TestProtectedMergeIntoLocalNonBareRepo`（`.DS_Store` 容错）、`gitops.CommitOrAcceptNewCommits` | 已强制 |
| 2026-12-11 | 默认配置 `dataDir` 为相对路径（`.ouroboros-data`）导致 `protectedMergeLocalNonBare` 在外部目标仓目录执行 `git fetch` 时报工作区路径不存在 | `TestProtectedMergeLocalNonBareWithRelativeWorkspaceDir`、`TestOrchestratorRelativeDataDirMergesIntoExternalLocalRepo`、`gitops.protectedMergeLocalNonBare` / `orchestrator.New` 绝对路径规范化 | 已强制 |
| 2026-12-11 | 运行时工作区 `.ouroboros-data/workspaces/` 缓存的第三方 Go 模块脚本被 `scripts/verify.sh` 误扫触发 `shellcheck` 失败 | `scripts/verify.sh`（4 处 `find` 剪枝 `./.ouroboros-data`）与 `scripts/verify.d/10-contract-sync.sh`（校验 `./.ouroboros-data` 剪枝不少于 4 处） | 已强制 |
| 2026-12-11 | `CreateWorkItemModal` 常驻挂载依赖 `useEffect` 同步预填表单导致首帧闪烁与预填状态滞后 | `App.tsx` 条件挂载 + `CreateWorkItemModal.tsx` 同步初始化状态，`scripts/verify.d/50-e2e-ego.sh`（打开子工单弹窗立即同步断言 `input-repo-url`/`input-title`/`mode-auto`） | 已强制 |
