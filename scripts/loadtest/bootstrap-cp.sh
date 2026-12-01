#!/usr/bin/env bash
# Bootstrap ik-cp (8202): k3s control-plane cluster ready for multi-replica
# idekube-platform Helm deployment, ingress-nginx, Helm v3, and node_exporter.

set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

log_step "Caching ingress-nginx manifest locally and uploading to ik-cp (${IP_CP})"
mkdir -p "${REPO_ROOT}/tmp/manifests"
INGRESS_MANIFEST="${REPO_ROOT}/tmp/manifests/ingress-nginx-v1.12.1.yaml"
if [[ ! -s "${INGRESS_MANIFEST}" ]]; then
  curl -fsSL https://raw.githubusercontent.com/kubernetes/ingress-nginx/controller-v1.12.1/deploy/static/provider/cloud/deploy.yaml -o "${INGRESS_MANIFEST}"
fi
vm_scp "${INGRESS_MANIFEST}" "${IP_CP}" "/tmp/ingress-nginx.yaml"

log_step "Bootstrapping ik-cp (${IP_CP})"

vm_ssh "${IP_CP}" bash -s -- \
  "${IP_CP}" \
  "${IP_DATA}" \
  "${DOCKER_MIRROR_HOST}" \
  "${K8S_MIRROR_HOST}" \
  "${QUAY_MIRROR_HOST}" \
  "${GHCR_MIRROR_HOST}" \
  "${GCR_MIRROR_HOST}" \
  "${LOADTEST_K3S_MIRROR}" <<'REMOTE'
set -euo pipefail
IP_CP="$1"; IP_DATA="$2"
DOCKER_MIRROR="$3"; K8S_MIRROR="$4"; QUAY_MIRROR="$5"; GHCR_MIRROR="$6"; GCR_MIRROR="$7"
K3S_MIRROR="$8"

export DEBIAN_FRONTEND=noninteractive
sudo apt-get update -qq
sudo apt-get install -y -qq prometheus-node-exporter >/dev/null
sudo systemctl enable --now prometheus-node-exporter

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
    --disable=traefik \
    --write-kubeconfig-mode=644 \
    --node-ip="${IP_CP}" \
    --tls-san="${IP_CP}" \
    --kube-apiserver-arg=max-requests-inflight=800 \
    --kube-apiserver-arg=max-mutating-requests-inflight=400
fi

export KUBECONFIG=/etc/rancher/k3s/k3s.yaml
for i in $(seq 1 60); do
  if kubectl get nodes 2>/dev/null | grep -q " Ready "; then break; fi
  sleep 2
done
kubectl get nodes -o wide

if ! command -v helm >/dev/null 2>&1; then
  curl -fsSL https://get.helm.sh/helm-v3.17.3-linux-amd64.tar.gz -o /tmp/helm.tgz
  tar -xzf /tmp/helm.tgz -C /tmp
  sudo mv /tmp/linux-amd64/helm /usr/local/bin/helm
  rm -rf /tmp/helm.tgz /tmp/linux-amd64
fi

# Install ingress-nginx (matching idekube-platform Helm chart ingress.className=nginx)
if ! kubectl -n ingress-nginx get deploy ingress-nginx-controller >/dev/null 2>&1; then
  kubectl apply -f /tmp/ingress-nginx.yaml
  # Pin controller to hostPort/ServiceLB cleanly and increase connection capacity
  kubectl -n ingress-nginx patch configmap ingress-nginx-controller --type merge -p '{"data":{"max-worker-connections":"65536","worker-processes":"auto","keep-alive-requests":"10000","use-forwarded-headers":"true"}}' || true
fi
kubectl -n ingress-nginx rollout status deploy/ingress-nginx-controller --timeout=300s

echo "ik-cp bootstrap complete."
REMOTE

mkdir -p "${REPO_ROOT}/tmp"
vm_ssh "${IP_CP}" "cat /etc/rancher/k3s/k3s.yaml" | sed "s|https://127.0.0.1:6443|https://${IP_CP}:6443|g" > "${REPO_ROOT}/tmp/loadtest-kubeconfig-cp.yaml"
chmod 600 "${REPO_ROOT}/tmp/loadtest-kubeconfig-cp.yaml"
echo "Saved kubeconfig to tmp/loadtest-kubeconfig-cp.yaml"
