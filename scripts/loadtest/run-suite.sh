#!/usr/bin/env bash
# End-to-end stress-test & 5-pillar observability verification runner.
# Runs seed -> burst-1a -> burst-1b -> soak -> chaos-verify on ik-loadgen and
# pulls the complete evidence bundle back to tmp/loadtest-runs/<run-id>/.
#
# Usage:
#   ./scripts/loadtest/run-suite.sh                          # full production scale run
#   ./scripts/loadtest/run-suite.sh --quick                  # abbreviated smoke-scale run
#   ./scripts/loadtest/run-suite.sh --only chaos-verify      # run a single stage
set -euo pipefail

# shellcheck source=scripts/loadtest/lib.sh
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

QUICK=0
ONLY=""
RUN_ID="$(date -u +%Y%m%d-%H%M%S)"
while [[ $# -gt 0 ]]; do
  case "$1" in
    --quick) QUICK=1; shift ;;
    --only) ONLY="$2"; shift 2 ;;
    --run-id) RUN_ID="$2"; shift 2 ;;
    *) echo "Unknown arg: $1" >&2; exit 2 ;;
  esac
done

DEPLOY_ENV="${REPO_ROOT}/tmp/loadtest-deploy.env"
if [[ ! -f "${DEPLOY_ENV}" ]]; then
  echo "error: Missing ${DEPLOY_ENV}; run ./scripts/loadtest/deploy-idekube.sh first" >&2
  exit 1
fi

REMOTE_RUN_DIR="/opt/idekube-loadgen/runs/${RUN_ID}"
LOCAL_RUN_DIR="${REPO_ROOT}/tmp/loadtest-runs/${RUN_ID}"
mkdir -p "${LOCAL_RUN_DIR}"

# Install an OTel/Loki outage toggle helper on ik-loadgen (invoked by chaos-verify --obs-outage-hook).
# Uses SSH from ik-loadgen? No — ik-loadgen has no SSH key to ik-obs; instead we run outage hook locally OR
# allow chaos-verify to be called locally if needed. Even cleaner: deploy a tiny local-only hook or run
# chaos-verify with SSH jump from ik-loadgen? Better: keep SSH keys off VMs! We'll install a tiny HTTP
# or simply run the obs-outage toggle from this operator machine via a short wrapper if running chaos-verify,
# OR copy the single-purpose obs-toggle command? Keep SSH keys strictly on the operator host!
# So stages 1-4 run on ik-loadgen, and chaos-verify runs on ik-loadgen with --skip-obs-outage when no hook
# is present, PLUS this orchestrator optionally runs the OTel/Loki outage toggle cleanly from the operator host.

run_stage() {
  local name="$1"
  shift
  if [[ -n "${ONLY}" && "${ONLY}" != "${name}" ]]; then
    return 0
  fi
  log_step "Stage: ${name} (run_id=${RUN_ID})"
  vm_ssh "${IP_LOADGEN}" bash -s -- "${REMOTE_RUN_DIR}" "${name}" "$@" <<'REMOTE'
set -euo pipefail
RUN_DIR="$1"; STAGE="$2"; shift 2
set -a
# shellcheck disable=SC1091
source /opt/idekube-loadgen/deploy.env
set +a
mkdir -p "${RUN_DIR}/${STAGE}"
exec idekube-loadgen "${STAGE}" \
  --cp-ip="${LOADTEST_CP_IP}" \
  --worker-ip="${LOADTEST_WORKER_IP}" \
  --data-ip="${LOADTEST_DATA_IP}" \
  --obs-ip="${LOADTEST_OBS_IP}" \
  --pg-url="${LOADTEST_PG_URL}" \
  --admin-password="${LOADTEST_ADMIN_PASSWORD}" \
  --worker-id="${LOADTEST_WORKER_ID}" \
  --worker-name="${LOADTEST_WORKER_NAME}" \
  --api-host="${LOADTEST_API_HOST}" \
  --ws-domain="${LOADTEST_WS_DOMAIN}" \
  --out-dir="${RUN_DIR}/${STAGE}" \
  "$@"
REMOTE
}

if [[ "${QUICK}" == "1" ]]; then
  SEED_ARGS=(--students=1000 --teachers=20 --courses=20 --dau=200 --course-workspaces=400 --lms-workspaces=100 --pvcs=600)
  B1A_ARGS=(--total=100 --duration=30s --spike-start=10s --spike-duration=10s --spike-rate=8 --strict=false)
  B1B_ARGS=(--total=50 --rate=8 --read-rps=10 --strict=false)
  SOAK_ARGS=(--target-running=150 --ramp-rate=15 --duration=2m --api-rps=20 --envoy-rps=60 --scanner-rps=20 --churn-batch=10 --churn-interval=45s)
  CHAOS_ARGS=(--pprof-seconds=5 --list-window=2m)
else
  SEED_ARGS=(--students=10000 --teachers=100 --courses=100 --dau=2000 --course-workspaces=8000 --lms-workspaces=2000 --pvcs=18000)
  B1A_ARGS=(--total=2000 --duration=5m --spike-start=60s --spike-duration=60s --spike-rate=12)
  B1B_ARGS=(--total=1000 --rate=10 --read-rps=30)
  SOAK_ARGS=(--target-running=5000 --ramp-rate=18 --duration=30m --api-rps=60 --envoy-rps=250 --scanner-rps=50 --churn-batch=40 --churn-interval=2m)
  CHAOS_ARGS=(--pprof-seconds=15 --list-window=5m)
fi

run_stage preflight
run_stage seed "${SEED_ARGS[@]}"
run_stage burst-1a "${B1A_ARGS[@]}"
run_stage burst-1b "${B1B_ARGS[@]}"
run_stage soak "${SOAK_ARGS[@]}"

# Run chaos-verify; also perform OTel/Loki outage verification orchestrated from operator host
# (keeps SSH keys strictly off ik-loadgen while toggling ik-otel-collector & ik-loki on ik-obs).
if [[ -z "${ONLY}" || "${ONLY}" == "chaos-verify" ]]; then
  log_step "Stage: obs-outage-toggle (stopping OTel Collector & Loki on ik-obs mid-load)"
  AUDIT_BEFORE="$(vm_ssh "${IP_DATA}" "sudo docker exec ik-postgres psql -U idekube -At -d idekube -c 'SELECT count(*) FROM audit_logs;'")"
  vm_ssh "${IP_OBS}" "sudo docker stop ik-otel-collector ik-loki >/dev/null"
  OBS_RESTORED=0
  restore_obs() {
    if [[ "${OBS_RESTORED}" == "0" ]]; then
      vm_ssh "${IP_OBS}" "sudo docker start ik-otel-collector ik-loki >/dev/null" || true
      OBS_RESTORED=1
    fi
  }
  trap restore_obs EXIT
  # Fire 20 create+start mutations while OTel & Loki are down and assert zero 5xx + /metrics 200 + PG audit durability
  vm_ssh "${IP_LOADGEN}" bash -s -- "${REMOTE_RUN_DIR}" <<'REMOTE'
set -euo pipefail
RUN_DIR="$1"
set -a
source /opt/idekube-loadgen/deploy.env
set +a
mkdir -p "${RUN_DIR}/obs-outage"
idekube-loadgen burst-1a \
  --cp-ip="${LOADTEST_CP_IP}" --worker-ip="${LOADTEST_WORKER_IP}" \
  --obs-ip="${LOADTEST_OBS_IP}" --api-host="${LOADTEST_API_HOST}" --ws-domain="${LOADTEST_WS_DOMAIN}" \
  --total=20 --duration=10s --spike-duration=0s --create-ratio=1.0 --verify-envoy=false --strict=false \
  --out-dir="${RUN_DIR}/obs-outage"
for p in 30900 30901 30902; do
  curl -fsS "http://${LOADTEST_CP_IP}:${p}/metrics" >/dev/null
done
REMOTE
  AUDIT_AFTER="$(vm_ssh "${IP_DATA}" "sudo docker exec ik-postgres psql -U idekube -At -d idekube -c 'SELECT count(*) FROM audit_logs;'")"
  AUDIT_DELTA=$((AUDIT_AFTER - AUDIT_BEFORE))
  printf '{"audit_before":%s,"audit_after":%s,"audit_delta":%s,"pass":%s}\n' \
    "${AUDIT_BEFORE}" "${AUDIT_AFTER}" "${AUDIT_DELTA}" "$( [[ ${AUDIT_DELTA} -ge 20 ]] && echo true || echo false )" \
    > "${LOCAL_RUN_DIR}/obs-outage-audit-durability.json"
  echo "  OTel/Loki outage PG audit_logs delta=${AUDIT_DELTA} (before=${AUDIT_BEFORE}, after=${AUDIT_AFTER})"
  restore_obs
  trap - EXIT
  if (( AUDIT_DELTA < 20 )); then
    echo "error: OTel/Loki outage PG audit durability check failed: delta=${AUDIT_DELTA} < 20" >&2
    exit 1
  fi
  # Wait for OTel Collector & Loki readiness before Gate 5 traces/labels capture
  vm_ssh "${IP_OBS}" 'for i in $(seq 1 30); do curl -fsS http://127.0.0.1:3100/ready >/dev/null && curl -fsS http://127.0.0.1:8888/metrics >/dev/null && exit 0; sleep 2; done; exit 1'

  run_stage chaos-verify --skip-obs-outage "${CHAOS_ARGS[@]}"
fi

log_step "Collecting artifacts from ik-loadgen:${REMOTE_RUN_DIR} -> ${LOCAL_RUN_DIR}"
vm_ssh "${IP_LOADGEN}" "tar -C '${REMOTE_RUN_DIR}' -czf - ." | tar -C "${LOCAL_RUN_DIR}" -xzf -
log_step "Run ${RUN_ID} complete! Artifacts saved to ${LOCAL_RUN_DIR}"
ls -la "${LOCAL_RUN_DIR}"
