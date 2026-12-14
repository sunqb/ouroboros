#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT"

HOOK_SKIP="${SSTACK_HOOK_SKIP:-78}"

if ! command -v docker >/dev/null 2>&1; then
  printf 'docker CLI not installed; skipping real container check\n' >&2
  exit "$HOOK_SKIP"
fi
if ! docker info --format '{{.ServerVersion}}' >/dev/null 2>&1; then
  printf 'docker daemon not running; skipping real container check (run make verify-docker when daemon is active)\n' >&2
  exit "$HOOK_SKIP"
fi

bash scripts/verify-docker.sh
