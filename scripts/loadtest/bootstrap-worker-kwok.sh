#!/usr/bin/env bash
# Bootstrap ik-worker-kwok (8203): tuned k3s + embedded etcd + KWOK + 50 virtual
# nodes (idekube.io/pool=kwok) + instant kwok-sfs PVC binder + kwok-sim-responder
# (mTLS sidecar :7071, workspace echo :8888, mock kubelet :10250 via AnyIP).

set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

KWOK_VERSION="${KWOK_VERSION:-v0.7.0}"
KWOK_NODE_COUNT="${KWOK_NODE_COUNT:-50}"

log_step "Building static kwok-sim-responder binary locally"
mkdir -p "${REPO_ROOT}/tmp"
(
  cd "${LOADTEST_DIR}"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" \
    -o "${REPO_ROOT}/tmp/kwok-sim-responder" ./cmd/kwok-sim-responder
)

log_step "Caching ingress-nginx and KWOK manifests locally"
mkdir -p "${REPO_ROOT}/tmp/manifests"
INGRESS_MANIFEST="${REPO_ROOT}/tmp/manifests/ingress-nginx-v1.12.1.yaml"
KWOK_MANIFEST="${REPO_ROOT}/tmp/manifests/kwok-${KWOK_VERSION}.yaml"
if [[ ! -s "${INGRESS_MANIFEST}" ]]; then
  curl -fsSL https://raw.githubusercontent.com/kubernetes/ingress-nginx/controller-v1.12.1/deploy/static/provider/cloud/deploy.yaml -o "${INGRESS_MANIFEST}"
fi
if [[ ! -s "${KWOK_MANIFEST}" ]]; then
  curl -fsSL "https://github.com/kubernetes-sigs/kwok/releases/download/${KWOK_VERSION}/kwok.yaml" -o "${KWOK_MANIFEST}"
fi

log_step "Uploading kwok-sim-responder and manifests to ik-worker-kwok (${IP_WORKER})"
local_sha="$(sha256sum "${REPO_ROOT}/tmp/kwok-sim-responder" | awk '{print $1}')"
remote_sha="$(vm_ssh "${IP_WORKER}" "sha256sum /usr/local/bin/kwok-sim-responder /tmp/kwok-sim-responder 2>/dev/null | awk '{print \$1}'" | grep -F "${local_sha}" | head -n1 || true)"
if [[ "${remote_sha}" != "${local_sha}" ]]; then
  vm_scp "${REPO_ROOT}/tmp/kwok-sim-responder" "${IP_WORKER}" "/tmp/kwok-sim-responder"
else
  echo "  kwok-sim-responder binary already up-to-date on ik-worker-kwok (${local_sha:0:12})"
fi
vm_scp "${LOADTEST_DIR}/manifests/kwok-stages.yaml" "${IP_WORKER}" "/tmp/kwok-stages.yaml"
vm_scp "${INGRESS_MANIFEST}" "${IP_WORKER}" "/tmp/ingress-nginx.yaml"
vm_scp "${KWOK_MANIFEST}" "${IP_WORKER}" "/tmp/kwok.yaml"

log_step "Bootstrapping k3s (embedded etcd) + KWOK + 50 virtual nodes + AnyIP responder on ik-worker-kwok"
vm_ssh "${IP_WORKER}" bash -s -- \
  "${IP_WORKER}" \
  "${IP_DATA}" \
  "${DOCKER_MIRROR_HOST}" \
  "${K8S_MIRROR_HOST}" \
  "${QUAY_MIRROR_HOST}" \
  "${GHCR_MIRROR_HOST}" \
  "${GCR_MIRROR_HOST}" \
  "${LOADTEST_K3S_MIRROR}" \
  "${KWOK_VERSION}" \
  "${KWOK_NODE_COUNT}" <<'REMOTE'
set -euo pipefail
IP_WORKER="$1"; IP_DATA="$2"
DOCKER_MIRROR="$3"; K8S_MIRROR="$4"; QUAY_MIRROR="$5"; GHCR_MIRROR="$6"; GCR_MIRROR="$7"
K3S_MIRROR="$8"; KWOK_VERSION="$9"; KWOK_NODE_COUNT="${10}"

export DEBIAN_FRONTEND=noninteractive
sudo apt-get update -qq
sudo apt-get install -y -qq prometheus-node-exporter >/dev/null
sudo systemctl enable --now prometheus-node-exporter

# Persistent AnyIP local routes for simulated KWOK pod IPs (10.244.0.0/16) and
# simulated KWOK node kubelet IPs (10.245.0.0/24).
sudo tee /etc/systemd/system/idekube-kwok-anyip.service >/dev/null <<'EOF'
[Unit]
Description=Configure AnyIP local routes for KWOK simulated pods and nodes
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
ExecStart=/sbin/ip -4 route replace local 10.244.0.0/16 dev lo
ExecStart=/sbin/ip -4 route replace local 10.245.0.0/24 dev lo
ExecStop=/sbin/ip -4 route del local 10.244.0.0/16 dev lo
ExecStop=/sbin/ip -4 route del local 10.245.0.0/24 dev lo

[Install]
WantedBy=multi-user.target
EOF
sudo systemctl daemon-reload
sudo systemctl enable --now idekube-kwok-anyip.service

sudo mkdir -p /etc/rancher/k3s
sudo tee /etc/rancher/k3s/registries.yaml >/dev/null <<EOF
mirrors:
  docker.io:
    endpoint:
      - "https://${DOCKER_MIRROR}"
  registry.k8s.io:
    endpoint:
      - "https://${K8S_MIRROR}"
  quay.io:
    endpoint:
      - "https://${QUAY_MIRROR}"
  ghcr.io:
    endpoint:
      - "https://${GHCR_MIRROR}"
  gcr.io:
    endpoint:
      - "https://${GCR_MIRROR}"
  "${IP_DATA}:5000":
    endpoint:
      - "http://${IP_DATA}:5000"
configs:
  "${IP_DATA}:5000":
    tls:
      insecure_skip_verify: true
EOF

if ! systemctl is-active --quiet k3s; then
  INSTALL_URL="https://get.k3s.io"
  if [[ "${K3S_MIRROR}" == "cn" ]]; then
    INSTALL_URL="https://rancher-mirror.rancher.cn/k3s/k3s-install.sh"
  fi
  curl -sfL "${INSTALL_URL}" | INSTALL_K3S_MIRROR="${K3S_MIRROR}" sh -s - server \
    --cluster-init \
    --disable=traefik \
    --write-kubeconfig-mode=644 \
    --node-ip="${IP_WORKER}" \
    --tls-san="${IP_WORKER}" \
    --cluster-cidr=10.42.0.0/16 \
    --service-cidr=10.43.0.0/16 \
    --etcd-expose-metrics=true \
    --etcd-arg=quota-backend-bytes=8589934592 \
    --etcd-arg=auto-compaction-retention=1h \
    --kube-apiserver-arg=max-requests-inflight=1600 \
    --kube-apiserver-arg=max-mutating-requests-inflight=800 \
    --kube-apiserver-arg=watch-cache-sizes=pods#10000,persistentvolumeclaims#30000,persistentvolumes#30000,statefulsets.apps#10000,secrets#10000,networkpolicies.networking.k8s.io#10000 \
    --kube-controller-manager-arg=kube-api-qps=300 \
    --kube-controller-manager-arg=kube-api-burst=600 \
    --kube-controller-manager-arg=concurrent-statefulset-syncs=50 \
    --kube-controller-manager-arg=concurrent-deployment-syncs=50 \
    --kube-scheduler-arg=kube-api-qps=300 \
    --kube-scheduler-arg=kube-api-burst=600
fi

export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
for i in $(seq 1 60); do
  if kubectl get nodes 2>/dev/null | grep -q " Ready "; then break; fi
  sleep 2
done

if ! command -v helm >/dev/null 2>&1; then
  curl -fsSL https://get.helm.sh/helm-v3.17.3-linux-amd64.tar.gz -o /tmp/helm.tgz
  tar -xzf /tmp/helm.tgz -C /tmp
  sudo mv /tmp/linux-amd64/helm /usr/local/bin/helm
  rm -rf /tmp/helm.tgz /tmp/linux-amd64
fi

# Install ingress-nginx pinned to the real host node so it never lands on KWOK nodes.
REAL_NODE="$(kubectl get nodes -l 'type!=kwok' -o jsonpath='{.items[0].metadata.name}')"
echo "Real host node: ${REAL_NODE}"
kubectl label node "${REAL_NODE}" idekube.io/role=system --overwrite

if ! kubectl -n ingress-nginx get deploy ingress-nginx-controller >/dev/null 2>&1; then
  kubectl apply -f /tmp/ingress-nginx.yaml
  kubectl -n ingress-nginx patch deploy ingress-nginx-controller --type merge -p '{"spec":{"template":{"spec":{"nodeSelector":{"idekube.io/role":"system"}}}}}'
  kubectl -n ingress-nginx patch configmap ingress-nginx-controller --type merge -p '{"data":{"max-worker-connections":"65536","worker-processes":"auto","keep-alive-requests":"10000"}}' || true
fi
kubectl -n ingress-nginx rollout status deploy/ingress-nginx-controller --timeout=300s

# Install KWOK controller, tune parallelism + AnyIP pod CIDR, and pin to real host node
echo "Installing KWOK ${KWOK_VERSION}..."
kubectl apply -f /tmp/kwok.yaml
kubectl -n kube-system get configmap kwok -o json \
  | python3 -c 'import json,sys; cm=json.load(sys.stdin); d=cm["data"]["kwok.yaml"]; d=d.replace("podPlayStageParallelism: 4","podPlayStageParallelism: 32").replace("nodeLeaseParallelism: 4","nodeLeaseParallelism: 8").replace("nodePlayStageParallelism: 4","nodePlayStageParallelism: 8").replace("cidr: 10.0.0.1/24","cidr: 10.244.0.1/16"); cm["data"]["kwok.yaml"]=d; print(json.dumps(cm))' \
  | kubectl apply -f -
kubectl -n kube-system patch deploy kwok-controller --type merge -p '{"spec":{"template":{"spec":{"nodeSelector":{"idekube.io/role":"system"}}}}}'
kubectl -n kube-system rollout restart deploy/kwok-controller
kubectl -n kube-system rollout status deploy/kwok-controller --timeout=240s

# Apply custom KWOK stages (node heartbeat, pod-ready with native sidecar + AnyIP, fast pod-delete)
kubectl apply -f /tmp/kwok-stages.yaml

# Create instant-binding StorageClass kwok-sfs (served by kwok-sim-responder)
cat <<'EOF' | kubectl apply -f -
apiVersion: storage.k8s.io/v1
kind: StorageClass
metadata:
  name: kwok-sfs
  annotations:
    storageclass.kubernetes.io/is-default-class: "false"
provisioner: kwok.x-k8s.io/mock-sfs
volumeBindingMode: Immediate
allowVolumeExpansion: true
reclaimPolicy: Delete
EOF

# Provision 50 KWOK virtual nodes (kwok-node-00..49) with unique /24 podCIDRs and 10.245.0.1..50 IPs
echo "Applying ${KWOK_NODE_COUNT} KWOK virtual nodes..."
python3 - "${KWOK_NODE_COUNT}" <<'PY' | kubectl apply -f -
import sys

n = int(sys.argv[1])
docs = []
for i in range(n):
    name = f"kwok-node-{i:02d}"
    ip = f"10.245.0.{i+1}"
    pod_cidr = f"10.244.{100+i}.0/24"
    gpu_block = ""
    if i >= n - 10:
        gpu_block = '    nvidia.com/gpu: "8"\n'
    docs.append(f"""apiVersion: v1
kind: Node
metadata:
  name: {name}
  annotations:
    kwok.x-k8s.io/node: fake
    node.alpha.kubernetes.io/ttl: "0"
  labels:
    kubernetes.io/arch: amd64
    kubernetes.io/hostname: {name}
    kubernetes.io/os: linux
    kubernetes.io/role: agent
    type: kwok
    idekube.io/pool: kwok
spec:
  podCIDR: {pod_cidr}
status:
  allocatable:
    cpu: "64"
    memory: 256Gi
    pods: "200"
    ephemeral-storage: 1000Gi
{gpu_block}  capacity:
    cpu: "64"
    memory: 256Gi
    pods: "200"
    ephemeral-storage: 1000Gi
{gpu_block}  addresses:
    - address: {ip}
      type: InternalIP
    - address: {name}
      type: Hostname
  daemonEndpoints:
    kubeletEndpoint:
      Port: 10255
  nodeInfo:
    architecture: amd64
    containerRuntimeVersion: kwok://v0.7.0
    kubeProxyVersion: fake
    kubeletVersion: fake
    operatingSystem: linux
  phase: Running
""")
print("---\n".join(docs))
PY

# Wait for all 50 KWOK nodes to be marked Ready by kwok-controller
echo "Waiting for all ${KWOK_NODE_COUNT} KWOK nodes to become Ready..."
for attempt in $(seq 1 60); do
  ready="$(kubectl get nodes -l idekube.io/pool=kwok --no-headers | awk '$2=="Ready"' | wc -l)"
  if [[ "${ready}" -ge "${KWOK_NODE_COUNT}" ]]; then
    echo "  ${ready}/${KWOK_NODE_COUNT} KWOK nodes are Ready!"
    break
  fi
  sleep 2
done
ready="$(kubectl get nodes -l idekube.io/pool=kwok --no-headers | awk '$2=="Ready"' | wc -l)"
if [[ "${ready}" -lt "${KWOK_NODE_COUNT}" ]]; then
  echo "error: only ${ready}/${KWOK_NODE_COUNT} KWOK nodes became Ready" >&2
  exit 1
fi

# Install & start kwok-sim-responder as a systemd service on host network (AnyIP)
if [[ -f /tmp/kwok-sim-responder ]]; then
  sudo systemctl stop kwok-sim-responder.service 2>/dev/null || true
  sudo mv /tmp/kwok-sim-responder /usr/local/bin/kwok-sim-responder
  sudo chmod 755 /usr/local/bin/kwok-sim-responder
fi

sudo tee /etc/systemd/system/kwok-sim-responder.service >/dev/null <<'EOF'
[Unit]
Description=IDEKube KWOK Simulated Pod, Sidecar mTLS, PVC Binder & Mock Kubelet Responder
After=k3s.service idekube-kwok-anyip.service
Wants=k3s.service idekube-kwok-anyip.service

[Service]
Type=simple
ExecStart=/usr/local/bin/kwok-sim-responder \
  --kubeconfig=/etc/rancher/k3s/k3s.yaml \
  --storage-class=kwok-sfs \
  --pvc-workers=64 \
  --sidecar-tls-addr=:7071 \
  --sidecar-addr=:7070 \
  --workspace-ports=8888,8080 \
  --kubelet-addr=:10255 \
  --metrics-addr=:19090 \
  --ops-proxy-addr=:19091 \
  --agent-namespace=idekube-worker
Restart=always
RestartSec=2
LimitNOFILE=1048576

[Install]
WantedBy=multi-user.target
EOF

sudo systemctl daemon-reload
sudo systemctl enable --now kwok-sim-responder.service
sudo systemctl restart kwok-sim-responder.service

for i in $(seq 1 30); do
  if curl -fsS http://127.0.0.1:19090/healthz >/dev/null 2>&1; then break; fi
  sleep 1
done
curl -fsS http://127.0.0.1:19090/metrics | head -n 20
echo "ik-worker-kwok bootstrap complete."
REMOTE

mkdir -p "${REPO_ROOT}/tmp"
vm_ssh "${IP_WORKER}" "cat /etc/rancher/k3s/k3s.yaml" | sed "s|https://127.0.0.1:6443|https://${IP_WORKER}:6443|g" > "${REPO_ROOT}/tmp/loadtest-kubeconfig-worker.yaml"
chmod 600 "${REPO_ROOT}/tmp/loadtest-kubeconfig-worker.yaml"
echo "Saved kubeconfig to tmp/loadtest-kubeconfig-worker.yaml"
