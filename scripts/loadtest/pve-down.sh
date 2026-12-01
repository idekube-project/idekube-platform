#!/usr/bin/env bash
# Safely tear down ONLY the 5 IDEKube stress-test lab VMs tagged with LOADTEST_TAG.
# Refuses to stop or destroy any VM lacking the lab tag.

set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

VMIDS=("${VMID_DATA}" "${VMID_CP}" "${VMID_WORKER}" "${VMID_OBS}" "${VMID_LOADGEN}")

log_step "Tearing down IDEKube stress-test lab VMs (${VMIDS[*]})"
for vmid in "${VMIDS[@]}"; do
  pve_ssh bash -s -- "${vmid}" "${LOADTEST_TAG}" <<'REMOTE'
set -euo pipefail
vmid="$1"
tag="$2"
if ! qm status "${vmid}" >/dev/null 2>&1; then
  echo "  VM ${vmid} does not exist; skipping."
  exit 0
fi
cur_tags="$(qm config "${vmid}" | awk -F': ' '/^tags:/ {print $2}')"
if [[ -z "${tag}" || -z "${cur_tags}" ]] || [[ ",${cur_tags}," != *",${tag},"* && ";${cur_tags};" != *";${tag};"* ]]; then
  echo "error: VM ${vmid} does not carry tag '${tag}' (tags='${cur_tags}'); refusing to destroy!" >&2
  exit 1
fi
status="$(qm status "${vmid}" | awk '{print $2}')"
if [[ "${status}" == "running" ]]; then
  echo "  Stopping VM ${vmid}..."
  qm stop "${vmid}" --skiplock 1 --timeout 30 || qm stop "${vmid}" --skiplock 1
fi
echo "  Destroying VM ${vmid} (purging disks)..."
qm destroy "${vmid}" --purge 1 --destroy-unreferenced-disks 1
REMOTE
done

pve_ssh "rm -f /var/lib/vz/snippets/idekube-loadtest-vendor.yaml"
log_step "Teardown complete"
