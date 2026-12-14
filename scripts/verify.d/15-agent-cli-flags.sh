#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

TMP_HOME="$(mktemp -d "${TMPDIR:-/tmp}/ouroboros-cli-check.XXXXXX")"
trap 'rm -rf "$TMP_HOME"' EXIT

python3 - "$TMP_HOME" <<'PY'
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path

tmp_home = sys.argv[1]
root = Path(".")
agent_dir = root / "backend/internal/agent"

def extract_long_flags(go_file: Path) -> set[str]:
    text = go_file.read_text(encoding="utf-8")
    flags: set[str] = set()
    # Extract string literals inside BuildSpecArgs / BuildCodingArgs functions.
    for fn_match in re.finditer(r"func \(a \*\w+\) Build(?:Spec|Coding)Args\b.*?^\}", text, re.S | re.M):
        body = fn_match.group(0)
        for lit in re.findall(r'"(--[a-zA-Z0-9-]+)"', body):
            flags.add(lit)
    return flags

env = dict(os.environ)
env["HOME"] = tmp_home

def run_help(cmd: list[str]) -> str:
    proc = subprocess.run(cmd, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=15)
    return proc.stdout

errors: list[str] = []
checked: list[str] = []

checks = [
    ("claude", agent_dir / "claude.go", ["claude", "--help"]),
    ("codex", agent_dir / "codex.go", ["codex", "exec", "--help"]),
    ("pi", agent_dir / "pi.go", ["pi", "--help"]),
]

for name, go_path, help_cmd in checks:
    flags = sorted(extract_long_flags(go_path))
    if not flags:
        errors.append(f"{name}: failed to extract any --flags from {go_path}")
        continue
    if shutil.which(name) is None:
        continue
    help_text = run_help(help_cmd)
    missing = [f for f in flags if f not in help_text]
    if missing:
        errors.append(f"{name}: unsupported flags in {go_path} relative to `{ ' '.join(help_cmd) }`: {missing}")
    else:
        checked.append(f"{name}({','.join(flags)})")

dsh_flags = sorted(extract_long_flags(agent_dir / "dsh.go"))
if not dsh_flags:
    errors.append("dsh: failed to extract any --flags from dsh.go")
elif shutil.which("dsh") is not None:
    dsh_bin = Path(shutil.which("dsh") or "").resolve()
    bootstrap = (
        'import { pathToFileURL } from "node:url"; '
        'const [mod, ...rest] = process.argv.slice(1); '
        'process.argv = ["node", "dsh", ...rest]; '
        'const m = await import(pathToFileURL(mod).href); '
        'await m.runCli();'
    )
    dsh_help = run_help(["node", "--input-type=module", "-e", bootstrap, str(dsh_bin), "--profile", "headless", "--help"])
    dsh_launcher_help = run_help(["node", "--input-type=module", "-e", bootstrap, str(dsh_bin), "--help"])
    dsh_corpus = dsh_launcher_help + "\n" + dsh_help
    missing = [f for f in dsh_flags if f not in dsh_corpus]
    if missing:
        errors.append(f"dsh: flags {missing} not found in dsh headless/launcher --help")
    else:
        checked.append(f"dsh({','.join(dsh_flags)})")

if errors:
    for err in errors:
        print("agent-cli-flags error:", err, file=sys.stderr)
    sys.exit(1)

print("agent-cli-flags ok:", "; ".join(checked) if checked else "no local binaries installed")
PY
