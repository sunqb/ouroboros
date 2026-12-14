#!/usr/bin/env bash
# Fail if a build artifact is missing, empty, or older than any of its sources.
# Intended for scripts/verify.d hooks and UI walkthroughs. Prefer rebuilding
# first; use this when a rebuild is expensive and you only want a staleness gate.
#
# Usage:
#   scripts/check-artifact-fresh.sh ARTIFACT_DIR SOURCE_DIR [SOURCE_DIR...]
#
# Exit 0 if the newest file under ARTIFACT_DIR is at least as new as every
# regular file under the source directories (after pruning VCS and dependency
# trees). Exit 1 otherwise, and print the first stale or missing path.
set -euo pipefail

usage() {
  printf 'usage: %s ARTIFACT_DIR SOURCE_DIR [SOURCE_DIR...]\n' "$(basename "$0")" >&2
  exit 2
}

[ "$#" -ge 2 ] || usage

# Print epoch seconds for a regular file. GNU stat first, then BSD stat.
mtime_of() {
  local path="$1"
  if stat -c '%Y' "$path" >/dev/null 2>&1; then
    stat -c '%Y' "$path"
    return 0
  fi
  if stat -f '%m' "$path" >/dev/null 2>&1; then
    stat -f '%m' "$path"
    return 0
  fi
  printf 'error: cannot read mtime of %s (need GNU or BSD stat)\n' "$path" >&2
  return 1
}

# True if $1 should be ignored while walking sources (deps, VCS, build output).
is_pruned_source() {
  case "/$1/" in
    */.git/*|*/node_modules/*|*/.venv/*|*/venv/*|*/dist/*|*/dist-demo/*|*/build/*|*/out/*|*/coverage/*|*/target/*)
      return 0
      ;;
  esac
  return 1
}

# List regular files under $1, one path per line.
# If $1 is a file, print that path. When pruning is on, skip dep/VCS/build trees
# so a walk of the project root does not compare the artifact against itself.
list_files() {
  local root="$1" prune="${2:-0}"
  if [ -f "$root" ]; then
    printf '%s\n' "$root"
    return 0
  fi
  [ -d "$root" ] || return 0
  local path
  while IFS= read -r path; do
    [ -n "$path" ] || continue
    if [ "$prune" -eq 1 ] && is_pruned_source "${path#./}"; then
      continue
    fi
    printf '%s\n' "$path"
  done < <(find "$root" -type f ! -path '*/.git/*' ! -path '*/node_modules/*' \
      ! -path '*/.venv/*' ! -path '*/venv/*' | sort)
}

ARTIFACT="$1"
shift

if [ ! -d "$ARTIFACT" ]; then
  printf 'stale: artifact directory %s does not exist\n' "$ARTIFACT" >&2
  exit 1
fi

newest_mtime=""
newest_path=""
while IFS= read -r path; do
  [ -n "$path" ] || continue
  mt="$(mtime_of "$path")"
  if [ -z "$newest_mtime" ] || [ "$mt" -gt "$newest_mtime" ]; then
    newest_mtime="$mt"
    newest_path="$path"
  fi
done < <(list_files "$ARTIFACT" 0)

if [ -z "$newest_mtime" ]; then
  printf 'stale: artifact directory %s is empty\n' "$ARTIFACT" >&2
  exit 1
fi

for src in "$@"; do
  if [ ! -e "$src" ]; then
    printf 'stale: source path %s does not exist\n' "$src" >&2
    exit 1
  fi
  while IFS= read -r path; do
    [ -n "$path" ] || continue
    mt="$(mtime_of "$path")"
    if [ "$mt" -gt "$newest_mtime" ]; then
      printf 'stale: %s is newer than %s\n' "$path" "$newest_path" >&2
      exit 1
    fi
  done < <(list_files "$src" 1)
done

printf 'fresh: %s is at least as new as the given sources\n' "$newest_path"
exit 0
