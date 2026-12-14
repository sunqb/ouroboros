# 功能地图

从**用户视角**列出每个功能。实现、审查和 `verify` 都对照这张表，而不是对照内部函数名。

| 功能 | 谁、在什么场景 | 操作步骤 | 可观察的预期 | 验证方式 |
| --- | --- | --- | --- | --- |
| 常用项目仓库管理（Project Registry） | 团队成员管理高频复用的本地或远程代码仓 | 点击顶栏「项目仓库」打开弹窗 → 填写项目名称、仓库地址、默认分支并保存；建单时下拉点选；不需要时点击「删除」 | 列表实时显示已注册仓库（校验本地路径/初始化选项）；建单弹窗下拉可直接填充路径、分支与自动初始化开关；点击删除即移除记录 | Store/Orchestrator/API 单测；`ego-browser` UI 走查（增、用、删） |
| 创建需求工单与表单校验 | 开发者或产品在自带 Web 页面发起新任务 | 点击右上角「+ 新建工单」弹窗 → 复用常用项目或输入本地目录/裸仓/远程 URL → 填写标题与需求 → 选择「先审方案 (gated)」或「全自动直通 (auto)」→ 提交 | 缺必填项或路径无效时拒绝提交并在弹窗提示错误；普通本地目录或 0-commit 仓自动初始化后进入生命周期，新工单自动出现于队列并选中（`source.kind = web`） | `TestEnsureRepoReadyAutoInitPlainDirAndEmptyGitRepo`；API 单测；`ego-browser` UI 走查 |
| 方案审批闸门（Approval Gate） | 「先审方案」模式下用户确认改造计划 | 打开状态为 `SpecPending` 的工单 → 查看 AI 生成计划（若生成失败则查看错误提示）→ 点击「批准方案并开始编码」或「取消」 | 未点击批准前绝不启动编码容器；若 `GenerateSpec` 失败页面明确提示根因（而非永久显示生成中）；点击「批准」后启动编码；点击「取消」则终止 | `specs/TaskLifecycle.tla`（`GatedRequiresSpecApproval`）；状态机单测；`ego-browser` UI 走查 |
| 隔离容器编码、自动门禁重试与静默拦截 | 工单进入编码与自动验证阶段 | 观察「执行日志」或等待阶段流转 | Control Plane 经 `SandboxDriver` 与 `AgentAdapter`（`claude`/`codex`/`pi`/`dsh`/`mock`）在隔离工作区修改代码（兼容 Agent 自行 `git commit` 与工作树未提交改动），并跑仓库门禁；`dsh` 在 headless 下自动复用本机已存凭据；失败自动带错回炉重试至上限；真正 0 改动（含空提交）或 CLI 错误提取真实诊断原因转 `Blocked` | `specs/TaskLifecycle.tla`；`TestDSHHeadlessCredentialsPatchAndTurnEndErrorDiagnostics`；`TestCommitOrAcceptNewCommitsSupportsAgentSelfCommitAndRejectsEmpty`；`TestOrchestratorRejectsNoOpAgentAndSupportsRerunDeleteAndProjects`；`ego-browser` UI 走查（`[fail-once]`） |
| 阻塞诊断、人工恢复与失败终结（Blocked Recovery） | 任务受阻挂起待人工排查或止损 | 查看 `Blocked` 面板展示的完整失败根因与最近失败步骤 → 在面板内选择/保留 Agent 并输入修复指引点「补充说明并恢复执行」、或点「重跑」、或点「终止为失败」 | 面板清晰展示真实 CLI 错误（如 `MISSING_CREDENTIAL` 等）与容器释放状态；恢复时同步刷新 `agentAdapter` 并清空旧错重新编码至通过；点「终止为失败」进入终态 `Failed` | `TestOrchestratorBlockedUnblockAgentSwitchMarkFailedAndRerun`；`ego-browser` UI 走查（恢复闭环与终止失败） |
| 临时预览验收与打回重做（Ephemeral Preview） | 门禁全绿后产品或开发者在网页验收效果 | 打开 `ReviewPending` 工单 → 点击临时预览链接打开真实预览页并查看截图与 Diff → 填写评审意见并点击「打回重做」 | 门禁全绿后拉起独立临时预览服务与截图；点击「打回重做」立即销毁旧预览实例并带着评审意见重新编码迭代，Diff 与预览内容同步更新 | `specs/TaskLifecycle.tla`（`PreviewMatchesVerifiedHead`）；`TestOrchestratorGatedFullFlowWithRetryFeedbackAndIdempotentMerge`；`ego-browser` UI 走查 |
| 受保护合并门禁与全自动直通（Merge Gate） | 验收通过或全自动模式下代码合入目标分支 | `gated` 在 `ReviewPending` 点击「批准并合并」；`auto` 门禁通过自动触发 | `gated` 校验精确 `verifiedSha` 并幂等合入目标分支；`auto` 跳过 `ReviewPending` 直接经 Merge Gate 合入至 `Done`（绝不进入 `ReviewPending`）；支持裸仓与干净本地非裸仓（忽略 `.DS_Store`）；终态强制销毁沙箱与预览 | `specs/TaskLifecycle.tla`（`NoMergeWithoutVerifiedApproval`、`IdempotentMerge`、`NoResourceLeakOnTerminal`、`SandboxLeaseOnlyInCoding`、`AutoNeverEntersReviewPending`）；`TestOrchestratorAgentSelfCommitAdvancesToDoneAndMergesIntoTargetRepo`；`ego-browser` UI 走查 |
| 工单重跑、取消与删除运维 | 从异常/取消/完成工单快速重建或清理工单 | 在任意工单详情右上角或 `Blocked` 面板点击「重跑」；非终态点击「取消」；任意状态点击「删除」 | 「重跑」以当前活动 Agent 克隆原需求建新工单并自动复位队列筛选高亮新工单；「取消」置为 `Canceled` 并即时回收沙箱与预览；「删除」清理记录与工作区目录 | `TestOrchestratorBlockedUnblockAgentSwitchMarkFailedAndRerun`；`TestOrchestratorAutoModeCancelAndCrashRecovery`；`ego-browser` UI 走查 |
| 队列检索筛选与运行期热切换 Agent | 运维或用户在多任务队列定位工单与切换模型引擎 | 在左侧输入关键词搜索或切换 5 个状态筛选标签；编辑 `ouroboros.json` 重启，或顶栏切换 `Agent` 下拉框 | 搜索与状态筛选实时收敛队列列表；顶栏切换 `Agent` 即时热更新后端适配器并持久化写回 `ouroboros.json`；与启动优先级一致 | 配置与热切换单测；`ego-browser` UI 走查（切换持久化 + 搜索筛选） |
| 步骤级追踪与工作区目录树源码预览 | 在审批或排查期间查看执行细节与工作区代码 | 切到「执行日志」展开步骤卡片并查看实时日志流；切到「代码与目录树」切换「仅看改动」并点击文件预览，或查看 Diff | 步骤卡片可展开查看真实 `$ command`、退出码、耗时与截断前完整输出；目录树标注改动文件 `M`、支持「仅看改动」过滤，点击文件在右侧只读预览源码（拦截路径穿越） | 目录树与防穿越单测；`ego-browser` UI 走查（步骤展开 + 仅看改动 + 文件预览） |
| 工单类型区分与父子工单体系（功能迭代 / Bug 自动修复子工单） | 区分正常功能迭代与 Bug 修复，或基于已有工单开启子工单自动修复/迭代 | 建单或基于已有工单点「+ 子工单」/「+ 功能迭代子工单」/「+ Bug 自动修复子工单」→ 选择类型 `feature` 或 `bugfix`（子工单选 Bug 修复默认启用全自动 `auto`）→ 仅填本次改动或 Bug 说明提交；在队列按「全部类型 / 仅功能 / 仅 Bug」筛选，或点关联父/子工单双向跳转 | `itemType` 明确区分 `feature` 与 `bugfix` 并带类型徽标；`bugfix` 子工单默认全自动直通完成并注入根因修复 Prompt 约束；详情页支持父 ↔ 子工单双向点击跳转与关联子工单列表 | `TestOrchestratorFollowUpFromCompletedWorkItemBuildsOnMergedCode`；`ego-browser` UI 走查（类型区分 + Bug 自动修复子工单 + 父子跳转 + `07-followup-modal.png`） |
| 交付截图与真实浏览器运行图（Delivery Artifacts） | `gated` 或 `auto` 工单全部完成（`Done`）后查验程序运行界面与功能截图 | 打开任意 `Done` 工单的详情页或「临时预览与门禁」标签 → 查看「交付截图与功能运行图」画廊 → 点击任意缩略图放大预览或在新窗口打开 | `Done` 时默认使用 `ego-browser` 截取真实渲染 PNG 快照（`runtime_preview`）与工作区 `docs/screenshots/` 功能运行图（`workspace_screenshot`），不额外保留运行态容器/端口；若项目无 Web 界面或截图工具不可用/失败，不阻塞 `Done`，降级为轻量 SVG 摘要并在画廊显式展示降级标记与原因（可观测降级） | `TestPreviewEgoDefaultAndObservableDegradation`；`TestOrchestratorRootBugfixDefaultAutoAndDegradedArtifactNote`；`ego-browser` UI 走查（`08-done-artifacts.png`） |
| 分区串行优先级队列与并发控制（Queue & Concurrency） | 多工单同时提交或服务重启恢复排队任务 | 提交同仓库/同分支或超全局并发上限（默认 `maxConcurrency=2`）的工单 → 在左侧「排队中」查看序号与优先级 → 点击「置顶插队」或「取消排队」；或重启服务观察恢复 | 工单先入 `Queued`（无沙箱/预览占用）；按 `repoUrl + targetBranch` 分区严格串行（前序未终结含 `SpecPending`/`ReviewPending`/`Blocked` 时后续保持 `Queued`）；`bugfix` 自动优先于 `feature`（同级 FIFO），支持人工「置顶插队」与「取消排队」；服务重启后原 `Queued` 工单自动恢复调度 | `specs/QueueScheduler.tla`、`specs/TaskLifecycle.tla`（`QueuedHasNoResources`）；`TestOrchestratorPartitionedPriorityQueueCancelPromoteAndRestart`；`TestOrchestratorGlobalMaxConcurrencyAndDynamicIncrease`；`ego-browser` UI 走查（`09-queue-priority-cancel.png`） |
| 可选 Docker 容器沙箱隔离与 Fail-Fast 拦截 | 在配置、启动参数或顶栏切换 `docker` 沙箱执行项目构建/验证 | 在 `ouroboros.json`、环境变量、Settings API 或顶栏切换 `Sandbox=docker`（可配镜像/内存/CPU 上限）→ 触发门禁验证 | Agent CLI 继续复用宿主机凭据操作隔离工作区，所有项目构建/验证命令在 `--network none` 与资源受限 Docker 容器内运行；若选 `docker` 时守护进程未启动或镜像异常，立即进 `Blocked` 展示真实报错（Fail-Fast），绝不静默回退到本机 `local` | `specs/TaskLifecycle.tla`（`VerifySandboxBlocked`）；`TestDockerDriverBuildRunArgs` / `TestDockerDriverFailFastAndExitClassification`；`TestOrchestratorDockerSandboxFailFastBlockedWithoutLocalFallback`；`make verify-docker` / `scripts/verify.d/40-docker-sandbox.sh` |
| 根 Bug 单默认自动修复（Root Bugfix Auto） | 直接在顶层新建 Bug 修复工单 | 点击「+ 新建工单」→ 将工单类型切到「Bug 修复 (`bugfix`)」→ 提交（仍可手动切回 `gated`） | 顶层新建 `bugfix` 工单默认选中 `auto` 模式并注入根因定位与最小修复 Prompt 约束，门禁全绿后直通 Merge Gate 合入 `Done` | `TestOrchestratorRootBugfixDefaultAutoAndDegradedArtifactNote`；`TestSpecAndCodingPromptBugfixInstructions`；`ego-browser` UI 走查 |

## 三期扩展边界（暂未实现）

- 需求入口将通过 `SourceAdapter` 接入飞书文档、Google Docs，复用同一 `Work Item` 模型与状态机。
- 飞书 / 钉钉群通知与多端告警推送将在三期按配置接入。
- 交付链路将在现有自动合并之后扩展直连发布、健康检查与一键回滚能力。

## 证据索引

| 功能 | 证据位置 | 生成方式 |
| --- | --- | --- |
| 方案审批闸门（SpecPending） | `artifacts/evidence/01-spec-pending.png` | `bash scripts/verify.sh` |
| 自动重试通过与预览就绪（ReviewPending） | `artifacts/evidence/02-review-pending.png` | `bash scripts/verify.sh` |
| 独立临时预览页面（Ephemeral Preview） | `artifacts/evidence/03-ephemeral-preview.png` | `bash scripts/verify.sh` |
| Merge Gate 合并完成（Done） | `artifacts/evidence/04-merged-done.png` | `bash scripts/verify.sh` |
| 工作区文件目录树与源码预览 | `artifacts/evidence/05-file-tree-preview.png` | `bash scripts/verify.sh` |
| 阻塞诊断与恢复面板（Blocked Recovery） | `artifacts/evidence/06-blocked-recovery.png` | `bash scripts/verify.sh` |
| 基于已完成工单继续迭代弹窗 | `artifacts/evidence/07-followup-modal.png` | `bash scripts/verify.sh` |
| 完成态交付截图与功能运行图画廊 | `artifacts/evidence/08-done-artifacts.png` | `bash scripts/verify.sh` |
| 分区优先级队列、置顶插队与排队取消 | `artifacts/evidence/09-queue-priority-cancel.png` | `bash scripts/verify.sh` |

## 维护

- 新增功能：先加一行，再实现，再补验证方式。
- 删除功能：删掉对应行和不再有意义的检查。
- 并发、容量、重试、投递语义等关键流程，优先考虑 TLA+ 或性质测试，而不是只写一条 happy-path。

## 模型与代码的对应

| 流程 | 模型 | 对应代码 | 检查什么 |
| --- | --- | --- | --- |
| 工单生命周期、审批闸门、容器/预览租约、自动重试与幂等合并 | `specs/TaskLifecycle.tla`（配置：`specs/TaskLifecycle.cfg`） | `backend/internal/workflow` | `GatedRequiresSpecApproval`、`NoMergeWithoutVerifiedApproval`、`IdempotentMerge`、`NoResourceLeakOnTerminal`、`QueuedHasNoResources`、`SandboxLeaseOnlyInCoding`、`PreviewMatchesVerifiedHead`、`AutoNeverEntersReviewPending` 与无非终态死锁 |
| 分区串行优先级调度队列与全局并发控制 | `specs/QueueScheduler.tla`（配置：`specs/QueueScheduler.cfg`） | `backend/internal/orchestrator` | `PartitionMutualExclusion`、`GlobalConcurrencyBound`、`NonQueuedHasNoPriority`、`ActiveSlotBound` |
