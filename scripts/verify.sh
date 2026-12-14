#!/usr/bin/env bash
# sstack verify: run whatever checks this project actually has.
# Missing tools or configs are skipped. A step that runs and fails fails the script.
# Language suites follow .sstack/preset when present, so a TypeScript project
# does not print unrelated python/java/go skips.
#
# Usage:
#   bash scripts/verify.sh          # full run (the only evidence of "done")
#   bash scripts/verify.sh --quick  # skip UI walkthrough / e2e hooks
#   bash scripts/verify.sh --help
#
# Long runs: launch this in the background and write a log, for example
#   mkdir -p logs
#   bash scripts/verify.sh >logs/verify.log 2>&1
# --quick is for iteration only; do not claim the work is finished from it.
set -u
set -o pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT" || exit 1

HOOK_SKIP="${SSTACK_HOOK_SKIP:-78}"
QUICK=0

usage() {
  cat <<'USAGE'
用法:
  bash scripts/verify.sh [--quick|-q]
  bash scripts/verify.sh -h|--help

  --quick, -q   跳过 UI 走查（Playwright 与声明了 e2e 的 verify.d 钩子）。
                只用于迭代；不能当作「已完成」的证据。
                也可用环境变量 SSTACK_VERIFY_QUICK=1。

钩子退出码:
  0     通过
  78    跳过（可用 SSTACK_HOOK_SKIP 覆盖）。若该钩子满足一项必跑检查
        （.sstack/require-e2e 或 .sstack/require-tlc），跳过算失败。
  其他  失败，整个 verify 失败。
USAGE
}

if [ "${SSTACK_VERIFY_QUICK:-0}" = 1 ]; then
  QUICK=1
fi

while [ "$#" -gt 0 ]; do
  case "$1" in
    -h|--help)
      usage
      exit 0
      ;;
    --quick|-q)
      QUICK=1
      shift
      ;;
    --)
      shift
      break
      ;;
    -*)
      printf 'error: unknown option %s (see --help)\n' "$1" >&2
      exit 2
      ;;
    *)
      printf 'error: unexpected argument %s (see --help)\n' "$1" >&2
      exit 2
      ;;
  esac
done

passed=0
skipped=0
failed=0
failures=()

is_exec() { command -v "$1" >/dev/null 2>&1; }

require_tlc() { [ -f .sstack/require-tlc ]; }
require_e2e() { [ -f .sstack/require-e2e ]; }

# Prefer a project-local tools/tlc wrapper: it can use a portable JDK at
# ~/.sstack/tools/jdk even when `java` is not on PATH.
# Prints a command prefix as one line of words
# (either "./tools/tlc", "tlc", "tlc2", or "java -XX:+UseParallelGC -cp JAR tlc2.TLC").
find_tlc_invocation() {
  if [ -x ./tools/tlc ]; then
    printf '%s\n' ./tools/tlc
    return 0
  fi
  if is_exec tlc; then
    printf '%s\n' tlc
    return 0
  fi
  if is_exec tlc2; then
    printf '%s\n' tlc2
    return 0
  fi
  if [ -x "${HOME:-}/.sstack/tools/jdk/bin/java" ]; then
    export PATH="${HOME}/.sstack/tools/jdk/bin:${PATH}"
  fi
  if is_exec java; then
    local jar
    for jar in \
      "${TLA2TOOLS_JAR:-}" \
      "./tools/tla2tools.jar" \
      "${HOME:-}/.sstack/tools/tla2tools.jar"
    do
      [ -n "$jar" ] && [ -f "$jar" ] || continue
      printf 'java -XX:+UseParallelGC -cp %s tlc2.TLC\n' "$jar"
      return 0
    done
  fi
  return 1
}

skip() {
  printf 'skip: %s (%s)\n' "$1" "$2"
  skipped=$((skipped + 1))
}

pass() {
  printf 'pass: %s\n' "$1"
  passed=$((passed + 1))
}

fail() {
  printf 'fail: %s\n' "$1"
  failed=$((failed + 1))
  failures+=("$1")
}

run_named() {
  local name="$1"
  shift
  local log
  log="$(mktemp)"
  if "$@" >"$log" 2>&1; then
    pass "$name"
    rm -f "$log"
    return 0
  fi
  fail "$name"
  cat "$log"
  rm -f "$log"
  return 1
}

has_npm_script() {
  local script="$1"
  python3 -c '
import json, sys
try:
    data = json.load(open("package.json"))
except Exception:
    sys.exit(1)
s = (data.get("scripts") or {}).get(sys.argv[1], "") or ""
sys.exit(0 if str(s).strip() else 1)
' "$script" 2>/dev/null
}

npm_script_is_placeholder() {
  python3 -c '
import json, re, sys
try:
    data = json.load(open("package.json"))
except Exception:
    sys.exit(1)
s = (data.get("scripts") or {}).get("test", "") or ""
sys.exit(0 if re.search(r"no test specified", s, re.I) else 1)
' 2>/dev/null
}

has_eslint_config() {
  local f
  for f in eslint.config.js eslint.config.mjs eslint.config.cjs eslint.config.ts; do
    [ -f "$f" ] && return 0
  done
  return 1
}

looks_like_js_project() { [ -f package.json ]; }

looks_like_python_project() {
  [ -f pyproject.toml ] || [ -f requirements.txt ] || [ -f requirements-dev.txt ] \
    || [ -f setup.cfg ] || [ -f setup.py ] || [ -f pyproject.sstack.toml ]
}

looks_like_java_project() {
  [ -f pom.xml ] || [ -f build.gradle ] || [ -f build.gradle.kts ]
}

looks_like_go_project() { [ -f go.mod ]; }

file_mentions() {
  local pattern="$1"
  shift
  local f
  for f in "$@"; do
    [ -f "$f" ] || continue
    grep -Eiq -- "$pattern" "$f" && return 0
  done
  return 1
}

# --- Preset: only run language suites that belong to this project ---
# .sstack/preset is written by sstack-init. If it is missing, infer a single
# language from the same signals as init; if several match, run each match
# (and still do not print skips for languages that are not present).
PRESET=""
if [ -f .sstack/preset ]; then
  PRESET="$(tr -d '[:space:]' < .sstack/preset || true)"
  PRESET="$(printf '%s' "$PRESET" | tr '[:upper:]' '[:lower:]')"
fi
if [ -z "$PRESET" ]; then
  _signals=()
  looks_like_js_project && _signals+=(typescript)
  looks_like_python_project && _signals+=(python)
  looks_like_java_project && _signals+=(java)
  looks_like_go_project && _signals+=(go)
  if [ "${#_signals[@]}" -eq 1 ]; then
    PRESET="${_signals[0]}"
  fi
  unset _signals
fi

run_js=0
run_py=0
run_java=0
run_go=0
case "$PRESET" in
  typescript|ts|js|node|frontend) run_js=1 ;;
  python|py|python3) run_py=1 ;;
  java|maven|gradle) run_java=1 ;;
  go|golang) run_go=1 ;;
  shell|sh|generic|other) ;;
  *)
    looks_like_js_project && run_js=1
    looks_like_python_project && run_py=1
    looks_like_java_project && run_java=1
    looks_like_go_project && run_go=1
    ;;
esac

# --- Hook discovery ---
# A hook satisfies e2e or tlc when its name matches, or when it contains a
# marker comment:  # sstack-satisfies: e2e
hook_dir="scripts/verify.d"
HOOKS=()
if [ -d "$hook_dir" ]; then
  while IFS= read -r hook; do
    [ -n "$hook" ] || continue
    HOOKS+=("$hook")
  done < <(find "$hook_dir" -maxdepth 1 -type f ! -name '.*' ! -name '*.md' -perm -u+x | sort)
fi

hook_has_marker() {
  local hook="$1" kind="$2"
  grep -Eiq '^[[:space:]]*(#|//)[[:space:]]*sstack-satisfies:[[:space:]]*'"$kind"'([[:space:]]|$)' "$hook" 2>/dev/null
}

hook_satisfies_e2e() {
  local hook="$1" base
  base="$(basename "$hook")"
  case "$base" in
    e2e|e2e.*|e2e-*|*smoke*|*e2e*) return 0 ;;
  esac
  hook_has_marker "$hook" e2e
}

hook_satisfies_tlc() {
  local hook="$1" base
  base="$(basename "$hook")"
  case "$base" in
    tlc|tlc.*|tlc-*|tla|tla.*|tla-*|*tla*|*tlc*) return 0 ;;
  esac
  hook_has_marker "$hook" tlc || hook_has_marker "$hook" tla
}

has_e2e_hook=0
for hook in "${HOOKS[@]+"${HOOKS[@]}"}"; do
  [ -n "$hook" ] || continue
  hook_satisfies_e2e "$hook" && has_e2e_hook=1
done

hook_is_required() {
  local hook="$1"
  if hook_satisfies_e2e "$hook" && require_e2e; then
    return 0
  fi
  if hook_satisfies_tlc "$hook" && require_tlc; then
    return 0
  fi
  return 1
}

# --- TypeScript / JavaScript ---
if [ "$run_js" -eq 1 ]; then
  if has_npm_script typecheck; then
    run_named "npm run typecheck" npm run typecheck
  elif [ -f tsconfig.json ] || [ -f tsconfig.strict.json ]; then
    if [ -x node_modules/.bin/tsc ]; then
      run_named "tsc --noEmit" ./node_modules/.bin/tsc --noEmit
    elif command -v tsc >/dev/null 2>&1; then
      run_named "tsc --noEmit" tsc --noEmit
    else
      skip "typecheck" "found tsconfig but tsc is not installed"
    fi
  else
    skip "typecheck" "package.json present but no typecheck script or tsconfig"
  fi

  if has_npm_script lint; then
    run_named "npm run lint" npm run lint
  elif has_eslint_config; then
    if [ -x node_modules/.bin/eslint ]; then
      run_named "eslint" ./node_modules/.bin/eslint .
    elif command -v eslint >/dev/null 2>&1; then
      run_named "eslint" eslint .
    else
      skip "lint" "found eslint config but eslint is not installed"
    fi
  else
    skip "lint" "no lint script or eslint config"
  fi

  if has_npm_script test && ! npm_script_is_placeholder; then
    run_named "npm test" npm test
  elif [ -x node_modules/.bin/vitest ] || [ -f vitest.config.ts ] || [ -f vitest.config.js ]; then
    if [ -x node_modules/.bin/vitest ]; then
      run_named "vitest" ./node_modules/.bin/vitest run
    else
      skip "test" "vitest config found but vitest is not installed"
    fi
  elif [ -f jest.config.js ] || [ -f jest.config.ts ] || [ -f jest.config.mjs ]; then
    if [ -x node_modules/.bin/jest ]; then
      run_named "jest" ./node_modules/.bin/jest
    else
      skip "test" "jest config found but jest is not installed"
    fi
  else
    skip "test" "no usable npm test / vitest / jest setup (placeholder npm test is ignored)"
  fi
fi

# --- Python ---
if [ "$run_py" -eq 1 ]; then
  if is_exec ruff; then
    run_named "ruff check" ruff check .
  else
    skip "ruff" "ruff not installed"
  fi

  if is_exec mypy; then
    run_named "mypy" mypy .
  elif is_exec pyright; then
    run_named "pyright" pyright
  else
    skip "python typecheck" "mypy and pyright not installed"
  fi

  if is_exec pytest; then
    pytest_log="$(mktemp)"
    pytest >"$pytest_log" 2>&1
    pytest_rc=$?
    if [ "$pytest_rc" -eq 0 ]; then
      pass "pytest"
    elif [ "$pytest_rc" -eq 5 ]; then
      skip "pytest" "no tests collected"
    else
      fail "pytest"
      cat "$pytest_log"
    fi
    rm -f "$pytest_log"
  else
    skip "pytest" "pytest not installed"
  fi
fi

# --- Java (Maven / Gradle) ---
if [ "$run_java" -eq 1 ]; then
  maven_cmd=""
  if [ -f pom.xml ]; then
    if [ -x ./mvnw ]; then
      maven_cmd="./mvnw"
    elif is_exec mvn; then
      maven_cmd="mvn"
    fi
    if [ -n "$maven_cmd" ]; then
      run_named "maven test" $maven_cmd -B -q test
      if file_mentions 'spotless' pom.xml; then
        run_named "maven spotless:check" $maven_cmd -B -q spotless:check
      else
        skip "maven spotless" "spotless not configured in pom.xml"
      fi
      if file_mentions 'checkstyle' pom.xml; then
        run_named "maven checkstyle:check" $maven_cmd -B -q checkstyle:check
      else
        skip "maven checkstyle" "checkstyle not configured in pom.xml"
      fi
    else
      skip "maven" "found pom.xml but mvnw/mvn is not available"
    fi
  fi

  gradle_cmd=""
  if [ -f build.gradle ] || [ -f build.gradle.kts ]; then
    if [ -x ./gradlew ]; then
      gradle_cmd="./gradlew"
    elif is_exec gradle; then
      gradle_cmd="gradle"
    fi
    if [ -n "$gradle_cmd" ]; then
      run_named "gradle test" $gradle_cmd --quiet test
      if file_mentions 'spotless' build.gradle build.gradle.kts settings.gradle settings.gradle.kts; then
        run_named "gradle spotlessCheck" $gradle_cmd --quiet spotlessCheck
      else
        skip "gradle spotless" "spotless not configured"
      fi
      if file_mentions 'checkstyle' build.gradle build.gradle.kts settings.gradle settings.gradle.kts; then
        run_named "gradle checkstyleMain" $gradle_cmd --quiet checkstyleMain
      else
        skip "gradle checkstyle" "checkstyle not configured"
      fi
    else
      skip "gradle" "found Gradle build file but gradlew/gradle is not available"
    fi
  fi
fi

# --- Go ---
if [ "$run_go" -eq 1 ]; then
  if ! is_exec go; then
    skip "go" "go toolchain is not installed"
  else
    go_files="$(find . \( -path './.git' -o -path './vendor' -o -path './.ouroboros-data' \) -prune -o -name '*.go' -type f -print | sed 's|^\./||' | sort)"
    if [ -z "$go_files" ]; then
      skip "gofmt" "no .go files"
    else
      unformatted="$(printf '%s\n' "$go_files" | xargs gofmt -l)"
      if [ -n "$unformatted" ]; then
        fail "gofmt -l"
        printf '%s\n' "$unformatted"
      else
        pass "gofmt -l"
      fi
    fi
    run_named "go vet" go vet ./...
    run_named "go test" go test ./...
    if is_exec golangci-lint; then
      run_named "golangci-lint" golangci-lint run
    else
      skip "golangci-lint" "golangci-lint not installed"
    fi
  fi
fi

# --- Shell ---
if is_exec shellcheck; then
  filtered=()
  while IFS= read -r f; do
    [ -f "$f" ] || continue
    case "$f" in
      *.md) continue ;;
    esac
    if head -n 1 "$f" | grep -qE '^#!.*(bash|sh)'; then
      filtered+=("$f")
    elif [[ "$f" == *.sh ]]; then
      filtered+=("$f")
    fi
  done < <(find . \
    \( -path './.git' -o -path './node_modules' -o -path './web/node_modules' -o -path './.ouroboros-data' -o -path './.venv' -o -path './venv' \
       -o -path './dist' -o -path './build' \) -prune -o \
    -type f \( -name '*.sh' -o -path './scripts/*' \) -print | sed 's|^\./||' | sort)

  if [ "${#filtered[@]}" -eq 0 ]; then
    skip "shellcheck" "no shell scripts found"
  else
    run_named "shellcheck" shellcheck "${filtered[@]}"
  fi
else
  skip "shellcheck" "shellcheck not installed"
fi

# --- TLA+ ---
# Optional (default, including yetone): skip if no specs or no TLC.
# Required (poteto when .sstack/require-tlc is present): missing TLC, missing
# specs, or a spec without a matching .cfg is a failure, not a skip.
#
# Config pairing: a .cfg in the same directory is bound to the longest .tla
# stem that is a prefix of the cfg stem. Exact matches (Foo.cfg) and extra
# configs (FooFull.cfg, Foo.full.cfg, Foo-full.cfg, Foo_full.cfg) are all
# collected. Per-model flags come from a sidecar Foo.tlc-flags or
# FooFull.tlc-flags (whitelist only: -deadlock, -workers, -dfid, -lncheck,
# -coverage, -nowarning, -terse, -cleanup).
# Every TLC run gets a temporary -metadir so states/ is not left in the repo.
tla_files=()
while IFS= read -r f; do
  [ -n "$f" ] || continue
  tla_files+=("$f")
done < <(find . \( -path './.git' -o -path './node_modules' -o -path './tools' -o -path './.ouroboros-data' \) -prune -o -name '*.tla' -type f -print 2>/dev/null | sort)

cfg_stem_matches_spec() {
  local cfg_stem="$1" spec_stem="$2"
  case "$cfg_stem" in
    "$spec_stem"|"$spec_stem".*|"$spec_stem"-*|"$spec_stem"_*) return 0 ;;
  esac
  case "$cfg_stem" in
    "$spec_stem"[A-Z]*) return 0 ;;
  esac
  return 1
}

# Print "spec<TAB>cfg" lines for every bound config.
list_tla_runs() {
  local cfg cfg_dir cfg_stem
  local spec spec_dir spec_stem
  local best best_len len
  while IFS= read -r cfg; do
    [ -n "$cfg" ] || continue
    cfg_dir="$(dirname "$cfg")"
    cfg_stem="$(basename "$cfg" .cfg)"
    best=""
    best_len=0
    for spec in "${tla_files[@]}"; do
      spec_dir="$(dirname "$spec")"
      [ "$spec_dir" = "$cfg_dir" ] || continue
      spec_stem="$(basename "$spec" .tla)"
      if cfg_stem_matches_spec "$cfg_stem" "$spec_stem"; then
        len=${#spec_stem}
        if [ "$len" -gt "$best_len" ]; then
          best="$spec"
          best_len=$len
        fi
      fi
    done
    if [ -n "$best" ]; then
      printf '%s\t%s\n' "$best" "$cfg"
    fi
  done < <(find . \( -path './.git' -o -path './node_modules' -o -path './tools' -o -path './.ouroboros-data' \) -prune -o -name '*.cfg' -type f -print 2>/dev/null | sort)
}

# Validate and print whitespace-separated extra TLC flags from a sidecar file.
# Prints nothing (and returns 0) if the file is missing. Returns 1 on a bad token.
read_tlc_flags() {
  local file="$1"
  [ -f "$file" ] || return 0
  local raw word expect=""
  raw="$(sed -e 's/#.*//' -e 's/[[:space:]]\+/ /g' "$file" | tr '\n' ' ')"
  # shellcheck disable=SC2086
  set -- $raw
  for word in "$@"; do
    [ -n "$word" ] || continue
    if [ -n "$expect" ]; then
      case "$expect" in
        workers)
          case "$word" in
            auto|[0-9]|[0-9][0-9]|[0-9][0-9][0-9]) printf '%s ' "$word" ;;
            *) printf 'invalid value in %s: %s (expected workers count or auto)\n' "$file" "$word" >&2; return 1 ;;
          esac
          ;;
        dfid)
          case "$word" in
            [0-9]|[0-9][0-9]|[0-9][0-9][0-9]) printf '%s ' "$word" ;;
            *) printf 'invalid value in %s: %s (expected integer)\n' "$file" "$word" >&2; return 1 ;;
          esac
          ;;
        lncheck)
          case "$word" in
            final|full) printf '%s ' "$word" ;;
            *) printf 'invalid value in %s: %s (expected final or full)\n' "$file" "$word" >&2; return 1 ;;
          esac
          ;;
      esac
      expect=""
      continue
    fi
    case "$word" in
      -deadlock|-nowarning|-terse|-coverage|-cleanup)
        printf '%s ' "$word"
        ;;
      -workers) printf '%s ' "$word"; expect=workers ;;
      -dfid) printf '%s ' "$word"; expect=dfid ;;
      -lncheck) printf '%s ' "$word"; expect=lncheck ;;
      *)
        printf 'unsupported flag in %s: %s\n' "$file" "$word" >&2
        printf 'allowed: -deadlock -nowarning -terse -coverage -cleanup -workers N|auto -dfid N -lncheck final|full\n' >&2
        return 1
        ;;
    esac
  done
  if [ -n "$expect" ]; then
    printf 'missing value after flag in %s\n' "$file" >&2
    return 1
  fi
  return 0
}

flags_for_tla_run() {
  local spec="$1" cfg="$2"
  local flags="" candidate
  for candidate in "${cfg%.cfg}.tlc-flags" "${spec%.tla}.tlc-flags"; do
    [ -f "$candidate" ] || continue
    if ! flags="$(read_tlc_flags "$candidate")"; then
      return 1
    fi
    printf '%s' "$flags"
    return 0
  done
  return 0
}

run_tlc_config() {
  local spec="$1" cfg="$2"
  local name flags metadir rc=0
  name="tlc $(basename "$cfg")"
  if ! flags="$(flags_for_tla_run "$spec" "$cfg")"; then
    fail "$name"
    printf 'rejected tlc-flags sidecar for %s\n' "$cfg"
    return 1
  fi
  metadir="$(mktemp -d "${TMPDIR:-/tmp}/sstack-tlc.XXXXXX")"
  # shellcheck disable=SC2086
  if run_named "$name" "${tlc_words[@]}" -metadir "$metadir" $flags -config "$cfg" "$spec"; then
    rc=0
  else
    rc=1
  fi
  rm -rf "$metadir"
  return "$rc"
}

if require_tlc && [ "${#tla_files[@]}" -eq 0 ]; then
  fail "tla+"
  printf 'required formal models (.sstack/require-tlc) but no .tla specs were found under spec/, specs/, or elsewhere\n'
elif [ "${#tla_files[@]}" -eq 0 ]; then
  skip "tla+" "no .tla specs"
else
  tlc_line=""
  if tlc_line="$(find_tlc_invocation)"; then
    # shellcheck disable=SC2206
    tlc_words=($tlc_line)
    tla_runs=()
    while IFS= read -r line; do
      [ -n "$line" ] || continue
      tla_runs+=("$line")
    done < <(list_tla_runs)
    covered_specs=()
    if [ "${#tla_runs[@]}" -gt 0 ]; then
      for line in "${tla_runs[@]}"; do
        spec="${line%%	*}"
        cfg="${line#*	}"
        covered_specs+=("$spec")
        run_tlc_config "$spec" "$cfg" || true
      done
    fi
    for spec in "${tla_files[@]}"; do
      spec_covered=0
      for covered in "${covered_specs[@]+"${covered_specs[@]}"}"; do
        [ "$covered" = "$spec" ] && spec_covered=1 && break
      done
      if [ "$spec_covered" -eq 0 ]; then
        name="tlc $(basename "$spec")"
        if require_tlc; then
          fail "$name"
          printf '%s has no matching .cfg (accepted names: %s.cfg, %sFull.cfg, %s.full.cfg, %s-full.cfg)\n' \
            "$spec" "$(basename "$spec" .tla)" "$(basename "$spec" .tla)" "$(basename "$spec" .tla)" "$(basename "$spec" .tla)"
        else
          skip "$name" "no matching .cfg"
        fi
      fi
    done
  elif require_tlc; then
    fail "tla+"
    printf 'required formal models but TLC was not found. Install a JDK and run bin/sstack-install-tlc, or put tla2tools.jar at tools/tla2tools.jar\n'
  else
    skip "tla+" "found .tla specs but tlc/tlc2/tla2tools.jar is not available"
  fi
fi

# --- E2E / Playwright ---
# Optional (default): skip if no config, no browser runner, or no base URL.
# Required (poteto when .sstack/require-e2e is present): missing runner or
# missing tests is a failure. The project should start its own app (for
# example Playwright webServer) so a manually exported base URL is not required.
# A scripts/verify.d hook can satisfy this requirement (name matches *smoke*
# / e2e*, or the file contains `# sstack-satisfies: e2e`) so a project can
# keep its own walkthrough without forking verify.sh.
# UI walkthroughs must build first or confirm the artifact is newer than
# sources (see scripts/check-artifact-fresh.sh). --quick skips this section.
has_playwright_config=0
if [ -f playwright.config.ts ] || [ -f playwright.config.js ] || [ -d e2e ]; then
  has_playwright_config=1
fi

if [ "$QUICK" -eq 1 ]; then
  if [ "$has_playwright_config" -eq 1 ] || [ "$has_e2e_hook" -eq 1 ] || require_e2e; then
    skip "e2e" "--quick / SSTACK_VERIFY_QUICK skips UI walkthroughs; not evidence of completion"
  fi
elif require_e2e && [ "$has_playwright_config" -eq 0 ] && [ "$has_e2e_hook" -eq 0 ]; then
  fail "e2e"
  printf 'required UI verification (.sstack/require-e2e) but no playwright config, e2e/ directory, or e2e-satisfying scripts/verify.d hook was found\n'
elif [ "$has_playwright_config" -eq 0 ]; then
  if [ "$has_e2e_hook" -eq 1 ]; then
    : # satisfied by a hook; the hook section will run it
  else
    skip "playwright" "no playwright config, e2e/ directory, or e2e-satisfying verify.d hook"
  fi
else
  pw_cmd=""
  if [ -x node_modules/.bin/playwright ]; then
    pw_cmd="./node_modules/.bin/playwright"
  elif command -v playwright >/dev/null 2>&1; then
    pw_cmd="playwright"
  fi
  if [ -z "$pw_cmd" ]; then
    if require_e2e && [ "$has_e2e_hook" -eq 0 ]; then
      fail "playwright"
      printf 'required UI verification but playwright is not installed (and no e2e-satisfying verify.d hook is present)\n'
    elif require_e2e && [ "$has_e2e_hook" -eq 1 ]; then
      skip "playwright" "playwright is not installed; e2e will be provided by a verify.d hook"
    else
      skip "playwright" "playwright is not installed"
    fi
  elif require_e2e; then
    run_named "playwright" "$pw_cmd" test || true
  elif [ -z "${SSTACK_E2E_BASE_URL:-}" ] && [ -z "${PLAYWRIGHT_BASE_URL:-}" ]; then
    skip "playwright" "set SSTACK_E2E_BASE_URL (or PLAYWRIGHT_BASE_URL) to enable, or add Playwright webServer and .sstack/require-e2e"
  else
    run_named "playwright" "$pw_cmd" test || true
  fi
fi

# --- Extension hooks ---
run_hook() {
  local hook="$1"
  local name
  name="hook $(basename "$hook")"
  if [ "$QUICK" -eq 1 ] && hook_satisfies_e2e "$hook"; then
    # Already announced a combined e2e skip above; still count this hook as skipped
    # only if we did not already skip the whole e2e section for this hook? Count it
    # so the summary reflects that the hook did not run. Keep a single skip if
    # possible: skip per hook so the name is visible.
    skip "$name" "--quick skips UI walkthrough hooks"
    return 0
  fi
  local log rc
  log="$(mktemp)"
  if "$hook" >"$log" 2>&1; then
    rc=0
  else
    rc=$?
  fi
  if [ "$rc" -eq 0 ]; then
    pass "$name"
    rm -f "$log"
    return 0
  fi
  if [ "$rc" -eq "$HOOK_SKIP" ]; then
    if hook_is_required "$hook"; then
      fail "$name"
      printf 'hook exited %s (skip) but this check is required\n' "$HOOK_SKIP"
      cat "$log"
      rm -f "$log"
      return 1
    fi
    skip "$name" "hook exited $HOOK_SKIP (skip)"
    rm -f "$log"
    return 0
  fi
  fail "$name"
  cat "$log"
  rm -f "$log"
  return 1
}

if [ -d "$hook_dir" ]; then
  if [ "${#HOOKS[@]}" -eq 0 ]; then
    skip "verify.d" "no executable hooks"
  else
    for hook in "${HOOKS[@]}"; do
      run_hook "$hook" || true
    done
  fi
fi

echo
if [ "$QUICK" -eq 1 ]; then
  echo "verify summary: passed=$passed skipped=$skipped failed=$failed (quick; UI walkthroughs were skipped)"
else
  echo "verify summary: passed=$passed skipped=$skipped failed=$failed"
fi
if [ "$failed" -gt 0 ]; then
  printf '  failed steps: %s\n' "${failures[*]}"
  exit 1
fi
exit 0
