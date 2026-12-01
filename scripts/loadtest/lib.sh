#!/usr/bin/env bash
# Shared helpers for IDEKube PVE stress-test lab scripts.
# All real hostnames, IPs, and credentials come from git-ignored .env.local.

set -euo pipefail

LOADTEST_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "${LOADTEST_DIR}/../.." && pwd)"
ENV_FILE="${LOADTEST_ENV_FILE:-${REPO_ROOT}/.env.local}"

if [[ ! -f "${ENV_FILE}" ]]; then
  echo "error: ${ENV_FILE} not found; copy .env.local.example to .env.local and fill in PVE_* / LOADTEST_* values" >&2
  exit 1
fi

set -a
# shellcheck source=/dev/null
source "${ENV_FILE}"
set +a

: "${PVE_HOST:?PVE_HOST must be set in .env.local}"
PVE_USER="${PVE_USER:-root}"
PVE_NODE="${PVE_NODE:-pve}"
PVE_TEMPLATE_ID="${PVE_TEMPLATE_ID:-2001}"
PVE_STORAGE="${PVE_STORAGE:-local-zfs}"
PVE_BRIDGE_WAN="${PVE_BRIDGE_WAN:-vmbr3}"
PVE_BRIDGE_LAB="${PVE_BRIDGE_LAB:-vmbr100}"
PVE_LAB_SUBNET_PREFIX="${PVE_LAB_SUBNET_PREFIX:-10.0.1}"
PVE_LAB_IP_BASE="${PVE_LAB_IP_BASE:-201}"
PVE_VMID_BASE="${PVE_VMID_BASE:-8201}"

LOADTEST_TAG="${LOADTEST_TAG:-idekube-loadtest}"
: "${LOADTEST_TAG:?LOADTEST_TAG must not be empty}"
LOADTEST_SSH_USER="${LOADTEST_SSH_USER:-ubuntu}"
LOADTEST_DNS="${LOADTEST_DNS:-223.5.5.5 119.29.29.29}"
LOADTEST_APT_MIRROR="${LOADTEST_APT_MIRROR:-https://mirrors.tuna.tsinghua.edu.cn/ubuntu}"
LOADTEST_DOCKER_MIRROR="${LOADTEST_DOCKER_MIRROR:-https://docker.m.daocloud.io}"
LOADTEST_K8S_MIRROR="${LOADTEST_K8S_MIRROR:-https://k8s.m.daocloud.io}"
LOADTEST_QUAY_MIRROR="${LOADTEST_QUAY_MIRROR:-https://quay.m.daocloud.io}"
LOADTEST_GHCR_MIRROR="${LOADTEST_GHCR_MIRROR:-https://ghcr.m.daocloud.io}"
LOADTEST_GCR_MIRROR="${LOADTEST_GCR_MIRROR:-https://gcr.m.daocloud.io}"
LOADTEST_K3S_MIRROR="${LOADTEST_K3S_MIRROR:-cn}"

: "${LOADTEST_PG_PASSWORD:?LOADTEST_PG_PASSWORD must be set in .env.local}"
: "${LOADTEST_VALKEY_PASSWORD:?LOADTEST_VALKEY_PASSWORD must be set in .env.local}"
: "${LOADTEST_GRAFANA_PASSWORD:?LOADTEST_GRAFANA_PASSWORD must be set in .env.local}"

# Derived VMIDs and lab IPs for the 5-VM topology.
VMID_DATA=$((PVE_VMID_BASE + 0))
VMID_CP=$((PVE_VMID_BASE + 1))
VMID_WORKER=$((PVE_VMID_BASE + 2))
VMID_OBS=$((PVE_VMID_BASE + 3))
VMID_LOADGEN=$((PVE_VMID_BASE + 4))

IP_DATA="${PVE_LAB_SUBNET_PREFIX}.$((PVE_LAB_IP_BASE + 0))"
IP_CP="${PVE_LAB_SUBNET_PREFIX}.$((PVE_LAB_IP_BASE + 1))"
IP_WORKER="${PVE_LAB_SUBNET_PREFIX}.$((PVE_LAB_IP_BASE + 2))"
IP_OBS="${PVE_LAB_SUBNET_PREFIX}.$((PVE_LAB_IP_BASE + 3))"
IP_LOADGEN="${PVE_LAB_SUBNET_PREFIX}.$((PVE_LAB_IP_BASE + 4))"

# Registry endpoints (strip scheme for containerd mirrors.yaml / docker daemon.json).
strip_scheme() {
  local url="$1"
  echo "${url#https://}" | sed 's|^http://||; s|/$||'
}

DOCKER_MIRROR_HOST="$(strip_scheme "${LOADTEST_DOCKER_MIRROR}")"
K8S_MIRROR_HOST="$(strip_scheme "${LOADTEST_K8S_MIRROR}")"
QUAY_MIRROR_HOST="$(strip_scheme "${LOADTEST_QUAY_MIRROR}")"
GHCR_MIRROR_HOST="$(strip_scheme "${LOADTEST_GHCR_MIRROR}")"
GCR_MIRROR_HOST="$(strip_scheme "${LOADTEST_GCR_MIRROR}")"
LOCAL_REGISTRY="${IP_DATA}:5000"

SSH_BASE_OPTS=(
  -o BatchMode=yes
  -o ConnectTimeout=15
  -o ServerAliveInterval=15
  -o ServerAliveCountMax=4
)

VM_SSH_OPTS=(
  "${SSH_BASE_OPTS[@]}"
  -o StrictHostKeyChecking=no
  -o UserKnownHostsFile=/dev/null
  -o LogLevel=ERROR
  -J "${PVE_USER}@${PVE_HOST}"
)

pve_ssh() {
  ssh "${SSH_BASE_OPTS[@]}" "${PVE_USER}@${PVE_HOST}" "$@"
}

vm_ssh() {
  local ip="$1"
  shift
  ssh "${VM_SSH_OPTS[@]}" "${LOADTEST_SSH_USER}@${ip}" "$@"
}

vm_scp() {
  local src="$1"
  local ip="$2"
  local dst="$3"
  scp "${VM_SSH_OPTS[@]}" "${src}" "${LOADTEST_SSH_USER}@${ip}:${dst}"
}

wait_for_vm_ssh() {
  local name="$1"
  local ip="$2"
  local timeout="${3:-240}"
  local deadline=$((SECONDS + timeout))
  echo "Waiting for SSH on ${name} (${ip})..."
  while (( SECONDS < deadline )); do
    if vm_ssh "${ip}" "cloud-init status --wait >/dev/null 2>&1 || true; echo ok" 2>/dev/null | grep -qx ok; then
      echo "  ${name} (${ip}) is SSH & cloud-init ready."
      return 0
    fi
    sleep 4
  done
  echo "error: timed out waiting for SSH on ${name} (${ip})" >&2
  return 1
}

log_step() {
  printf '\n\033[1;34m==> %s\033[0m\n' "$*"
}
