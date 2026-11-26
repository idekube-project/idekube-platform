#!/bin/bash
# Answers git credential queries from the sidecar over its Unix domain socket.
# Never stores or erases credentials: the control plane owns them.
[ "${1:-}" = "get" ] || exit 0
sock=${IDEKUBE_GIT_SOCK:-/run/idekube/git.sock}
[ -S "$sock" ] || exit 0

if [ -n "${IDEKUBE_GIT_CLONE_STEP:-}" ]; then
    curl -fsS --max-time 5 --unix-socket "$sock" \
        -H "X-IDEKube-Clone-Step: ${IDEKUBE_GIT_CLONE_STEP}" \
        --data-binary @- "http://localhost/credential" 2>/dev/null || true
else
    curl -fsS --max-time 5 --unix-socket "$sock" \
        --data-binary @- "http://localhost/credential" 2>/dev/null || true
fi
exit 0
