#!/usr/bin/env bash
# Bootstrap ik-loadgen (8205): Go toolchain, kubectl, helm, node_exporter,
# and the base idekube-loadgen scaffold binary.

set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

GO_VERSION="${LOADTEST_GO_VERSION:-1.26.3}"

log_step "Building static loadgen binary locally"
mkdir -p "${REPO_ROOT}/tmp"
(
  cd "${LOADTEST_DIR}"
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" \
    -o "${REPO_ROOT}/tmp/loadgen" ./cmd/loadgen
)

log_step "Uploading loadgen binary to ik-loadgen (${IP_LOADGEN})"
local_sha="$(sha256sum "${REPO_ROOT}/tmp/loadgen" | awk '{print $1}')"
remote_sha="$(vm_ssh "${IP_LOADGEN}" "sha256sum /usr/local/bin/idekube-loadgen /tmp/idekube-loadgen 2>/dev/null | awk '{print \$1}'" | grep -F "${local_sha}" | head -n1 || true)"
if [[ "${remote_sha}" != "${local_sha}" ]]; then
  vm_scp "${REPO_ROOT}/tmp/loadgen" "${IP_LOADGEN}" "/tmp/idekube-loadgen"
else
  echo "  idekube-loadgen binary already up-to-date on ik-loadgen (${local_sha:0:12})"
fi

log_step "Bootstrapping ik-loadgen (${IP_LOADGEN})"
vm_ssh "${IP_LOADGEN}" bash -s -- "${GO_VERSION}" <<'REMOTE'
set -euo pipefail
GO_VERSION="$1"

export DEBIAN_FRONTEND=noninteractive
sudo apt-get update -qq
sudo apt-get install -y -qq prometheus-node-exporter git make postgresql-client-16 >/dev/null
sudo systemctl enable --now prometheus-node-exporter

if [[ -f /tmp/idekube-loadgen ]]; then
  sudo mv /tmp/idekube-loadgen /usr/local/bin/idekube-loadgen
  sudo chmod 755 /usr/local/bin/idekube-loadgen
fi

if [[ ! -x /usr/local/go/bin/go ]] || ! /usr/local/go/bin/go version | grep -q "go${GO_VERSION}"; then
  echo "Installing Go ${GO_VERSION}..."
  curl -fsSL --connect-timeout 10 "https://mirrors.nju.edu.cn/golang/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz \
    || curl -fsSL --connect-timeout 10 "https://mirrors.aliyun.com/golang/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz \
    || curl -fsSL --connect-timeout 10 "https://go.dev/dl/go${GO_VERSION}.linux-amd64.tar.gz" -o /tmp/go.tgz
  sudo rm -rf /usr/local/go
  sudo tar -C /usr/local -xzf /tmp/go.tgz
  rm -f /tmp/go.tgz
  sudo ln -sf /usr/local/go/bin/go /usr/local/bin/go
  sudo ln -sf /usr/local/go/bin/gofmt /usr/local/bin/gofmt
fi

if ! command -v kubectl >/dev/null 2>&1; then
  K8S_VER="$(curl -fsSL https://dl.k8s.io/release/stable.txt)"
  curl -fsSL "https://dl.k8s.io/release/${K8S_VER}/bin/linux/amd64/kubectl" -o /tmp/kubectl
  sudo install -m 0755 /tmp/kubectl /usr/local/bin/kubectl
  rm -f /tmp/kubectl
fi

if ! command -v helm >/dev/null 2>&1; then
  curl -fsSL https://get.helm.sh/helm-v3.17.3-linux-amd64.tar.gz -o /tmp/helm.tgz
  tar -xzf /tmp/helm.tgz -C /tmp
  sudo mv /tmp/linux-amd64/helm /usr/local/bin/helm
  rm -rf /tmp/helm.tgz /tmp/linux-amd64
fi

sudo mkdir -p /opt/idekube-loadgen/kubeconfigs /opt/idekube-loadgen/runs
sudo chown -R "$(id -un):$(id -gn)" /opt/idekube-loadgen

go version
kubectl version --client
helm version --short
idekube-loadgen version
echo "ik-loadgen bootstrap complete."
REMOTE

# Copy cluster kubeconfigs if already generated
for pair in "cp:${REPO_ROOT}/tmp/loadtest-kubeconfig-cp.yaml" "worker:${REPO_ROOT}/tmp/loadtest-kubeconfig-worker.yaml"; do
  key="${pair%%:*}"; path="${pair#*:}"
  if [[ -f "${path}" ]]; then
    vm_scp "${path}" "${IP_LOADGEN}" "/opt/idekube-loadgen/kubeconfigs/${key}.yaml"
  fi
done
