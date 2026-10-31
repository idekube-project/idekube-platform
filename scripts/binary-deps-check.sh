#!/usr/bin/env bash
# Usage: binary-deps-check.sh <binary> <module>...
# Fails when the build info embedded in <binary> (go version -m) lists any of the given modules as a dependency.
set -euo pipefail

binary=$1
shift
deps=$("${GO:-go}" version -m "$binary")
status=0
for module in "$@"; do
	if awk -v module="$module" '$1 == "dep" && $2 == module { found = 1 } END { exit !found }' <<<"$deps"; then
		echo "$binary links $module" >&2
		status=1
	fi
done
exit "$status"
