#!/usr/bin/env bash
# sstack-satisfies: e2e
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

HOOK_SKIP="${SSTACK_HOOK_SKIP:-78}"

if ! command -v ego-browser >/dev/null 2>&1; then
  printf 'missing ego-browser CLI\n' >&2
  exit "$HOOK_SKIP"
fi

bash scripts/check-artifact-fresh.sh backend/bin backend/cmd backend/internal backend/go.mod
bash scripts/check-artifact-fresh.sh web/dist web/src web/index.html web/package.json

TMP_BASE="$(mktemp -d "${TMPDIR:-/tmp}/ouroboros-e2e.XXXXXX")"
SERVER_PID=""
SPACE_ID_FILE="${TMP_BASE}/space_id"
RESULT_FILE="${TMP_BASE}/result.json"
FINISH_SCRIPT="${TMP_BASE}/finish.mjs"

cleanup() {
  if [ -f "$SPACE_ID_FILE" ]; then
    local sid
    sid="$(cat "$SPACE_ID_FILE" 2>/dev/null || true)"
    if [ -n "$sid" ]; then
      cat > "$FINISH_SCRIPT" <<EOF
const entry = (await listTaskSpaces()).find((s) => s.id === ${sid});
if (entry) {
  const t = await taskSpace(${sid});
  await t.finish({ keep: [] });
}
EOF
      ego-browser nodejs < "$FINISH_SCRIPT" >/dev/null 2>&1 || true
    fi
  fi
  if [ -n "$SERVER_PID" ] && kill -0 "$SERVER_PID" 2>/dev/null; then
    kill -TERM "$SERVER_PID" 2>/dev/null || true
    wait "$SERVER_PID" 2>/dev/null || true
  fi
  rm -rf "$TMP_BASE"
}
trap cleanup EXIT

BARE_REPO="${TMP_BASE}/bare.git"
PLAIN_AUTO_DIR="${TMP_BASE}/plain_auto_dir"
SEED_DIR="${TMP_BASE}/seed"
DATA_DIR="${TMP_BASE}/data"
TMP_CONFIG="${TMP_BASE}/ouroboros.json"
SERVER_LOG="${TMP_BASE}/server.log"
E2E_SCRIPT="${TMP_BASE}/walkthrough.mjs"
EVIDENCE_DIR="${ROOT}/artifacts/evidence"
mkdir -p "$DATA_DIR" "$EVIDENCE_DIR" "$PLAIN_AUTO_DIR"
rm -f "${EVIDENCE_DIR}"/*.png

git init --bare -b main "$BARE_REPO" >/dev/null 2>&1 || {
  git init --bare "$BARE_REPO" >/dev/null
  git -C "$BARE_REPO" symbolic-ref HEAD refs/heads/main
}
git clone "$BARE_REPO" "$SEED_DIR" >/dev/null 2>&1
git -C "$SEED_DIR" checkout -b main >/dev/null 2>&1 || true
git -C "$SEED_DIR" config user.name "Ouroboros E2E"
git -C "$SEED_DIR" config user.email "e2e@local.invalid"
cat > "${SEED_DIR}/index.html" <<'HTML'
<!doctype html>
<html><head><title>Baseline App</title></head><body><h1>Baseline</h1></body></html>
HTML
cat > "${SEED_DIR}/verify.sh" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
if [ -f verify-status.txt ]; then
  grep -qx "PASS" verify-status.txt
fi
test -s index.html
SH
chmod +x "${SEED_DIR}/verify.sh"
git -C "$SEED_DIR" add -A
git -C "$SEED_DIR" commit -m "chore: initial sample app" >/dev/null
git -C "$SEED_DIR" push -u origin main >/dev/null 2>&1

PORT="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1]); s.close()')"
BASE_URL="http://127.0.0.1:${PORT}"

cat > "$TMP_CONFIG" <<EOF
{
  "addr": "127.0.0.1:${PORT}",
  "dataDir": "${DATA_DIR}",
  "webDir": "${ROOT}/web/dist",
  "sandboxDriver": "local",
  "agentAdapter": "mock",
  "dockerImage": "alpine:3.20",
  "dockerMemory": "1g",
  "dockerCpus": "1",
  "maxConcurrency": 2,
  "dshProfile": "headless"
}
EOF

env -u OUROBOROS_AGENT_ADAPTER -u OUROBOROS_CONFIG -u OUROBOROS_SANDBOX_DRIVER \
  "${ROOT}/backend/bin/ouroboros" -config "${TMP_CONFIG}" >"${SERVER_LOG}" 2>&1 &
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

SPACE_NAME="ouroboros-e2e-${PORT}"

python3 - "$E2E_SCRIPT" "$BASE_URL" "$BARE_REPO" "$PLAIN_AUTO_DIR" "$EVIDENCE_DIR" "$SPACE_NAME" "$SPACE_ID_FILE" "$RESULT_FILE" "$TMP_CONFIG" <<'PY'
import json
import sys
from pathlib import Path

out_path, base_url, bare_repo, plain_auto_dir, evidence_dir, space_name, space_id_file, result_file, cfg_path = sys.argv[1:10]
script = f"""
import {{ readFileSync, writeFileSync }} from "node:fs";

const BASE_URL = {json.dumps(base_url)};
const BARE_REPO = {json.dumps(bare_repo)};
const PLAIN_AUTO_DIR = {json.dumps(plain_auto_dir)};
const EVIDENCE_DIR = {json.dumps(evidence_dir)};
const SPACE_NAME = {json.dumps(space_name)};
const SPACE_ID_FILE = {json.dumps(space_id_file)};
const RESULT_FILE = {json.dumps(result_file)};
const CFG_PATH = {json.dumps(cfg_path)};

async function safeScreenshot(targetPage, filePath) {{
  try {{
    await targetPage.screenshot({{ path: filePath }});
  }} catch (err) {{
    const msg = String(err);
    if (msg.includes("PageUnresponsiveError") || msg.includes("EGO_PAGE_UNRESPONSIVE")) {{
      await targetPage.screenshot({{ path: filePath }});
      return;
    }}
    throw err;
  }}
}}

const task = await taskSpace(SPACE_NAME);
writeFileSync(SPACE_ID_FILE, String(task.spaceId), "utf8");
const page = task.page("p1");
await page.goto(BASE_URL);
await page.waitForSelector('[data-testid="health-badge"]', {{ state: "visible", timeout: 10000 }});

// 0. Hot-switch AgentAdapter, SandboxDriver, and maxConcurrency in UI and verify persistence.
await page.selectOption('[data-testid="agent-adapter-select"]', "pi");
await page.waitForFunction(
  () => (document.querySelector('[data-testid="health-badge"]')?.textContent || "").includes("agent=pi"),
  undefined,
  {{ timeout: 8000 }}
);
const cfgAfterPi = JSON.parse(readFileSync(CFG_PATH, "utf8"));
if (cfgAfterPi.agentAdapter !== "pi") {{
  throw new Error("expected persisted agentAdapter=pi, got " + JSON.stringify(cfgAfterPi));
}}
await page.selectOption('[data-testid="agent-adapter-select"]', "mock");
await page.waitForFunction(
  () => (document.querySelector('[data-testid="health-badge"]')?.textContent || "").includes("agent=mock"),
  undefined,
  {{ timeout: 8000 }}
);

await page.selectOption('[data-testid="sandbox-driver-select"]', "docker");
await page.waitForFunction(
  () => (document.querySelector('[data-testid="health-badge"]')?.textContent || "").includes("sandbox=docker"),
  undefined,
  {{ timeout: 8000 }}
);
const cfgAfterDocker = JSON.parse(readFileSync(CFG_PATH, "utf8"));
if (cfgAfterDocker.sandboxDriver !== "docker") {{
  throw new Error("expected persisted sandboxDriver=docker, got " + JSON.stringify(cfgAfterDocker));
}}
await page.selectOption('[data-testid="sandbox-driver-select"]', "local");
await page.waitForFunction(
  () => (document.querySelector('[data-testid="health-badge"]')?.textContent || "").includes("sandbox=local"),
  undefined,
  {{ timeout: 8000 }}
);

await page.selectOption('[data-testid="max-concurrency-select"]', "3");
await page.waitForFunction(
  () => document.querySelector('[data-testid="max-concurrency-select"]')?.value === "3",
  undefined,
  {{ timeout: 8000 }}
);
const cfgAfterConc = JSON.parse(readFileSync(CFG_PATH, "utf8"));
if (cfgAfterConc.maxConcurrency !== 3) {{
  throw new Error("expected persisted maxConcurrency=3, got " + JSON.stringify(cfgAfterConc));
}}
await page.selectOption('[data-testid="max-concurrency-select"]', "2");
await page.waitForFunction(
  () => document.querySelector('[data-testid="max-concurrency-select"]')?.value === "2",
  undefined,
  {{ timeout: 8000 }}
);

// 1. Register a reusable project repository via Projects Modal.
await page.click('[data-testid="btn-open-projects"]', {{ label: "open projects modal" }});
await page.waitForSelector('[data-testid="projects-modal"]', {{ state: "visible", timeout: 5000 }});
await page.fill('[data-testid="input-project-name"]', "Sample Bare Project");
await page.fill('[data-testid="input-project-repo"]', BARE_REPO);
await page.click('[data-testid="btn-add-project"]', {{ label: "save project repository" }});
await page.waitForFunction(
  () => (document.querySelector('[data-testid="project-list"]')?.textContent || "").includes("Sample Bare Project"),
  undefined,
  {{ timeout: 8000 }}
);
await page.click('[data-testid="btn-close-projects-modal"]', {{ label: "close projects modal" }});

// 2. Open Create Modal, test negative validation, then select saved project and create gated work item.
await page.click('[data-testid="btn-open-create-modal"]', {{ label: "open create modal" }});
await page.waitForSelector('[data-testid="create-work-item-modal"]', {{ state: "visible", timeout: 5000 }});
await page.click('[data-testid="submit-work-item"]', {{ label: "submit empty form" }});
await page.waitForSelector('[data-testid="create-error"]', {{ state: "visible", timeout: 5000 }});

const savedProjOption = await page.evaluate(() => {{
  const sel = document.querySelector('[data-testid="select-saved-project"]');
  const opt = [...(sel?.querySelectorAll("option") || [])].find((o) => o.textContent?.includes("Sample Bare Project"));
  return opt?.getAttribute("value") || "";
}});
if (!savedProjOption) {{
  throw new Error("saved project option missing in create modal");
}}
await page.selectOption('[data-testid="select-saved-project"]', savedProjOption);
await page.fill('[data-testid="input-title"]', "E2E Landing Refresh");
await page.fill('[data-testid="input-description"]', "Update landing hero [fail-once]");
await page.click('[data-testid="mode-gated"]', {{ label: "select gated mode" }});
await page.click('[data-testid="submit-work-item"]', {{ label: "create gated work item" }});

await page.waitForSelector('[data-testid="btn-approve-spec"]', {{ state: "visible", timeout: 15000 }});
const specPhase = await page.evaluate(() => document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim() || "");
if (specPhase !== "SpecPending") {{
  throw new Error("expected SpecPending, got " + specPhase);
}}
await safeScreenshot(page, EVIDENCE_DIR + "/01-spec-pending.png");

// 3. Approve spec -> automatic fail-once retry -> ReviewPending with Ephemeral Preview tab.
await page.click('[data-testid="btn-approve-spec"]', {{ label: "approve spec plan" }});
await page.waitForSelector('[data-testid="preview-link"]', {{ state: "visible", timeout: 20000 }});
const retryText = await page.evaluate(() => document.querySelector('[data-testid="detail-retries"]')?.textContent?.trim() || "");
if (!retryText.startsWith("1 /")) {{
  throw new Error("expected 1 retry after [fail-once], got " + retryText);
}}
const firstPreviewUrl = await page.evaluate(() => document.querySelector('[data-testid="preview-link"]')?.getAttribute("href") || "");
if (!firstPreviewUrl.startsWith("http://127.0.0.1:")) {{
  throw new Error("unexpected previewUrl: " + firstPreviewUrl);
}}
const hasHorizontalOverflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth + 1);
if (hasHorizontalOverflow) {{
  throw new Error("horizontal overflow detected in ReviewPending layout");
}}
await page.click('[data-testid="tab-preview"]', {{ label: "switch to preview tab" }});
await page.waitForSelector('[data-testid="diff-viewer"]', {{ state: "visible", timeout: 5000 }});
await safeScreenshot(page, EVIDENCE_DIR + "/02-review-pending.png");

// 4. Open actual ephemeral preview page in another tab and capture visual evidence.
const previewPage = await task.newPage();
await previewPage.goto(firstPreviewUrl);
await previewPage.waitForSelector('[data-testid="preview-title"]', {{ state: "visible", timeout: 10000 }});
const previewHeading = await previewPage.evaluate(() => document.querySelector('[data-testid="preview-title"]')?.textContent?.trim() || "");
if (!previewHeading.includes("E2E Landing Refresh")) {{
  throw new Error("preview page missing updated title: " + previewHeading);
}}
await safeScreenshot(previewPage, EVIDENCE_DIR + "/03-ephemeral-preview.png");

// 5. Request changes, wait for updated diff, inspect Step Trace & Code Tree tabs, then approve merge.
await page.fill('[data-testid="input-review-feedback"]', "Add SLA Verified Banner");
await page.click('[data-testid="btn-request-changes"]', {{ label: "request changes with feedback" }});
await page.waitForFunction(
  () => {{
    const phase = document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim();
    const diff = document.querySelector('[data-testid="diff-viewer"]')?.textContent || "";
    return phase === "ReviewPending" && diff.includes("Add SLA Verified Banner");
  }},
  undefined,
  {{ timeout: 25000 }}
);

// Inspect Execution Logs (Step Trace) tab and expand a step card to verify command/output trace.
await page.click('[data-testid="tab-logs"]', {{ label: "switch to execution logs tab" }});
await page.waitForSelector('[data-testid="step-trace-panel"]', {{ state: "visible", timeout: 5000 }});
await page.click('.step-trace-card:first-child .step-trace-head', {{ label: "expand first execution step trace" }});
await page.waitForSelector('.step-trace-card:first-child .step-trace-cmd-row', {{ state: "visible", timeout: 5000 }});
const stepCmdText = await page.evaluate(() => document.querySelector('.step-trace-card:first-child .step-trace-cmd-row')?.textContent || "");
if (!stepCmdText.includes("$ ")) {{
  throw new Error("expected expanded step trace command row, got: " + stepCmdText);
}}

// Inspect Code & File Tree tab with "仅看改动" filter toggle and file content preview.
await page.click('[data-testid="tab-code"]', {{ label: "switch to code and tree tab" }});
await page.waitForSelector('[data-testid="toggle-only-changed"]', {{ state: "visible", timeout: 5000 }});
await page.click('[data-testid="toggle-only-changed"]', {{ label: "enable only-changed filter" }});
await page.waitForSelector('[data-testid="file-tree-item-index.html"]', {{ state: "visible", timeout: 10000 }});
await page.click('[data-testid="file-tree-item-index.html"]', {{ label: "preview index.html in tree" }});
await page.waitForFunction(
  () => (document.querySelector('[data-testid="file-content-preview"]')?.textContent || "").includes("Add SLA Verified Banner"),
  undefined,
  {{ timeout: 10000 }}
);
await safeScreenshot(page, EVIDENCE_DIR + "/05-file-tree-preview.png");
await page.click('[data-testid="toggle-only-changed"]', {{ label: "disable only-changed filter" }});
await page.waitForSelector('[data-testid="file-tree-item-verify.sh"]', {{ state: "visible", timeout: 5000 }});

await page.click('[data-testid="tab-preview"]', {{ label: "return to preview tab" }});
const secondPreviewUrl = await page.evaluate(() => document.querySelector('[data-testid="preview-link"]')?.getAttribute("href") || "");
await previewPage.goto(secondPreviewUrl);
await previewPage.waitForSelector('[data-testid="preview-feedback"]', {{ state: "visible", timeout: 10000 }});

await page.evaluate(() => document.querySelector('[data-testid="btn-approve-review"]')?.scrollIntoView({{ block: "center" }}));
await page.click('[data-testid="btn-approve-review"]', {{ label: "approve and merge work item" }});
await page.waitForSelector('[data-testid="merged-done-banner"]', {{ state: "visible", timeout: 15000 }});
await page.evaluate(() => document.querySelector('[data-testid="merged-done-banner"]')?.scrollIntoView({{ block: "center" }}));
await safeScreenshot(page, EVIDENCE_DIR + "/04-merged-done.png");

const mergedSha = await page.evaluate(() => {{
  const code = document.querySelector('[data-testid="merged-sha-value"] code');
  return code?.textContent?.trim() || "";
}});
if (!mergedSha) {{
  throw new Error("missing mergedSha in Done banner");
}}

// 5. Blocked diagnostics & recovery flow (with inline agent switch + unblock note).
await page.click('[data-testid="btn-open-create-modal"]', {{ label: "open create modal for blocked item" }});
await page.waitForSelector('[data-testid="create-work-item-modal"]', {{ state: "visible", timeout: 5000 }});
await page.selectOption('[data-testid="select-saved-project"]', savedProjOption);
await page.fill('[data-testid="input-title"]', "Blocked Recovery Flow");
await page.fill('[data-testid="input-description"]', "Need guidance [block]");
await page.click('[data-testid="mode-auto"]', {{ label: "select auto mode for blocked test" }});
await page.click('[data-testid="submit-work-item"]', {{ label: "create blocked auto item" }});

await page.waitForSelector('[data-testid="blocked-panel"]', {{ state: "visible", timeout: 15000 }});
const blockedReason = await page.evaluate(() => document.querySelector('[data-testid="blocked-reason"]')?.textContent || "");
if (!blockedReason.includes("requirement flagged [block]")) {{
  throw new Error("expected detailed blocked reason, got: " + blockedReason);
}}
await safeScreenshot(page, EVIDENCE_DIR + "/06-blocked-recovery.png");

await page.selectOption('[data-testid="unblock-agent-select"]', "pi");
await page.selectOption('[data-testid="unblock-agent-select"]', "mock");
await page.fill('[data-testid="input-unblock-note"]', "Token configured, continue build");
await page.evaluate(() => document.querySelector('[data-testid="btn-unblock"]')?.scrollIntoView({{ block: "center" }}));
await page.click('[data-testid="btn-unblock"]', {{ label: "unblock and resume item" }});
await page.waitForFunction(
  () => {{
    const title = document.querySelector('[data-testid="detail-title"]')?.textContent?.trim();
    const phase = document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim();
    return title === "Blocked Recovery Flow" && phase === "Done";
  }},
  undefined,
  {{ timeout: 25000 }}
);

// 6. MarkFailed + Cancel + Rerun from filtered queue states.
await page.click('[data-testid="btn-open-create-modal"]', {{ label: "open create modal for mark-failed item" }});
await page.waitForSelector('[data-testid="create-work-item-modal"]', {{ state: "visible", timeout: 5000 }});
await page.selectOption('[data-testid="select-saved-project"]', savedProjOption);
await page.fill('[data-testid="input-title"]', "Mark Failed Target");
await page.fill('[data-testid="input-description"]', "Stop after block [block]");
await page.click('[data-testid="mode-auto"]', {{ label: "select auto mode for mark-failed" }});
await page.click('[data-testid="submit-work-item"]', {{ label: "create mark-failed item" }});
await page.waitForSelector('[data-testid="blocked-panel"]', {{ state: "visible", timeout: 15000 }});
await page.evaluate(() => document.querySelector('[data-testid="btn-mark-failed"]')?.scrollIntoView({{ block: "center" }}));
await page.click('[data-testid="btn-mark-failed"]', {{ label: "mark blocked item failed" }});
await page.waitForFunction(
  () => document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim() === "Failed",
  undefined,
  {{ timeout: 10000 }}
);

// Create SpecPending gated item and Cancel it, then Rerun from blocked filter tab.
await page.click('[data-testid="btn-open-create-modal"]', {{ label: "open create modal for cancel & rerun item" }});
await page.waitForSelector('[data-testid="create-work-item-modal"]', {{ state: "visible", timeout: 5000 }});
await page.selectOption('[data-testid="select-saved-project"]', savedProjOption);
await page.fill('[data-testid="input-title"]', "Cancel & Rerun Target");
await page.fill('[data-testid="input-description"]', "Test cancel then rerun");
await page.click('[data-testid="mode-gated"]', {{ label: "select gated mode for cancel test" }});
await page.click('[data-testid="submit-work-item"]', {{ label: "create gated item to cancel" }});
await page.waitForSelector('[data-testid="btn-cancel-item"]', {{ state: "visible", timeout: 15000 }});
await page.click('[data-testid="btn-cancel-item"]', {{ label: "cancel work item" }});
await page.waitForFunction(
  () => document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim() === "Canceled",
  undefined,
  {{ timeout: 10000 }}
);

await page.click('[data-testid="filter-tab-blocked"]', {{ label: "filter abnormal items before rerun" }});
const canceledId = await page.evaluate(() => {{
  const text = document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "";
  const m = text.match(/ID:\s*(wi-[^\s·]+)/);
  return m ? m[1] : "";
}});
await page.click('[data-testid="btn-rerun-item"]', {{ label: "rerun canceled work item" }});
await page.waitForFunction(
  (oldId) => {{
    const text = document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "";
    const m = text.match(/ID:\s*(wi-[^\s·]+)/);
    const phase = document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim();
    const allActive = document.querySelector('[data-testid="filter-tab-all"]')?.className.includes("active");
    return Boolean(m && m[1] !== oldId && phase === "SpecPending" && allActive);
  }},
  canceledId,
  {{ timeout: 15000 }}
);
await page.click('[data-testid="btn-cancel-item"]', {{ label: "cancel rerun temporary gated item" }});
await page.waitForFunction(
  () => document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim() === "Canceled",
  undefined,
  {{ timeout: 10000 }}
);

// 7. Auto mode on a plain local directory: auto-inits git, skips ReviewPending, finishes Done automatically, then Rerun from Done.
await page.click('[data-testid="btn-open-create-modal"]', {{ label: "open create modal for auto item" }});
await page.waitForSelector('[data-testid="create-work-item-modal"]', {{ state: "visible", timeout: 5000 }});
await page.fill('[data-testid="input-repo-url"]', PLAIN_AUTO_DIR);
await page.fill('[data-testid="input-target-branch"]', "main");
await page.fill('[data-testid="input-title"]', "Auto Direct Flow");
await page.fill('[data-testid="input-description"]', "Ship directly in auto mode without manual review");
await page.click('[data-testid="mode-auto"]', {{ label: "select auto mode" }});
await page.click('[data-testid="submit-work-item"]', {{ label: "create auto work item" }});

await page.waitForFunction(
  () => {{
    const title = document.querySelector('[data-testid="detail-title"]')?.textContent?.trim();
    const phase = document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim();
    const doneBanner = document.querySelector('[data-testid="merged-done-banner"]');
    return title === "Auto Direct Flow" && phase === "Done" && Boolean(doneBanner);
  }},
  undefined,
  {{ timeout: 25000 }}
);

await page.click('[data-testid="tab-logs"]', {{ label: "inspect auto mode logs" }});
await page.waitForSelector('[data-testid="event-list"]', {{ state: "visible", timeout: 5000 }});
const autoEventsText = await page.evaluate(() => document.querySelector('[data-testid="event-list"]')?.textContent || "");
if (autoEventsText.includes("ReviewPending")) {{
  throw new Error("auto mode unexpectedly entered ReviewPending: " + autoEventsText);
}}

await page.click('[data-testid="filter-tab-done"]', {{ label: "filter done work items" }});
const autoItemId = await page.evaluate(() => {{
  const text = document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "";
  const m = text.match(/ID:\s*(wi-[^\s·]+)/);
  return m ? m[1] : "";
}});
await page.click('[data-testid="btn-rerun-item"]', {{ label: "rerun completed auto work item" }});
await page.waitForFunction(
  (oldId) => {{
    const text = document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "";
    const m = text.match(/ID:\s*(wi-[^\s·]+)/);
    const phase = document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim();
    return Boolean(m && m[1] !== oldId && phase === "Done");
  }},
  autoItemId,
  {{ timeout: 25000 }}
);

// Verify Done delivery artifacts gallery & lightbox preview on completed auto item.
await page.waitForSelector('[data-testid="delivery-artifacts-gallery"]', {{ state: "visible", timeout: 10000 }});
await page.waitForFunction(
  () => {{
    const img = document.querySelector('[data-testid="artifact-img-0"]');
    return Boolean(img && img.complete && img.naturalWidth > 0);
  }},
  undefined,
  {{ timeout: 10000 }}
);
await page.click('[data-testid="artifact-img-0"]', {{ label: "open delivery artifact lightbox" }});
await page.waitForSelector('[data-testid="artifact-lightbox"]', {{ state: "visible", timeout: 5000 }});
await safeScreenshot(page, EVIDENCE_DIR + "/08-done-artifacts.png");
await page.click('[data-testid="btn-close-lightbox"]', {{ label: "close delivery artifact lightbox" }});
await page.waitForSelector('[data-testid="artifact-lightbox"]', {{ state: "hidden", timeout: 5000 }});
const realPngSrc = await page.evaluate(() => document.querySelector('[data-testid="artifact-img-0"]')?.getAttribute("src") || "");
const artNote = await page.evaluate(() => document.querySelector('[data-testid="artifact-degraded-note"]')?.textContent || "");
if (!realPngSrc.includes(".png")) {{
  throw new Error("expected out-of-the-box real browser PNG screenshot, got src=" + realPngSrc + " note=" + artNote);
}}

// 7b-queue. Partitioned Priority Queue: same-repo serial, bugfix priority, promote-to-front, cancel-while-queued, auto-drain.
await page.click('[data-testid="btn-open-create-modal"]', {{ label: "open create modal for queue holder Q1" }});
await page.waitForSelector('[data-testid="create-work-item-modal"]', {{ state: "visible", timeout: 5000 }});
await page.selectOption('[data-testid="select-saved-project"]', savedProjOption);
await page.fill('[data-testid="input-title"]', "Queue Partition Lock Q1");
await page.fill('[data-testid="input-description"]', "Hold BARE_REPO partition in SpecPending");
await page.click('[data-testid="mode-gated"]', {{ label: "select gated for Q1" }});
await page.click('[data-testid="submit-work-item"]', {{ label: "submit Q1" }});
await page.waitForFunction(
  () => (document.querySelector('[data-testid="detail-title"]')?.textContent?.trim() === "Queue Partition Lock Q1" &&
         document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim() === "SpecPending"),
  undefined,
  {{ timeout: 15000 }}
);
const q1Id = await page.evaluate(() => {{
  const m = (document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "").match(/ID:\\s*(wi-[^\\s·]+)/);
  return m ? m[1] : "";
}});

// Q2: queued feature
await page.click('[data-testid="btn-open-create-modal"]', {{ label: "open create modal for Q2" }});
await page.waitForSelector('[data-testid="create-work-item-modal"]', {{ state: "visible", timeout: 5000 }});
await page.selectOption('[data-testid="select-saved-project"]', savedProjOption);
await page.fill('[data-testid="input-title"]', "Queued Feature Q2");
await page.fill('[data-testid="input-description"]', "Second in partition behind Q4/Q3");
await page.click('[data-testid="mode-auto"]', {{ label: "select auto for Q2" }});
await page.click('[data-testid="submit-work-item"]', {{ label: "submit Q2" }});
await page.waitForSelector('[data-testid="queued-panel"]', {{ state: "visible", timeout: 8000 }});
const q2Id = await page.evaluate(() => {{
  const m = (document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "").match(/ID:\\s*(wi-[^\\s·]+)/);
  return m ? m[1] : "";
}});

// Q3: root bugfix defaults to auto and automatically ranks #1 ahead of Q2
await page.click('[data-testid="btn-open-create-modal"]', {{ label: "open create modal for Q3 root bugfix" }});
await page.waitForSelector('[data-testid="create-work-item-modal"]', {{ state: "visible", timeout: 5000 }});
await page.selectOption('[data-testid="select-saved-project"]', savedProjOption);
await page.click('[data-testid="item-type-bugfix"]', {{ label: "select root bugfix type" }});
const rootBugAuto = await page.evaluate(() => Boolean(document.querySelector('[data-testid="mode-auto"]')?.checked));
if (!rootBugAuto) {{
  throw new Error("expected root bugfix type to default to auto mode");
}}
await page.fill('[data-testid="input-title"]', "Queued Bugfix Q3");
await page.fill('[data-testid="input-description"]', "Root bugfix queued ahead of Q2");
await page.click('[data-testid="submit-work-item"]', {{ label: "submit Q3" }});
await page.waitForFunction(
  () => (document.querySelector('[data-testid="detail-title"]')?.textContent?.trim() === "Queued Bugfix Q3" &&
         (document.querySelector('[data-testid="queued-panel"]')?.textContent || "").includes("#1")),
  undefined,
  {{ timeout: 8000 }}
);
const q3Id = await page.evaluate(() => {{
  const m = (document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "").match(/ID:\\s*(wi-[^\\s·]+)/);
  return m ? m[1] : "";
}});

// Q4: feature promoted to front -> #1
await page.click('[data-testid="btn-open-create-modal"]', {{ label: "open create modal for Q4" }});
await page.waitForSelector('[data-testid="create-work-item-modal"]', {{ state: "visible", timeout: 5000 }});
await page.selectOption('[data-testid="select-saved-project"]', savedProjOption);
await page.fill('[data-testid="input-title"]', "Queued Promoted Q4");
await page.fill('[data-testid="input-description"]', "Promoted feature target");
await page.click('[data-testid="mode-auto"]', {{ label: "select auto for Q4" }});
await page.click('[data-testid="submit-work-item"]', {{ label: "submit Q4" }});
await page.waitForSelector('[data-testid="btn-prioritize-item"]', {{ state: "visible", timeout: 8000 }});
await page.click('[data-testid="btn-prioritize-item"]', {{ label: "promote Q4 to front" }});
await page.waitForFunction(
  () => (document.querySelector('[data-testid="queued-panel"]')?.textContent || "").includes("#1") &&
        (document.querySelector('[data-testid="queued-panel"]')?.textContent || "").includes("置顶插队"),
  undefined,
  {{ timeout: 8000 }}
);
const q4Id = await page.evaluate(() => {{
  const m = (document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "").match(/ID:\\s*(wi-[^\\s·]+)/);
  return m ? m[1] : "";
}});

await page.click('[data-testid="filter-tab-queued"]', {{ label: "filter queued work items" }});
await page.waitForFunction(
  () => (document.querySelector('[data-testid="work-item-list"]')?.textContent || "").includes("Queued Promoted Q4"),
  undefined,
  {{ timeout: 5000 }}
);
await safeScreenshot(page, EVIDENCE_DIR + "/09-queue-priority-cancel.png");

// Cancel Q3 while Queued
await page.click(`[data-testid="work-item-card-${{q3Id}}"]`, {{ label: "select Q3 for cancel" }});
await page.waitForSelector('[data-testid="btn-cancel-queued-item"]', {{ state: "visible", timeout: 5000 }});
await page.click('[data-testid="btn-cancel-queued-item"]', {{ label: "cancel queued Q3" }});
await page.waitForFunction(
  () => document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim() === "Canceled",
  undefined,
  {{ timeout: 8000 }}
);

// Release Q1 -> Q4 and Q2 auto-dequeue and finish Done!
await page.click('[data-testid="filter-tab-all"]', {{ label: "reset filter before releasing Q1" }});
await page.click(`[data-testid="work-item-card-${{q1Id}}"]`, {{ label: "select Q1 to cancel" }});
await page.waitForSelector('[data-testid="btn-cancel-item"]', {{ state: "visible", timeout: 5000 }});
await page.click('[data-testid="btn-cancel-item"]', {{ label: "cancel Q1 to drain queue" }});
await page.click(`[data-testid="work-item-card-${{q2Id}}"]`, {{ label: "watch Q2 finish after Q4" }});
await page.waitForFunction(
  () => document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim() === "Done",
  undefined,
  {{ timeout: 30000 }}
);
await page.waitForFunction(
  (id) => (document.querySelector(`[data-testid="work-item-card-${{id}}"]`)?.textContent || "").includes("Done"),
  q4Id,
  {{ timeout: 8000 }}
);

// Select autoItemId again before section 7b child follow-up checks.
const parentCardSelector = await page.evaluate(() => {{
  const cards = [...document.querySelectorAll('[data-testid^="work-item-card-"]')];
  const hit = cards.find((c) => (c.textContent || "").includes("Auto Direct Flow"));
  return hit ? `[data-testid="${{hit.getAttribute("data-testid")}}"]` : "";
}});
if (!parentCardSelector) {{
  throw new Error("missing Auto Direct Flow card before 7b");
}}
await page.click(parentCardSelector, {{ label: "reselect Auto Direct Flow" }});
await page.waitForFunction(
  () => document.querySelector('[data-testid="detail-title"]')?.textContent?.trim() === "Auto Direct Flow",
  undefined,
  {{ timeout: 8000 }}
);

// 7b. Child work items with type distinction (feature iteration vs auto bugfix), parent<->child navigation & type filters.
const followUpParentId = await page.evaluate(() => {{
  const text = document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "";
  const m = text.match(/ID:\s*(wi-[^\s·]+)/);
  return m ? m[1] : "";
}});
await page.click('[data-testid="btn-followup-item"]', {{ label: "open child item modal via + 子工单" }});
await page.waitForSelector('[data-testid="followup-context-banner"]', {{ state: "visible", timeout: 5000 }});
const initialFeatureChecked = await page.evaluate(() => Boolean(document.querySelector('[data-testid="item-type-feature"]')?.checked));
if (!initialFeatureChecked) {{
  throw new Error("expected feature itemType selected by default on + 子工单");
}}
await page.click('[data-testid="item-type-bugfix"]', {{ label: "switch child type to bugfix" }});
const switchedBugfixState = await page.evaluate(() => ({{
  title: document.querySelector('[data-testid="input-title"]')?.value || "",
  autoChecked: Boolean(document.querySelector('[data-testid="mode-auto"]')?.checked),
}}));
if (!switchedBugfixState.title.includes("Bug 修复") || !switchedBugfixState.autoChecked) {{
  throw new Error("expected bugfix toggle to update suffix and auto mode: " + JSON.stringify(switchedBugfixState));
}}
await page.click('[data-testid="btn-close-create-modal"]', {{ label: "close child modal before testing done banner bugfix shortcut" }});

await page.click('[data-testid="tab-overview"]', {{ label: "return to overview tab for done banner shortcut" }});
await page.waitForSelector('[data-testid="btn-done-bugfix"]', {{ state: "visible", timeout: 5000 }});
await page.click('[data-testid="btn-done-bugfix"]', {{ label: "open auto bugfix child modal from Done banner" }});
await page.waitForSelector('[data-testid="followup-context-banner"]', {{ state: "visible", timeout: 5000 }});
const prefilledState = await page.evaluate(() => ({{
  repoUrl: document.querySelector('[data-testid="input-repo-url"]')?.value || "",
  title: document.querySelector('[data-testid="input-title"]')?.value || "",
  bugfixChecked: Boolean(document.querySelector('[data-testid="item-type-bugfix"]')?.checked),
  autoChecked: Boolean(document.querySelector('[data-testid="mode-auto"]')?.checked),
}}));
if (
  prefilledState.repoUrl !== PLAIN_AUTO_DIR ||
  !prefilledState.title.includes("Bug 修复") ||
  !prefilledState.bugfixChecked ||
  !prefilledState.autoChecked
) {{
  throw new Error("unexpected bugfix child prefill state: " + JSON.stringify(prefilledState));
}}
await safeScreenshot(page, EVIDENCE_DIR + "/07-followup-modal.png");

await page.fill('[data-testid="input-description"]', "Fix pagination crash on mobile");
await page.click('[data-testid="submit-work-item"]', {{ label: "submit auto bugfix child work item" }});
await page.waitForFunction(
  (parentId) => {{
    const text = document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "";
    const m = text.match(/ID:\s*(wi-[^\s·]+)/);
    const phase = document.querySelector('[data-testid="detail-phase"]')?.textContent?.trim();
    const itemTypeText = document.querySelector('[data-testid="detail-item-type"]')?.textContent?.trim() || "";
    const linkText = document.querySelector('[data-testid="link-parent-item"]')?.textContent?.trim() || "";
    return Boolean(m && m[1] !== parentId && phase === "Done" && itemTypeText.includes("Bug") && linkText === parentId);
  }},
  followUpParentId,
  {{ timeout: 25000 }}
);
const followUpItemId = await page.evaluate(() => {{
  const text = document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "";
  const m = text.match(/ID:\s*(wi-[^\s·]+)/);
  return m ? m[1] : "";
}});
await page.click('[data-testid="link-parent-item"]', {{ label: "jump to parent work item from bugfix child" }});
await page.waitForFunction(
  ([parentId, childId]) => {{
    const text = document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "";
    const childRow = document.querySelector(`[data-testid="child-item-${{childId}}"]`);
    const childrenBox = document.querySelector('[data-testid="child-work-items"]');
    return text.includes(`ID: ${{parentId}}`) && Boolean(childrenBox) && Boolean(childRow);
  }},
  [followUpParentId, followUpItemId],
  {{ timeout: 8000 }}
);
await page.click(`[data-testid="child-item-${{followUpItemId}}"]`, {{ label: "jump from parent child-list back to child" }});
await page.waitForFunction(
  (childId) => (document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "").includes(`ID: ${{childId}}`),
  followUpItemId,
  {{ timeout: 8000 }}
);

// Verify queue itemType filtering (bugfix vs feature).
await page.click('[data-testid="type-filter-bugfix"]', {{ label: "filter queue to bugfix items only" }});
await page.waitForFunction(
  () => {{
    const text = document.querySelector('[data-testid="work-item-list"]')?.textContent || "";
    return text.includes("Bug 修复") && !text.includes("E2E Landing Refresh");
  }},
  undefined,
  {{ timeout: 5000 }}
);
await page.click('[data-testid="type-filter-feature"]', {{ label: "filter queue to feature items only" }});
await page.waitForFunction(
  () => {{
    const text = document.querySelector('[data-testid="work-item-list"]')?.textContent || "";
    return text.includes("E2E Landing Refresh") && !text.includes("Bug 修复");
  }},
  undefined,
  {{ timeout: 5000 }}
);
await page.click('[data-testid="type-filter-all"]', {{ label: "reset queue type filter to all" }});

// 8. Test queue search + filter + delete work item + delete saved project repository.
await page.click('[data-testid="filter-tab-all"]', {{ label: "reset filter to all" }});
await page.fill('[data-testid="search-work-items"]', "Mark Failed Target");
await page.waitForFunction(
  () => {{
    const text = document.querySelector('[data-testid="work-item-list"]')?.textContent || "";
    return text.includes("Mark Failed Target") && !text.includes("Auto Direct Flow");
  }},
  undefined,
  {{ timeout: 8000 }}
);
await page.fill('[data-testid="search-work-items"]', "");
await page.waitForFunction(
  () => (document.querySelector('[data-testid="work-item-list"]')?.textContent || "").includes("Auto Direct Flow"),
  undefined,
  {{ timeout: 8000 }}
);

const deleteTargetId = await page.evaluate(() => {{
  const text = document.querySelector('[data-testid="phase-stepper-panel"]')?.textContent || "";
  const m = text.match(/ID:\s*(wi-[^\s·]+)/);
  return m ? m[1] : "";
}});
await page.click('[data-testid="btn-delete-item"]', {{ label: "delete rerun auto work item" }});
await page.waitForFunction(
  (deletedId) => !document.querySelector(`[data-testid="work-item-card-${{deletedId}}"]`),
  deleteTargetId,
  {{ timeout: 8000 }}
);

await page.click('[data-testid="btn-open-projects"]', {{ label: "open projects modal for delete" }});
await page.waitForSelector('[data-testid="projects-modal"]', {{ state: "visible", timeout: 5000 }});
await page.click('[data-testid^="btn-delete-project-"]', {{ label: "delete saved project repository" }});
await page.waitForFunction(
  () => !(document.querySelector('[data-testid="project-list"]')?.textContent || "").includes("Sample Bare Project"),
  undefined,
  {{ timeout: 8000 }}
);
await page.click('[data-testid="btn-close-projects-modal"]', {{ label: "close projects modal after delete" }});

writeFileSync(RESULT_FILE, JSON.stringify({{
  spaceId: task.spaceId,
  firstPreviewUrl,
  secondPreviewUrl,
  mergedSha,
}}), "utf8");
"""
Path(out_path).write_text(script.strip() + "\n", encoding="utf-8")
PY

ego-browser nodejs < "$E2E_SCRIPT"

if [ ! -f "$RESULT_FILE" ]; then
  echo "missing result file from ego-browser walkthrough" >&2
  exit 1
fi

SPACE_ID="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["spaceId"])' "$RESULT_FILE")"
SECOND_PREVIEW_URL="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["secondPreviewUrl"])' "$RESULT_FILE")"
MERGED_SHA="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["mergedSha"])' "$RESULT_FILE")"

cat > "$FINISH_SCRIPT" <<EOF
const task = await taskSpace(${SPACE_ID});
await task.finish({ keep: [] });
EOF
ego-browser nodejs < "$FINISH_SCRIPT"
rm -f "$SPACE_ID_FILE"

# Verify target bare repository main branch received both merged commits in ancestry order.
VERIFY_CLONE="${TMP_BASE}/verify-clone"
git clone --branch main "$BARE_REPO" "$VERIFY_CLONE" >/dev/null 2>&1
if ! git -C "$VERIFY_CLONE" cat-file -e "${MERGED_SHA}^{commit}" 2>/dev/null; then
  echo "bare repo missing merged commit ${MERGED_SHA}" >&2
  exit 1
fi
if ! git -C "$VERIFY_CLONE" merge-base --is-ancestor "${MERGED_SHA}" HEAD; then
  echo "merged commit ${MERGED_SHA} is not an ancestor of bare repo main HEAD" >&2
  exit 1
fi
MERGED_HTML="$(git -C "$VERIFY_CLONE" show "${MERGED_SHA}:index.html")"
if ! grep -Fq "Add SLA Verified Banner" <<<"$MERGED_HTML"; then
  echo "merged commit ${MERGED_SHA} does not contain feedback update" >&2
  exit 1
fi
if [ -z "$(git -C "$VERIFY_CLONE" log -S "Token configured, continue build" --oneline)" ]; then
  git -C "$VERIFY_CLONE" log --oneline -n 10 >&2
  echo "bare repo history missing blocked-recovery merge" >&2
  exit 1
fi
PREV_HTML="$(git -C "$VERIFY_CLONE" show HEAD~1:index.html)"
if ! grep -Fq "Queued Promoted Q4" <<<"$PREV_HTML"; then
  git -C "$VERIFY_CLONE" log --oneline -n 10 >&2
  echo "bare repo HEAD~1 missing promoted Q4 merge before Q2" >&2
  exit 1
fi
if ! grep -Fq "Queued Feature Q2" "${VERIFY_CLONE}/index.html"; then
  git -C "$VERIFY_CLONE" log --oneline -n 10 >&2
  echo "bare repo main HEAD missing final Q2 merge" >&2
  exit 1
fi

# Verify ephemeral preview server was torn down after Done.
if curl -fsS --max-time 2 "$SECOND_PREVIEW_URL" >/dev/null 2>&1; then
  echo "ephemeral preview ${SECOND_PREVIEW_URL} is still reachable after Done" >&2
  exit 1
fi

# Verify plain local auto-mode directory was initialized and received both initial & follow-up merges.
if ! grep -q "Auto Direct Flow" "${PLAIN_AUTO_DIR}/index.html"; then
  echo "plain_auto_dir missing auto-merged index.html" >&2
  exit 1
fi
if ! grep -q "Fix pagination crash on mobile" "${PLAIN_AUTO_DIR}/index.html"; then
  echo "plain_auto_dir missing bugfix child merged update" >&2
  exit 1
fi

echo "e2e-ego ok: mergedSha=${MERGED_SHA}, enterprise IA, project registry, step trace, auto mode & delete verified"
