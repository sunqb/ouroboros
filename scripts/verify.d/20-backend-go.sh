#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT/backend"

unformatted="$(gofmt -l .)"
if [ -n "$unformatted" ]; then
  printf 'unformatted Go files:\n%s\n' "$unformatted" >&2
  exit 1
fi

go vet ./...
go test -race ./...
mkdir -p bin
go build -o bin/ouroboros ./cmd/ouroboros
