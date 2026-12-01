#!/usr/bin/env bash
# Provision the 5-VM IDEKube stress-test lab on Proxmox VE by cloning PVE_TEMPLATE_ID.
# Strictly leaves all existing non-lab VMs/CTs and templates untouched.

set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

# VM definitions: "vmid name cores memory_mb disk_gb lab_ip"
VMS=(
  "${VMID_DATA} ik-data 4 16384 80 ${IP_DATA}"
  "${VMID_CP} ik-cp 6 16384 60 ${IP_CP}"
  "${VMID_WORKER} ik-worker-kwok 8 32768 80 ${IP_WORKER}"
  "${VMID_OBS} ik-obs 4 16384 60 ${IP_OBS}"
  "${VMID_LOADGEN} ik-loadgen 4 8192 40 ${IP_LOADGEN}"
)

SNIPPET_NAME="idekube-loadtest-vendor.yaml"
SNIPPET_PATH="/var/lib/vz/snippets/${SNIPPET_NAME}"

collect_ssh_pubkeys() {
  local keys=""
  for pub in "${HOME}"/.ssh/id_*.pub; do
    if [[ -f "${pub}" ]]; then
      keys+="$(cat "${pub}")"$'\n'
    fi
  done
  local pve_key
  pve_key="$(pve_ssh 'cat /root/.ssh/id_rsa.pub 2>/dev/null || cat /root/.ssh/id_ed25519.pub 2>/dev/null || true')"
  if [[ -n "${pve_key}" ]]; then
    keys+="${pve_key}"$'\n'
  fi
  if [[ -z "${keys}" ]]; then
    echo "error: no SSH public keys found locally or on PVE host" >&2
    exit 1
  fi
  printf '%s' "${keys}" | awk '!seen[$0]++'
}

log_step "Uploading cloud-init vendor snippet (${SNIPPET_NAME}) to PVE"
pve_ssh "mkdir -p /var/lib/vz/snippets && cat > '${SNIPPET_PATH}'" <<EOF
#cloud-config
# Managed by idekube-platform scripts/loadtest/pve-up.sh
apt:
  primary:
    - arches: [default]
      uri: ${LOADTEST_APT_MIRROR}
  security:
    - arches: [default]
      uri: ${LOADTEST_APT_MIRROR}
package_update: true
packages:
  - qemu-guest-agent
  - curl
  - jq
  - ca-certificates
  - gnupg
  - lsb-release
  - iproute2
  - conntrack
  - socat
  - open-iscsi
write_files:
  - path: /etc/sysctl.d/99-idekube-loadtest.conf
    content: |
      fs.inotify.max_user_instances = 8192
      fs.inotify.max_user_watches = 1048576
      fs.file-max = 2097152
      net.core.somaxconn = 65535
      net.ipv4.ip_local_port_range = 1024 65535
      net.ipv4.tcp_tw_reuse = 1
      net.ipv4.ip_nonlocal_bind = 1
      net.netfilter.nf_conntrack_max = 524288
      net.ipv4.conf.all.rp_filter = 2
      net.ipv4.conf.default.rp_filter = 2
  - path: /etc/systemd/resolved.conf.d/99-loadtest-dns.conf
    content: |
      [Resolve]
      DNS=${LOADTEST_DNS}
      FallbackDNS=192.168.1.1
runcmd:
  - [sysctl, --system]
  - [systemctl, enable, --now, qemu-guest-agent]
  - [bash, -lc, 'python3 -c "import glob,re; [open(p,\"w\").write(re.sub(r\"(?ms)(^    eth1:.*?)(^      nameservers:.*?)(?=^    \\S|^  \\S|\\Z)\", r\"\\1\", open(p).read())) for p in glob.glob(\"/etc/netplan/*.yaml\")]"; netplan apply || true; systemctl restart systemd-resolved']
EOF

log_step "Collecting authorized SSH public keys"
TMP_KEYS="$(mktemp)"
trap 'rm -f "${TMP_KEYS}"' EXIT
collect_ssh_pubkeys > "${TMP_KEYS}"
pve_ssh "cat > /tmp/idekube-loadtest-keys.pub" < "${TMP_KEYS}"

log_step "Cloning and configuring 5 lab VMs from template ${PVE_TEMPLATE_ID}"
DNS_CSV="${LOADTEST_DNS// /,}"
for spec in "${VMS[@]}"; do
  read -r vmid name cores mem disk ip <<< "${spec}"
  echo "--- VM ${vmid} (${name}: ${cores}c / ${mem}MiB / ${disk}GiB / ${ip}) ---"
  pve_ssh bash -s -- "${vmid}" "${name}" "${cores}" "${mem}" "${disk}" "${ip}" \
    "${PVE_TEMPLATE_ID}" "${PVE_STORAGE}" "${PVE_BRIDGE_WAN}" "${PVE_BRIDGE_LAB}" \
    "${LOADTEST_SSH_USER}" "${DNS_CSV}" "${LOADTEST_TAG}" "${SNIPPET_NAME}" <<'REMOTE'
set -euo pipefail
vmid="$1"; name="$2"; cores="$3"; mem="$4"; disk="$5"; ip="$6"
tpl="$7"; storage="$8"; br_wan="$9"; br_lab="${10}"
ciuser="${11}"; dns="${12//,/ }"; tag="${13}"; snippet="${14}"

if qm status "${vmid}" >/dev/null 2>&1; then
  cur_tags="$(qm config "${vmid}" | awk -F': ' '/^tags:/ {print $2}')"
  if [[ -z "${tag}" || -z "${cur_tags}" ]] || [[ ",${cur_tags}," != *",${tag},"* && ";${cur_tags};" != *";${tag};"* ]]; then
    echo "error: VM ${vmid} already exists without tag '${tag}' (tags='${cur_tags}'); refusing to touch it!" >&2
    exit 1
  fi
  echo "  VM ${vmid} (${name}) already exists with tag '${tag}'; ensuring config & started."
else
  qm clone "${tpl}" "${vmid}" --name "${name}" --full 1 --storage "${storage}"
  qm set "${vmid}" --ide2 "${storage}:cloudinit"
fi

qm set "${vmid}" \
  --tags "${tag}" \
  --cores "${cores}" \
  --sockets 1 \
  --cpu host \
  --numa 1 \
  --memory "${mem}" \
  --balloon 0 \
  --onboot 0 \
  --agent enabled=1 \
  --boot order=scsi0 \
  --net0 "virtio,bridge=${br_wan}" \
  --net1 "virtio,bridge=${br_lab}" \
  --ipconfig0 "ip=dhcp" \
  --ipconfig1 "ip=${ip}/24" \
  --nameserver "${dns}" \
  --ciuser "${ciuser}" \
  --ciupgrade 0 \
  --sshkeys /tmp/idekube-loadtest-keys.pub \
  --cicustom "vendor=local:snippets/${snippet}"

cur_size="$(qm config "${vmid}" | awk -F'size=' '/^scsi0:/ {print $2}' | tr -d 'G' | cut -d',' -f1 || echo 0)"
if [[ "${cur_size}" != "${disk}" && "${cur_size}" != "${disk}G" ]]; then
  qm disk resize "${vmid}" scsi0 "${disk}G"
fi

status="$(qm status "${vmid}" | awk '{print $2}')"
if [[ "${status}" != "running" ]]; then
  qm start "${vmid}"
fi
REMOTE
done

pve_ssh "rm -f /tmp/idekube-loadtest-keys.pub"

log_step "Waiting for all 5 VMs to boot and finish cloud-init"
pids=()
for spec in "${VMS[@]}"; do
  read -r vmid name cores mem disk ip <<< "${spec}"
  wait_for_vm_ssh "${name}" "${ip}" 300 &
  pids+=($!)
done

failed=0
for pid in "${pids[@]}"; do
  if ! wait "${pid}"; then
    failed=1
  fi
done
if (( failed != 0 )); then
  echo "error: one or more VMs failed to become SSH-ready" >&2
  exit 1
fi

log_step "All 5 lab VMs are up and ready"
for spec in "${VMS[@]}"; do
  read -r vmid name cores mem disk ip <<< "${spec}"
  wan_ip="$(vm_ssh "${ip}" "ip -4 -o addr show dev eth0 2>/dev/null || ip -4 -o addr show | grep -v 127.0.0.1 | grep -v '${ip}'" | awk '{print $4}' | head -n1 || true)"
  echo "  VM ${vmid} ${name}: lab=${ip} wan=${wan_ip:-dhcp}"
done
