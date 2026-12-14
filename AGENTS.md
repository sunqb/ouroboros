# AGENTS.md

## 怎么跑

- 构建：`make build`（等价于 `cd backend && go build -o bin/ouroboros ./cmd/ouroboros` 与 `cd web && npm run build`）
- 测试：`make test`（等价于 `cd backend && go test -race ./...` 与 `cd web && npx tsc --noEmit`）
- 启动：`make dev`（自动加载 `ouroboros.json`，默认监听 `http://127.0.0.1:8080`；配置优先级：`代码默认值 → -config/OUROBOROS_CONFIG/./ouroboros.json → OUROBOROS_* 环境变量 → 显式 CLI 参数`，也可直接在 Web 页面顶部热切换 `OUROBOROS_AGENT_ADAPTER=claude|codex|pi|dsh|mock`）
- 验证：`bash scripts/verify.sh`（全绿才算完成；不要用「构建通过」或 `verify.sh --quick` 代替）；真实 Agent 闭环验收：`make verify-real`（默认使用 `pi` 真实跑通完整项目，可传 `OUROBOROS_REAL_AGENT=dsh`）
- 完整 verify 较久时，在后台跑并把日志落到文件，例如 `mkdir -p logs && bash scripts/verify.sh >logs/verify.log 2>&1`

## 目录

- `contracts/`：Contract-First OpenAPI 3.1 共享契约（单一事实源）
- `backend/`：Go 1.24 零第三方依赖控制面后端（状态机、持久化存储、Git Merge Gate、SandboxDriver、AgentAdapter、Ephemeral Preview、HTTP/SSE 服务）
- `web/`：React + TypeScript 严格模式控制面工作台，构建产物输出到 `web/dist/`
- `docs/features.md`：用户视角功能地图，改功能先改这张表
- `docs/corrections.md`：纠正（含 agent 自己反复踩到的错）→ 已强制检查的对照表
- `docs/sstack/playbooks/`：poteto 流程操作手册（接管、纠正闭环、新建项目、验收复核）
- `specs/`：核心状态机 TLA+ 形式化模型（已启用 `.sstack/require-tlc`）
- `scripts/verify.sh`：唯一验收入口；扩展钩子放 `scripts/verify.d/`（契约同步、Go 校验、Web 校验、`ego-browser` UI 走查）

## 自动执行（不要把这些步骤推给人类）

- 用户一旦纠正你，或你自己反复踩到同一个错，立即把纠正写成确定性检查（lint / 测试 / 类型 / 边界规则），先让 verify 因这条检查失败，再修代码直到全绿，并在 `docs/corrections.md` 留一行对照。不要等人类再说一次，不要创建 `LESSONS.md`。
- 在声称完成、可以合并或已经修好之前，必须自己跑完整的 `bash scripts/verify.sh`，并把输出作为证据。构建通过或 `--quick` 通过不等于完成。
- 能写成检查的规则不要写进本文件。本文件只保留判断原则和上面的自动循环。
- 对照 `docs/features.md` 的可观察预期验证。少写注释。
- 纯逻辑的 reducer / 状态机要有单元测试；UI 走查不能代替。
- UI 走查前必须先构建，或确认产物新于源码。不要用已发布的包或陈旧产物过关。
- 若有形式化模型：改到被建模的流程时，先更新 `spec/` 或 `specs/` 里的模型，再改代码；`bash scripts/verify.sh` 必须跑 TLC。
- 项目已接入 sstack 时，可用 `/sstack-prompt` 复述目标、改深提示词、采访或提出更狠的目标。

## 形式化验证

- 已建立 `specs/TaskLifecycle.tla` 与 `specs/TaskLifecycle.cfg`，并启用 `.sstack/require-tlc`（由全局 `tlc` 在 `scripts/verify.sh` 必跑），对应 `backend/internal/workflow` 状态机实现。修改工单生命周期、审批闸门、预览与沙箱租约或合并幂等语义时，必须先更新 `specs/TaskLifecycle.tla` 并跑绿 TLC，再修改业务代码。

## UI 走查

- 已接入 `scripts/verify.d/50-e2e-ego.sh` 并启用 `.sstack/require-e2e`。走查先校验 `backend/bin` 与 `web/dist` 产物新鲜度（`scripts/check-artifact-fresh.sh`），随后自动拉起本地控制面、示例 Git 裸仓并使用 `ego-browser`（遵循 `ego-browser skill`）走通「表单校验 → 方案审批 → 自动门禁重试 → 真实预览访问 → 打回重做 → Merge Gate 合并 → 预览销毁回收」闭环，截图落盘到 `artifacts/evidence/`。缺 `ego-browser` 时返回退出码 `78` 并触发必跑失败。
