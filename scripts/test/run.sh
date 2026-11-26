#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
GROUPS_FILE="$ROOT/scripts/test/groups.json"

GROUP="${GROUP:-all}"
TIER="${TIER:-standard}"
NOCACHE="${NOCACHE:-0}"
UNIT_ONLY=0
BACKEND_ONLY=0
FRONTEND_ONLY=0
LIST_ONLY=0

while (($#)); do
  case "$1" in
    --unit-only) UNIT_ONLY=1 ;;
    --backend-only) BACKEND_ONLY=1 ;;
    --frontend-only) FRONTEND_ONLY=1 ;;
    --no-cache) NOCACHE=1 ;;
    --list) LIST_ONLY=1 ;;
    *)
      echo "unknown option: $1" >&2
      exit 2
      ;;
  esac
  shift
done

if [[ "$TIER" != "standard" && "$TIER" != "extended" ]]; then
  echo "unknown TIER=$TIER (expected: standard or extended)" >&2
  exit 2
fi

PLAN="$(python3 - "$GROUPS_FILE" "$GROUP" <<'PY'
import json, shlex, sys

groups = json.load(open(sys.argv[1]))
raw = sys.argv[2].strip()
valid = list(groups.keys())

if not raw or raw == "all":
    selected = valid
    is_all = True
else:
    selected = [g.strip() for g in raw.split(",") if g.strip()]
    bad = [g for g in selected if g not in groups]
    if bad:
        print(f"unknown GROUP={bad[0]} (expected: all or comma-separated from: {','.join(valid)})", file=sys.stderr)
        sys.exit(2)
    is_all = False

backend_pkgs = []
prefixes = []
frontend_paths = []
for g in selected:
    backend_pkgs.extend(groups[g]["backend"])
    prefixes.append(groups[g]["prefix"])
    frontend_paths.extend(groups[g]["frontend"])

print(f"IS_ALL={1 if is_all else 0}")
print("SELECTED_GROUPS=(" + " ".join(shlex.quote(x) for x in selected) + ")")
print("BACKEND_PKGS=(" + " ".join(shlex.quote(x) for x in backend_pkgs) + ")")
print("INTEGRATION_REGEX=" + shlex.quote("^(" + "|".join(prefixes) + ")"))
print("FRONTEND_PATHS=(" + " ".join(shlex.quote(x) for x in frontend_paths) + ")")
PY
)"
eval "$PLAN"

GO_FLAGS=(-race)
if [[ "$TIER" == "standard" ]]; then
  GO_FLAGS+=(-short)
fi
if [[ "$NOCACHE" == "1" ]]; then
  GO_FLAGS+=(-count=1)
fi

if ((LIST_ONLY)); then
  echo "groups: ${SELECTED_GROUPS[*]}"
  echo "tier: $TIER (unit_only=$UNIT_ONLY, nocache=$NOCACHE)"
  echo "backend unit packages: ${BACKEND_PKGS[*]}"
  echo "backend integration regex: $INTEGRATION_REGEX"
  echo "frontend paths: ${FRONTEND_PATHS[*]:-(none)}"
  exit 0
fi

if ((!FRONTEND_ONLY)); then
  if ((UNIT_ONLY)); then
    (cd "$ROOT/backend" && go test "${GO_FLAGS[@]}" "${BACKEND_PKGS[@]}")
  elif ((IS_ALL)); then
    (cd "$ROOT/backend" && go test "${GO_FLAGS[@]}" ./...)
  else
    (cd "$ROOT/backend" && go test "${GO_FLAGS[@]}" "${BACKEND_PKGS[@]}")
    (cd "$ROOT/backend" && go test "${GO_FLAGS[@]}" ./tests -run "$INTEGRATION_REGEX")
  fi
fi

if ((!BACKEND_ONLY)); then
  if ((IS_ALL)); then
    (cd "$ROOT/frontend" && pnpm test)
  elif ((${#FRONTEND_PATHS[@]} > 0)); then
    (cd "$ROOT/frontend" && pnpm test "${FRONTEND_PATHS[@]}")
  else
    echo "frontend: no test files in group(s) ${SELECTED_GROUPS[*]}"
  fi
fi
