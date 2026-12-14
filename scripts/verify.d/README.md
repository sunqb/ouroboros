# verify.d

把可执行钩子放进本目录。`scripts/verify.sh` 会按文件名排序依次执行。

约定：

- 只执行带可执行权限的文件；忽略 `README.md` 与以 `.` 开头的文件。
- **退出码：** `0` 通过；`78`（可用环境变量 `SSTACK_HOOK_SKIP` 覆盖）表示跳过；其他非 0 使整个 verify 失败。
- 缺可选工具时不要 `exit 0` 假装通过，应 `exit 78` 并打印原因。若该钩子满足一项必跑检查（项目里有 `.sstack/require-e2e` 或 `.sstack/require-tlc`，且钩子声明了对应能力），`78` 也算失败。
- 声明能力的方式：文件名含 `e2e` / `smoke`（满足 UI 走查）或 `tla` / `tlc`（满足形式化检查），或在钩子里写一行 `# sstack-satisfies: e2e`（或 `tlc`）。这样项目可以用自己的冒烟脚本满足 `.sstack/require-e2e`，不必分叉 `verify.sh`。
- UI 走查钩子必须先构建，或调用 `scripts/check-artifact-fresh.sh <产物目录> <源码目录...>` 确认产物新于源码。不要拿已经发布的包或陈旧的 `dist/` 过关。
- 迭代可用 `bash scripts/verify.sh --quick` 跳过 UI 走查钩子；完整跑一次才是完成的证据。完整 verify 较久时请在后台跑，并把日志落到文件（例如 `logs/verify.log`）。
- 不要在钩子里再次调用 `scripts/verify.sh`，以免递归。
