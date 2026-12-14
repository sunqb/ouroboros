# Ouroboros

Ouroboros 是一个 **Web 驱动的自治研发控制面（Autonomous Coding Control Plane）**。通过统一的工作台管理需求工单、方案审批闸门、隔离编码与确定性门禁重试、临时预览验收以及受保护的幂等合入（Merge Gate），让研发任务从需求提交到代码合并、运行证据归档形成完整闭环。

## 核心能力

- **双执行模式**：
  - `gated`（先审方案 + 预览审批）：生成修改计划停在 `SpecPending` 待人工批准，编码门禁通过后拉起独立临时预览环境与截图，支持填写意见「打回重做」或确认后经 Merge Gate 合并。
  - `auto`（全自动直通）：跳过人工方案审批与人工预览确认，确定性门禁全绿后直接由 Merge Gate 合并到目标分支并进入 `Done`（不会停在 `ReviewPending`）。
- **分区串行优先级队列与并发控制**：
  - 所有工单统一先入 `Queued`（不提前占用沙箱/预览资源），按 `repoUrl + targetBranch` 分区严格串行（前序未终结时同分区后续保持排队），跨仓库/分支受全局 `maxConcurrency`（默认 `2`）并行调度。
  - `bugfix` 自动优先于 `feature`（同级 FIFO），支持前端/API「置顶插队（`/prioritize`）」与「取消排队」，服务重启后自动恢复 `Queued` 队列。
- **可选 Docker 容器沙箱隔离（Fail-Fast）**：
  - 支持在配置、启动参数、Settings API 或顶栏即时切换 `sandboxDriver=local|docker`（可配 `dockerImage` / `dockerMemory` / `dockerCpus`）。
  - Agent CLI 继续复用宿主机凭据操作隔离工作区，所有项目构建/验证命令在 `--network none` 与资源受限 Docker 容器内运行；Docker 守护进程或镜像异常时立即进 `Blocked`（Fail-Fast，绝不静默降级到 `local`）。
- **工单类型与根 Bug 单默认自动修复**：
  - 区分 `feature`（功能迭代）与 `bugfix`（Bug 修复）；无论是顶层新建还是基于已有工单开启子工单，选择 `bugfix` 均默认选中 `auto` 模式（仍可手动切回 `gated`）并自动注入根因定位与回归验证 Prompt 约束。
  - `Done` 状态提供一键「+ 功能迭代子工单」与「+ Bug 自动修复子工单」，支持父 ↔ 子工单双向点击跳转与队列按状态（含「排队中」）、类型、关键词筛选。
- **多 Agent 适配器与运行期热切换**：
  - 内置 `claude`（Claude Code）、`codex`、`pi`、`dsh` 四种真实编码 CLI 及离线测试用 `mock`。
  - 支持在 Web 顶栏与阻塞恢复面板即时热切换活动 Agent，并自动持久化写回 `ouroboros.json`。`dsh` 在 `headless` 模式下会自动检测并复用本机 `$DSH_HOME/.credentials.yaml`（或 `~/.dsh/.credentials.yaml`）。
- **Git 隔离工作区与受保护 Merge Gate**：
  - 每条工单在独立的 `ouroboros/<id>` 工作分支与工作区目录中开发，避免污染目标仓工作树。
  - 支持裸仓、远程仓库及本地非裸工作仓（可自动初始化普通本地目录或 0-commit 仓库，并容错 macOS `.DS_Store`）；兼容 Agent 自行 `git commit` 与工作树未提交改动，拦截真正 0 改动的静默空跑。
  - Merge Gate 严格核验已验证的 `verifiedSha` 并保证 `mergeCount == 1` 幂等，合并完成后强制回收沙箱与临时预览。
- **全过程可观测与交付证据归档**：
  - 实时 SSE 事件流与日志流、步骤级执行追踪（`StepTracePanel`，可展开查看真实命令、退出码、耗时与输出）、工作区目录树（支持「仅看改动」与只读源码预览）与代码 Diff。
  - 工单 `Done` 后默认通过 `ego-browser` 自动抓取「运行时真实浏览器截图（`runtime_preview.png`）」与工作区 `docs/screenshots/` / `screenshots/` / `artifacts/` 产出的功能运行图（`workspace_screenshot`），支持画廊缩略图与 Lightbox 大图预览；若项目无 Web 界面或截图失败，走**可观测降级**生成轻量 SVG 摘要并显式标注降级原因。
- **形式化验证与 Contract-First 工程约束**：
  - 使用 `specs/TaskLifecycle.tla` 与 `specs/QueueScheduler.tla` 对生命周期、资源租约、分区串行队列与并发上限建立形式化模型，并由 TLC 校验全部安全不变量。
  - 以 `contracts/openapi.yaml` 作为前后端共享契约单一事实源，配套 `docs/features.md`（功能地图）与 `docs/corrections.md`（纠正→检查对照表）。

## 技术栈

- **后端（`backend/`）**：Go 1.24 零第三方依赖标准库控制面（状态机、持久化存储、GitOps、SandboxDriver、AgentAdapter、Ephemeral Preview、HTTP/SSE 服务）。
- **前端（`web/`）**：React 19 + TypeScript 严格模式 + Vite 控制面工作台，构建产物输出至 `web/dist/` 由后端统一托管。

## 快速开始

### 环境要求

- Go 1.24+
- Node.js 20+ / npm
- Git
- 可选扩展：
  - 编码 CLI：`claude`、`codex`、`pi`、`dsh`（离线开发或验证可直接用 `mock`）
  - 真实浏览器截图与 E2E 走查：`ego-browser`
  - 形式化模型校验：`tlc`（TLA+ Tools）
  - 容器化沙箱：`docker`

### 安装依赖与启动

```bash
# 1. 安装前端依赖
cd web && npm install && cd ..

# 2. 构建后端二进制（backend/bin/ouroboros）与前端产物（web/dist/）
make build

# 3. 启动控制面（自动加载 ./ouroboros.json，默认监听 http://127.0.0.1:8080）
make dev
```

启动后在浏览器访问 `http://127.0.0.1:8080`。控制面在 `ego-browser` 可用时会自动抓取完成态真实网页 PNG 截图；若仅需无头 SVG 摘要可设 `OUROBOROS_PREVIEW_SCREENSHOT_CMD=off`。

## 配置说明

配置加载优先级：**代码默认值 → `-config` / `OUROBOROS_CONFIG` / `./ouroboros.json` → `OUROBOROS_*` 环境变量 → 显式 CLI 参数**。

默认仓库根目录提供 [ouroboros.json](ouroboros.json)：

```json
{
  "addr": "127.0.0.1:8080",
  "dataDir": ".ouroboros-data",
  "webDir": "./web/dist",
  "sandboxDriver": "local",
  "agentAdapter": "dsh",
  "dockerImage": "alpine:3.20",
  "dockerMemory": "1g",
  "dockerCpus": "1",
  "maxConcurrency": 2,
  "dshProfile": "headless"
}
```

### 常用环境变量与 CLI 参数

| 配置项 | 环境变量 | CLI 参数 | 说明 |
| --- | --- | --- | --- |
| 配置文件路径 | `OUROBOROS_CONFIG` | `-config` | JSON 配置文件路径 |
| 监听地址 | `OUROBOROS_ADDR` | `-addr` | 默认 `127.0.0.1:8080` |
| 运行数据目录 | `OUROBOROS_DATA_DIR` | `-data-dir` | 保存 `state.json`、`workspaces/`、`artifacts/` |
| 前端静态目录 | `OUROBOROS_WEB_DIR` | `-web-dir` | 构建产物目录（默认 `web/dist`） |
| 沙箱驱动 | `OUROBOROS_SANDBOX_DRIVER` | `-sandbox` | `local` 或 `docker` |
| 全局并发上限 | `OUROBOROS_MAX_CONCURRENCY` | `-max-concurrency` | 队列调度最大活跃任务数（默认 `2`，范围 `1..16`） |
| Agent 适配器 | `OUROBOROS_AGENT_ADAPTER` | `-agent` | `claude`、`codex`、`pi`、`dsh` 或 `mock` |
| Docker 镜像/资源 | `OUROBOROS_DOCKER_IMAGE` / `OUROBOROS_DOCKER_MEMORY` / `OUROBOROS_DOCKER_CPUS` | `-docker-image` / `-docker-memory` / `-docker-cpus` | `docker` 驱动镜像与内存/CPU 上限 |
| 模型 / Profile | `OUROBOROS_CLAUDE_MODEL` / `OUROBOROS_CODEX_MODEL` / `OUROBOROS_PI_MODEL` / `OUROBOROS_DSH_PROFILE` | — | 指定各 Agent 模型或 DSH profile |
| 网页截屏命令 | `OUROBOROS_PREVIEW_SCREENSHOT_CMD` | — | 默认自动使用 `ego-browser`；设为 `off` 关闭，或自定义脚本接收 `PREVIEW_URL` 与 `OUTPUT_PATH` |

## 目录结构

```text
.
├── AGENTS.md                 # 构建、运行与 poteto 自动验收规范
├── Makefile                  # build / test / dev / verify 常用目标
├── ouroboros.json            # 运行时默认配置
├── contracts/
│   └── openapi.yaml          # OpenAPI 3.1 共享接口与数据契约
├── specs/
│   ├── TaskLifecycle.tla     # 核心状态机与安全不变量 TLA+ 模型
│   ├── TaskLifecycle.cfg     # Lifecycle TLC 模型检验配置
│   ├── QueueScheduler.tla    # 分区串行优先级调度队列 TLA+ 模型
│   └── QueueScheduler.cfg    # QueueScheduler TLC 模型检验配置
├── backend/                  # Go 1.24 零第三方依赖控制面后端
│   ├── cmd/ouroboros/        # 控制面入口
│   └── internal/             # domain / workflow / store / gitops / sandbox / agent / preview / orchestrator / api
├── web/                      # React + TypeScript 控制面前端工作台
├── docs/
│   ├── features.md           # 用户视角功能地图与证据索引
│   └── corrections.md        # 纠正 → 已强制确定性检查对照表
└── scripts/
    ├── verify.sh             # 唯一完整验收入口
    ├── verify.d/             # 契约对齐、CLI 参数校验、Go/TS 检查、ego-browser 走查钩子
    ├── verify-real-agent.sh  # 真实 Agent（pi / dsh）端到端闭环验收脚本
    └── capture-preview-ego.sh# 基于 ego-browser 的临时预览真实截屏脚本
```

## 测试与验收

```bash
# 运行后端竞态单测与前端类型检查
make test

# 运行完整自动化验收（ShellCheck、TLC 模型校验、契约对齐、CLI flag 校验、Go/TS 编译测试、ego-browser 全功能走查）
bash scripts/verify.sh

# 使用真实 Docker 容器运行沙箱冒烟测试（需本机 Docker 守护进程已启动）
make verify-docker

# 使用真实编码 Agent（默认 pi，可指定 dsh）端到端跑通建仓、编码、门禁与合并闭环
make verify-real
OUROBOROS_REAL_AGENT=dsh bash scripts/verify-real-agent.sh
```

## 规划中（三期扩展边界）

- 需求入口将通过 `SourceAdapter` 接入飞书文档、Google Docs，复用同一 `Work Item` 模型与状态机。
- 飞书 / 钉钉群通知与多端结果提醒。
- 在现有 Merge Gate 自动合并之后扩展发布流水线、健康检查与一键回滚能力。
