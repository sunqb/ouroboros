#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "$ROOT/web"

if [ ! -d node_modules ]; then
  echo "web/node_modules missing; run npm install in web/" >&2
  exit 1
fi

npx tsc --noEmit
npm run build
