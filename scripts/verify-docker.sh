#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

if ! command -v docker >/dev/null 2>&1; then
  echo "docker CLI not installed" >&2
  exit 1
fi
if ! docker info --format '{{.ServerVersion}}' >/dev/null 2>&1; then
  echo "docker daemon is not running (start Docker Desktop / colima / orbstack first)" >&2
  exit 1
fi

mkdir -p "${ROOT}/.ouroboros-data"
SMOKE_DIR="$(mktemp -d "${ROOT}/.ouroboros-data/docker-smoke.XXXXXX")"
trap 'rm -rf "$SMOKE_DIR"' EXIT

cd backend
OUROBOROS_VERIFY_DOCKER=1 OUROBOROS_DOCKER_SMOKE_DIR="$SMOKE_DIR" go test -v -count=1 -run TestDockerDriverRealContainerSmoke ./internal/sandbox
