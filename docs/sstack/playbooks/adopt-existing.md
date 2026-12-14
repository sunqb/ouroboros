人类对 agent 说「用 sstack 的 poteto 流程接管这个项目」即可。下面是 agent 执行 adopt 时的要点。

# 已有项目接入 poteto flow

`sstack-init` **不会覆盖已有文件**，也不会复制与已有配置同类的文件（例如已有 `eslint.config.js` 时不会再放一份 `eslint.config.mjs`）。重复运行是安全的。

已有项目的原则是**先记基线，不大修**：

- 第一次 `bash scripts/verify.sh` 的输出就是基线。把 passed / skipped / failed 记进报告。预先存在的失败不要在接管当轮里整仓大修；只修 init 引入的问题，以及把已有检查接到 verify 这种小改动。
- 不要声称「已完成 / 全绿」，除非这一次完整 verify 确实全绿。
- 项目已有冒烟脚本时，做成 `scripts/verify.d` 钩子（文件名含 `e2e` / `smoke`，或写 `# sstack-satisfies: e2e`）即可满足 `.sstack/require-e2e`，不要分叉 `verify.sh`。走查前必须先构建或确认产物新于源码。
- 纯逻辑 reducer / 状态机应补单元测试，不要只靠走查。
- 完整 verify 较久时在后台跑、日志落盘；`--quick` 只用于迭代。
- 接管后的 `.agents/skills/` 与 `.claude/skills/` 是指向 sstack 上游的 symlink，含 `/sstack-prompt`。

1. `sstack-init /path/to/project --flow poteto`（可省略 `--preset`，存在 `package.json`、`pyproject.toml` / `requirements.txt`、`pom.xml` / `build.gradle(.kts)` 或 `go.mod` 时会自动检测；两种或以上语言信号同时存在则必须显式指定）。
2. 查看输出里的 `skip:`：已有的 `AGENTS.md`、eslint 或 tsconfig 不会被替换或再复制一份同类配置。把模板里仍然有用的段落手工合并进去。
3. 确认项目根出现 `scripts/verify.sh`。若你已有同名脚本，把 sstack 的探测步骤并入现有脚本，或把旧逻辑做成 `scripts/verify.d/` 钩子。
4. 用 `docs/features.md` 梳理当前用户可见行为，先覆盖最容易回归的路径。
5. 把你已经在执行的类型检查、lint、测试命令接到 verify（`npm run typecheck` / `npm run lint` / `pytest` 等会被自动发现）。
6. 先跑一次完整的 `bash scripts/verify.sh` 记下基线；再补上你真正需要的工具，而不是一次性打开所有 addon。
