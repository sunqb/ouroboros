#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

python3 - <<'PY'
from pathlib import Path
import sys

root = Path(".")
openapi = (root / "contracts/openapi.yaml").read_text(encoding="utf-8")
tla = (root / "specs/TaskLifecycle.tla").read_text(encoding="utf-8")
go_domain = (root / "backend/internal/domain/types.go").read_text(encoding="utf-8")
ts_contract = (root / "web/src/api/contract.ts").read_text(encoding="utf-8")
go_server = (root / "backend/internal/api/server.go").read_text(encoding="utf-8")
ts_client = (root / "web/src/api/client.ts").read_text(encoding="utf-8")
agent_factory = (root / "backend/internal/agent/factory.go").read_text(encoding="utf-8")
features_doc = (root / "docs/features.md").read_text(encoding="utf-8")
tla_cfg = (root / "specs/TaskLifecycle.cfg").read_text(encoding="utf-8")
workflow_go = (root / "backend/internal/workflow/machine.go").read_text(encoding="utf-8")
styles_css = (root / "web/src/styles.css").read_text(encoding="utf-8")

phases = [
    "Draft",
    "Queued",
    "SpecPending",
    "SpecApproved",
    "Coding",
    "Verifying",
    "ReviewPending",
    "Blocked",
    "Merging",
    "Done",
    "Failed",
    "Canceled",
]
modes = ["gated", "auto"]
sources = ["web"]
adapters = ["claude", "codex", "pi", "dsh", "mock"]
sandbox_drivers = ["local", "docker"]
routes = [
    "/health",
    "/settings",
    "/projects",
    "/work-items",
    "/rerun",
    "/prioritize",
    "/approve-spec",
    "/approve-review",
    "/request-changes",
    "/unblock",
    "/mark-failed",
    "/cancel",
    "/preview-screenshot",
    "/events",
    "/files",
    "/file",
]

errors = []
for p in phases:
    for label, text in [
        ("openapi.yaml", openapi),
        ("TaskLifecycle.tla", tla),
        ("domain/types.go", go_domain),
        ("api/contract.ts", ts_contract),
    ]:
        if f'"{p}"' not in text and f"- {p}" not in text:
            errors.append(f"phase {p} missing in {label}")

for m in modes:
    for label, text in [
        ("openapi.yaml", openapi),
        ("TaskLifecycle.tla", tla),
        ("domain/types.go", go_domain),
        ("api/contract.ts", ts_contract),
    ]:
        if f'"{m}"' not in text and f"[{m}" not in text and f", {m}]" not in text:
            errors.append(f"mode {m} missing in {label}")

for s in sources:
    for label, text in [
        ("openapi.yaml", openapi),
        ("domain/types.go", go_domain),
        ("api/contract.ts", ts_contract),
    ]:
        if f'"{s}"' not in text and f"[{s}]" not in text:
            errors.append(f"source kind {s} missing in {label}")

for a in adapters:
    for label, text in [
        ("openapi.yaml", openapi),
        ("agent/factory.go", agent_factory),
        ("api/contract.ts", ts_contract),
        ("docs/features.md", features_doc),
    ]:
        if f'"{a}"' not in text and f"`{a}`" not in text and f"[{a}" not in text and f" {a}," not in text and f" {a}]" not in text:
            errors.append(f"agent adapter {a} missing in {label}")

for sb in sandbox_drivers:
    for label, text in [
        ("openapi.yaml", openapi),
        ("domain/types.go", go_domain),
        ("api/contract.ts", ts_contract),
        ("docs/features.md", features_doc),
    ]:
        if sb not in text:
            errors.append(f"sandbox driver {sb} missing in {label}")

for r in routes:
    for label, text in [
        ("openapi.yaml", openapi),
        ("api/server.go", go_server),
        ("api/client.ts" if r != "/preview-screenshot" else "ReviewPanel.tsx", ts_client if r != "/preview-screenshot" else (root / "web/src/components/ReviewPanel.tsx").read_text(encoding="utf-8") + openapi),
    ]:
        if r == "/preview-screenshot" and label == "ReviewPanel.tsx":
            continue
        if r not in text:
            errors.append(f"route {r} missing in {label}")

if errors:
    for e in errors:
        print("contract drift:", e, file=sys.stderr)
    sys.exit(1)

if (root / ".sstack/require-e2e").exists() and not (
    (root / "playwright.config.ts").exists() or (root / "playwright.config.js").exists()
):
    if (root / "e2e").exists():
        print(
            "invalid e2e/ directory: non-Playwright projects using ego-browser must store evidence outside e2e/ so scripts/verify.sh does not invoke Python playwright",
            file=sys.stderr,
        )
        sys.exit(1)

# Check TLA+ invariants stay aligned across TaskLifecycle.cfg, TaskLifecycle.tla, workflow/machine.go, and docs/features.md.
import re
invariants = re.findall(r"^\s*INVARIANT\s+([A-Za-z0-9_]+)\s*$", tla_cfg, re.M)
if not invariants:
    print("contract drift: no INVARIANT entries parsed from specs/TaskLifecycle.cfg", file=sys.stderr)
    sys.exit(1)
for inv in invariants:
    if f"{inv} ==" not in tla:
        errors.append(f"invariant {inv} missing definition in specs/TaskLifecycle.tla")
    if inv not in workflow_go:
        errors.append(f"invariant {inv} missing enforcement in backend/internal/workflow/machine.go")
    if inv != "TypeOK" and inv not in features_doc:
        errors.append(f"invariant {inv} missing documentation in docs/features.md")

# Check QueueScheduler.cfg invariants align with QueueScheduler.tla and docs/features.md.
queue_tla = (root / "specs/QueueScheduler.tla").read_text(encoding="utf-8")
queue_cfg = (root / "specs/QueueScheduler.cfg").read_text(encoding="utf-8")
q_invariants = re.findall(r"^\s*INVARIANT\s+([A-Za-z0-9_]+)\s*$", queue_cfg, re.M)
if not q_invariants:
    print("contract drift: no INVARIANT entries parsed from specs/QueueScheduler.cfg", file=sys.stderr)
    sys.exit(1)
for inv in q_invariants:
    if f"{inv} ==" not in queue_tla:
        errors.append(f"queue invariant {inv} missing definition in specs/QueueScheduler.tla")
    if inv != "TypeOK" and inv not in features_doc:
        errors.append(f"queue invariant {inv} missing documentation in docs/features.md")

# Check UnblockRequest.agentAdapter alignment across OpenAPI, Go domain, and TypeScript contract.
for label, needle, text in [
    ("openapi.yaml", "UnblockRequest", openapi),
    ("domain/types.go", "UnblockRequest", go_domain),
    ("api/contract.ts", "UnblockRequest", ts_contract),
]:
    if needle not in text or "agentAdapter" not in text:
        errors.append(f"UnblockRequest.agentAdapter missing in {label}")

# Check WorkItemArtifact and /artifacts/ alignment across OpenAPI, server, domain, contract, and ReviewPanel.
review_panel_tsx = (root / "web/src/components/ReviewPanel.tsx").read_text(encoding="utf-8")
for label, needle, text in [
    ("openapi.yaml", "WorkItemArtifact", openapi),
    ("domain/types.go", "WorkItemArtifact", go_domain),
    ("api/contract.ts", "WorkItemArtifact", ts_contract),
    ("ReviewPanel.tsx", "WorkItemArtifact", review_panel_tsx),
]:
    if needle not in text:
        errors.append(f"{needle} missing in {label}")
for label, text in [
    ("openapi.yaml", openapi),
    ("api/server.go", go_server),
    ("orchestrator.go", (root / "backend/internal/orchestrator/orchestrator.go").read_text(encoding="utf-8")),
]:
    if "/artifacts/" not in text:
        errors.append(f"/artifacts/ route/url missing in {label}")

# Check WorkItemType and itemType alignment across OpenAPI, Go domain, TS contract, and features doc.
for item_type in ["feature", "bugfix"]:
    for label, text in [
        ("openapi.yaml", openapi),
        ("domain/types.go", go_domain),
        ("api/contract.ts", ts_contract),
        ("docs/features.md", features_doc),
    ]:
        if item_type not in text:
            errors.append(f"WorkItemType {item_type} missing in {label}")
for label, text in [
    ("openapi.yaml", openapi),
    ("domain/types.go", go_domain),
    ("api/contract.ts", ts_contract),
]:
    if "itemType" not in text:
        errors.append(f"itemType field missing in {label}")

# Check parentWorkItemId alignment across OpenAPI, Go domain, and TypeScript contract.
for label, text in [
    ("openapi.yaml", openapi),
    ("domain/types.go", go_domain),
    ("api/contract.ts", ts_contract),
]:
    if "parentWorkItemId" not in text:
        errors.append(f"parentWorkItemId missing in {label}")

# Check CSS structural guards against sticky header interception and grid horizontal overflow.
if ".topbar" in styles_css and "position: sticky" in styles_css:
    if "scroll-padding-top" not in styles_css or "scroll-margin-top" not in styles_css:
        errors.append("web/src/styles.css: sticky .topbar requires scroll-padding-top and scroll-margin-top")
if ".layout" in styles_css and "grid-template-columns" in styles_css:
    if "min-width: 0" not in styles_css:
        errors.append("web/src/styles.css: .layout grid requires min-width: 0 on columns")

# Check UI walkthrough coverage guard so core features cannot be silently omitted from 50-e2e-ego.sh.
e2e_ego_sh = (root / "scripts/verify.d/50-e2e-ego.sh").read_text(encoding="utf-8")
required_e2e_markers = [
    "agent-adapter-select",
    "sandbox-driver-select",
    "max-concurrency-select",
    "btn-open-projects",
    "btn-delete-project-",
    "create-error",
    "btn-approve-spec",
    "preview-link",
    "btn-request-changes",
    "btn-approve-review",
    "blocked-panel",
    "blocked-reason",
    "unblock-agent-select",
    "btn-unblock",
    "btn-mark-failed",
    "btn-rerun-item",
    "btn-cancel-item",
    "btn-delete-item",
    "search-work-items",
    "filter-tab-",
    "filter-tab-queued",
    "queued-panel",
    "btn-prioritize-item",
    "btn-cancel-queued-item",
    "step-trace-panel",
    "toggle-only-changed",
    "file-content-preview",
    "mode-auto",
    "btn-followup-item",
    "followup-context-banner",
    "link-parent-item",
    "item-type-feature",
    "item-type-bugfix",
    "type-filter-bugfix",
    "detail-item-type",
    "child-work-items",
    "btn-done-bugfix",
    "delivery-artifacts-gallery",
    "artifact-lightbox",
]
for marker in required_e2e_markers:
    if marker not in e2e_ego_sh:
        errors.append(f"50-e2e-ego.sh missing required feature testid coverage: {marker}")

# Check verify.sh prunes runtime workspace directory ./.ouroboros-data.
verify_sh = (root / "scripts/verify.sh").read_text(encoding="utf-8")
if verify_sh.count("./.ouroboros-data") < 4:
    errors.append("scripts/verify.sh must prune ./.ouroboros-data in Go, shellcheck, and TLA+ find scans")

if errors:
    for e in errors:
        print("contract drift:", e, file=sys.stderr)
    sys.exit(1)

print("contract-sync ok: 12 phases, 2 modes, 2 sandboxes, source=web, 5 adapters, 16 routes, invariants, css & e2e coverage guards aligned")
PY
