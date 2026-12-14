#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

AGENT="${OUROBOROS_REAL_AGENT:-pi}"
TIMEOUT_SECS="${OUROBOROS_REAL_TIMEOUT:-180}"

if ! command -v "$AGENT" >/dev/null 2>&1; then
  echo "real agent CLI not found on PATH: $AGENT" >&2
  exit 1
fi

if [ ! -x backend/bin/ouroboros ]; then
  (cd backend && go build -o bin/ouroboros ./cmd/ouroboros)
fi

TMP_BASE="$(mktemp -d "${TMPDIR:-/tmp}/ouroboros-real-agent.XXXXXX")"
SERVER_PID=""
cleanup() {
  if [ -n "$SERVER_PID" ] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill -TERM "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -rf "$TMP_BASE"
}
trap cleanup EXIT

PROJ_DIR="${TMP_BASE}/real-course-demo"
DATA_DIR="${TMP_BASE}/data"
SERVER_LOG="${TMP_BASE}/server.log"
mkdir -p "$PROJ_DIR" "$DATA_DIR"

PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
BASE_URL="http://127.0.0.1:${PORT}"

env -u OUROBOROS_AGENT_ADAPTER -u OUROBOROS_CONFIG -u OUROBOROS_SANDBOX_DRIVER \
  "${ROOT}/backend/bin/ouroboros" \
  -addr "127.0.0.1:${PORT}" \
  -data-dir "$DATA_DIR" \
  -web-dir "${ROOT}/web/dist" \
  -sandbox local \
  -agent "$AGENT" >"$SERVER_LOG" 2>&1 &
SERVER_PID="$!"

ready=0
for _ in $(seq 1 50); do
  if curl -fsS "${BASE_URL}/api/v1/health" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.2
done
if [ "$ready" -ne 1 ]; then
  cat "$SERVER_LOG" >&2 || true
  echo "ouroboros server failed to become ready" >&2
  exit 1
fi

PAYLOAD="$(python3 - "$PROJ_DIR" <<'PY'
import json, sys
print(json.dumps({
    "title": "极简课程管理系统首页",
    "description": (
        "请在当前仓库根目录下创建两个文件：\n"
        "1. index.html：包含标题“课程管理系统”和一个包含至少 3 门示例课程（课程名称、讲师、学分）的 HTML 表格。\n"
        "2. verify.sh：可执行 bash 脚本，检查 index.html 非空且包含“课程管理系统”字样。\n"
        "只做这两个文件，不要启动交互进程，完成后直接退出。"
    ),
    "repoUrl": sys.argv[1],
    "targetBranch": "main",
    "autoInitRepo": True,
    "mode": "auto",
}))
PY
)"

CREATED_JSON="$(curl -fsS -X POST "${BASE_URL}/api/v1/work-items" \
  -H "Content-Type: application/json" \
  -d "$PAYLOAD")"
ITEM_ID="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["id"])' "$CREATED_JSON")"
echo "created real-agent work item: id=${ITEM_ID} agent=${AGENT} repo=${PROJ_DIR}"

DEADLINE="$(( $(date +%s) + TIMEOUT_SECS ))"
FINAL_JSON=""
while true; do
  NOW="$(date +%s)"
  if [ "$NOW" -ge "$DEADLINE" ]; then
    echo "timed out after ${TIMEOUT_SECS}s waiting for real agent work item ${ITEM_ID}" >&2
    curl -fsS "${BASE_URL}/api/v1/work-items/${ITEM_ID}" >&2 || true
    exit 1
  fi
  ITEM_JSON="$(curl -fsS "${BASE_URL}/api/v1/work-items/${ITEM_ID}")"
  PHASE="$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["phase"])' "$ITEM_JSON")"
  if [ "$PHASE" = "Done" ]; then
    FINAL_JSON="$ITEM_JSON"
    break
  fi
  if [ "$PHASE" = "Blocked" ] || [ "$PHASE" = "Failed" ] || [ "$PHASE" = "Canceled" ]; then
    echo "real agent work item entered failure phase=${PHASE}:" >&2
    printf '%s\n' "$ITEM_JSON" >&2
    exit 1
  fi
  sleep 2
done

python3 - "$FINAL_JSON" "$BASE_URL" "$ITEM_ID" <<'PY'
import json, sys, urllib.request

item = json.loads(sys.argv[1])
base_url, item_id = sys.argv[2], sys.argv[3]

assert item["phase"] == "Done", f"expected Done, got {item['phase']}"
assert item["mergeCount"] == 1, f"expected mergeCount=1, got {item['mergeCount']}"
assert item.get("mergedSha"), "expected non-empty mergedSha"
steps = item.get("steps") or []
assert len(steps) >= 2, f"expected >=2 execution steps, got {len(steps)}"
assert all(s["status"] == "passed" for s in steps), f"unexpected step statuses: {steps}"

with urllib.request.urlopen(f"{base_url}/api/v1/work-items/{item_id}/events?once=1", timeout=5) as resp:
    events_raw = resp.read().decode("utf-8", errors="replace")
assert "ReviewPending" not in events_raw, "auto mode unexpectedly entered ReviewPending"

print(f"real-agent steps={len(steps)}, mergedSha={item['mergedSha']}, retries={item['retries']}")
for s in steps:
    print(f"  step: {s['name']} status={s['status']} exit={s['exitCode']} durationMs={s['durationMs']}")
PY

if [ ! -s "${PROJ_DIR}/index.html" ] || [ ! -f "${PROJ_DIR}/verify.sh" ]; then
  echo "real-agent output missing index.html or verify.sh in ${PROJ_DIR}" >&2
  ls -la "$PROJ_DIR" >&2
  exit 1
fi

(cd "$PROJ_DIR" && bash verify.sh)
echo "real-agent ok: ${AGENT} created, verified, and merged real project into ${PROJ_DIR}"
