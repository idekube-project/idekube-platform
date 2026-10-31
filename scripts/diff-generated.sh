#!/usr/bin/env bash
# Usage: diff-generated.sh <fresh-root> <path>...
# Compares each committed generated path with the copy freshly generated under <fresh-root>.
set -euo pipefail

fresh_root=$1
shift
status=0
for path in "$@"; do
	if ! diff -r -u --exclude=.DS_Store "$path" "$fresh_root/$path"; then
		status=1
	fi
done
if [ "$status" -ne 0 ]; then
	echo "generated code is stale or was edited by hand; run 'make codegen' and commit the result" >&2
fi
exit "$status"
