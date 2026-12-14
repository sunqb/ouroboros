#!/usr/bin/env bash
set -euo pipefail

if [ -z "${PREVIEW_URL:-}" ] || [ -z "${OUTPUT_PATH:-}" ]; then
  echo "PREVIEW_URL and OUTPUT_PATH are required" >&2
  exit 1
fi

if ! command -v ego-browser >/dev/null 2>&1; then
  echo "ego-browser not installed" >&2
  exit 1
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/ouroboros-shot.XXXXXX")"
SCRIPT_FILE="${TMP_DIR}/shot.mjs"
SPACE_ID_FILE="${TMP_DIR}/space_id"
FINISH_FILE="${TMP_DIR}/finish.mjs"

cleanup() {
  if [ -f "$SPACE_ID_FILE" ]; then
    local sid
    sid="$(cat "$SPACE_ID_FILE" 2>/dev/null || true)"
    if [ -n "$sid" ]; then
      cat > "$FINISH_FILE" <<EOF
const entry = (await listTaskSpaces()).find((s) => s.id === ${sid});
if (entry) {
  const t = await taskSpace(${sid});
  await t.finish({ keep: [] });
}
EOF
      ego-browser nodejs < "$FINISH_FILE" >/dev/null 2>&1 || true
    fi
  fi
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT

python3 - "$SCRIPT_FILE" "$PREVIEW_URL" "$OUTPUT_PATH" "$SPACE_ID_FILE" <<'PY'
import json
import sys
from pathlib import Path

out_file, preview_url, output_path, space_id_file = sys.argv[1:5]
script = f"""
import {{ writeFileSync }} from "node:fs";

const PREVIEW_URL = {json.dumps(preview_url)};
const OUTPUT_PATH = {json.dumps(output_path)};
const SPACE_ID_FILE = {json.dumps(space_id_file)};

const task = await taskSpace("ouroboros-capture-" + Date.now());
writeFileSync(SPACE_ID_FILE, String(task.spaceId), "utf8");
const page = task.page("p1");
await page.goto(PREVIEW_URL);
await page.waitForTimeout(400);
try {{
  await page.screenshot({{ path: OUTPUT_PATH }});
}} catch (err) {{
  const msg = String(err);
  if (msg.includes("PageUnresponsiveError") || msg.includes("EGO_PAGE_UNRESPONSIVE")) {{
    await page.screenshot({{ path: OUTPUT_PATH }});
  }} else {{
    throw err;
  }}
}}
await task.finish({{ keep: [] }});
writeFileSync(SPACE_ID_FILE, "", "utf8");
"""
Path(out_file).write_text(script.strip() + "\n", encoding="utf-8")
PY

ego-browser nodejs < "$SCRIPT_FILE"
