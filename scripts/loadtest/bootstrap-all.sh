#!/usr/bin/env bash
# Bootstrap all 5 IDEKube stress-test lab VMs in parallel, sync kubeconfigs,
# and run the KWOK 50-node / 100-StatefulSet+PVC smoke test.

set -euo pipefail
LOADTEST_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

echo "=== Bootstrapping ik-data, ik-cp, ik-worker-kwok, ik-obs, ik-loadgen in parallel ==="
mkdir -p "${LOADTEST_DIR}/../../tmp/bootstrap-logs"
LOGDIR="${LOADTEST_DIR}/../../tmp/bootstrap-logs"

pids=()
names=(data cp worker-kwok obs loadgen)
for name in "${names[@]}"; do
  "${LOADTEST_DIR}/bootstrap-${name}.sh" >"${LOGDIR}/${name}.log" 2>&1 &
  pids+=($!)
done

failed=0
for i in "${!names[@]}"; do
  name="${names[$i]}"
  pid="${pids[$i]}"
  if wait "${pid}"; then
    echo "  [OK]   bootstrap-${name}.sh"
  else
    echo "  [FAIL] bootstrap-${name}.sh (see ${LOGDIR}/${name}.log)" >&2
    failed=1
  fi
done
if (( failed != 0 )); then
  exit 1
fi

# Re-run kubeconfig copy onto ik-loadgen now that cp and worker-kwok finished
source "${LOADTEST_DIR}/lib.sh"
vm_scp "${REPO_ROOT}/tmp/loadtest-kubeconfig-cp.yaml" "${IP_LOADGEN}" "/opt/idekube-loadgen/kubeconfigs/cp.yaml"
vm_scp "${REPO_ROOT}/tmp/loadtest-kubeconfig-worker.yaml" "${IP_LOADGEN}" "/opt/idekube-loadgen/kubeconfigs/worker.yaml"

"${LOADTEST_DIR}/smoke-kwok.sh"
