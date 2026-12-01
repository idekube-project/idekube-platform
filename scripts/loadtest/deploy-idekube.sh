#!/usr/bin/env bash
# Build & deploy idekube-platform (3x apiserver, 2x frontend) on ik-cp and
# idekube-worker (2x agent + Envoy) on ik-worker-kwok, register the KWOK worker,
# configure CoreDNS, wire ik-obs Prometheus file_sd targets, and verify all targets up.
#
# Environment overrides:
#   TAG=<tag>          Image tag (default: loadtest-<unix>-<git-sha>)
#   SKIP_BUILD=1       Skip docker buildx bake & push (requires TAG)
#   APISERVER_REPLICAS Number of apiserver replicas (default: 3)
#   AGENT_REPLICAS     Number of worker agent replicas (default: 2)

set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

APISERVER_REPLICAS="${APISERVER_REPLICAS:-3}"
AGENT_REPLICAS="${AGENT_REPLICAS:-2}"
PLATFORM_NS="${PLATFORM_NS:-idekube}"
WORKER_NS="${WORKER_NS:-idekube-worker}"
WORKSPACES_NS="${WORKSPACES_NS:-idekube-workspaces}"
API_HOST="${LOADTEST_API_HOST:-idekube.loadtest.local}"
WS_DOMAIN="${LOADTEST_WS_DOMAIN:-ws.loadtest.local}"
WORKER_NAME="${LOADTEST_WORKER_NAME:-kwok-scale}"
TUNNEL_PORT="${LOADTEST_REGISTRY_TUNNEL_PORT:-15000}"

if [[ -z "${TAG:-}" ]]; then
  TAG="loadtest-$(date +%s)-$(git -C "${REPO_ROOT}" describe --always --dirty --exclude '*' 2>/dev/null || echo dev)"
fi

# 1. Build & push images to local OCI registry on ik-data:5000 via ephemeral SSH tunnel
if [[ "${SKIP_BUILD:-0}" != "1" ]]; then
  log_step "1. Building and pushing apiserver, agent, sidecar, frontend (${TAG}) -> ${LOCAL_REGISTRY}"
  TUNNEL_PID=""
  cleanup_tunnel() {
    if [[ -n "${TUNNEL_PID}" ]]; then
      kill "${TUNNEL_PID}" 2>/dev/null || true
    fi
  }
  trap cleanup_tunnel EXIT

  ssh "${SSH_BASE_OPTS[@]}" -N -L "127.0.0.1:${TUNNEL_PORT}:${IP_DATA}:5000" "${PVE_USER}@${PVE_HOST}" &
  TUNNEL_PID=$!
  for i in $(seq 1 30); do
    if curl -fsS "http://127.0.0.1:${TUNNEL_PORT}/v2/" >/dev/null 2>&1; then break; fi
    sleep 0.5
  done
  curl -fsS "http://127.0.0.1:${TUNNEL_PORT}/v2/" >/dev/null

  (
    cd "${REPO_ROOT}"
    REGISTRY="127.0.0.1:${TUNNEL_PORT}/idekube-project" VERSION="${TAG}" \
      PLATFORMS="linux/amd64" docker buildx bake --load
  )
  for comp in apiserver agent sidecar frontend; do
    docker push "127.0.0.1:${TUNNEL_PORT}/idekube-project/idekube-platform-${comp}:${TAG}"
  done
  cleanup_tunnel
  trap - EXIT
else
  log_step "1. Skipping image build (SKIP_BUILD=1, TAG=${TAG})"
fi

# 2. Configure CoreDNS on both k3s clusters for idekube.loadtest.local and *.ws.loadtest.local
log_step "2. Configuring CoreDNS custom hosts on ik-cp and ik-worker-kwok"
COREDNS_YAML="$(cat <<EOF
apiVersion: v1
kind: ConfigMap
metadata:
  name: coredns-custom
  namespace: kube-system
data:
  idekube.server: |
    ${API_HOST}:53 {
      template IN A ${API_HOST} {
        answer "{{ .Name }} 60 IN A ${IP_CP}"
      }
    }
    ${WS_DOMAIN}:53 {
      template IN A ${WS_DOMAIN} {
        answer "{{ .Name }} 60 IN A ${IP_WORKER}"
      }
    }
EOF
)"
# Keep CoreDNS pinned to the real system node on ik-worker-kwok so it never schedules onto a KWOK virtual node
vm_ssh "${IP_WORKER}" 'export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; kubectl -n kube-system patch deploy coredns --type=merge -p '\''{"spec":{"template":{"spec":{"nodeSelector":{"idekube.io/role":"system"}}}}}'\'' >/dev/null'
for ip in "${IP_CP}" "${IP_WORKER}"; do
  printf '%s\n' "${COREDNS_YAML}" | vm_ssh "${ip}" "export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; kubectl apply -f - && kubectl -n kube-system rollout restart deploy/coredns && kubectl -n kube-system rollout status deploy/coredns --timeout=90s"
done

# 3. Package & deploy idekube-platform onto ik-cp
log_step "3. Deploying idekube-platform (${APISERVER_REPLICAS}x apiserver, :9090 ops, OTLP -> ${IP_OBS}:4317) on ik-cp"
TMP_STAGE="$(mktemp -d)"
trap 'rm -rf "${TMP_STAGE}"' EXIT

tar -C "${REPO_ROOT}/deploy/helm" -czf "${TMP_STAGE}/charts.tgz" idekube-platform
vm_scp "${TMP_STAGE}/charts.tgz" "${IP_CP}" "/tmp/idekube-charts.tgz"
vm_scp "${TMP_STAGE}/charts.tgz" "${IP_WORKER}" "/tmp/idekube-charts.tgz"

CP_VALUES="${TMP_STAGE}/cp-values.yaml"
cat > "${CP_VALUES}" <<EOF
global:
  imageRegistry: "${LOCAL_REGISTRY}"

apiserver:
  image:
    tag: "${TAG}"
    pullPolicy: IfNotPresent
  replicas: ${APISERVER_REPLICAS}
  poolMaxConns: 60
  opsPort: 9090
  pprofEnabled: true
  logLevel: INFO
  tracing:
    enabled: true
    endpoint: "${IP_OBS}:4317"
    protocol: grpc
    insecure: true
    sampleRatio: 0.1
  resources:
    requests:
      cpu: 500m
      memory: 1Gi
    limits:
      cpu: "2"
      memory: 3Gi

sidecar:
  image:
    tag: "${TAG}"

frontend:
  image:
    tag: "${TAG}"
    pullPolicy: IfNotPresent
  replicas: 2
  resources:
    requests:
      cpu: 50m
      memory: 64Mi
    limits:
      cpu: 500m
      memory: 256Mi

ingress:
  enabled: true
  className: nginx
  host: "${API_HOST}"
  trustedProxies:
    - "10.42.0.0/16"
    - "${PVE_LAB_SUBNET_PREFIX}.0/24"
  trustedProxyHops: "2"

worker:
  enabled: false

postgresql:
  enabled: false

externalDatabase:
  url: "postgresql://idekube:${LOADTEST_PG_PASSWORD}@${IP_DATA}:5432/idekube?sslmode=disable"

valkey:
  enabled: false

externalValkey:
  url: "valkey://:${LOADTEST_VALKEY_PASSWORD}@${IP_DATA}:6379/0"

networkPolicy:
  enabled: true
  ingressNamespace: ingress-nginx
  opsFrom:
    - ipBlock:
        cidr: "10.42.0.0/16"
    - ipBlock:
        cidr: "${PVE_LAB_SUBNET_PREFIX}.0/24"

prometheus:
  enabled: false

settings:
  security:
    address_requests_per_minute: 6000
    credential_requests_per_minute: 1200
    delegated_credential_requests_per_minute: 6000
  workspaces:
    idle_timeout_s: 3600
    start_timeout_s: 300
EOF
vm_scp "${CP_VALUES}" "${IP_CP}" "/tmp/cp-values.yaml"

vm_ssh "${IP_CP}" bash -s -- "${PLATFORM_NS}" "${APISERVER_REPLICAS}" <<'REMOTE'
set -euo pipefail
NS="$1"
REPLICAS="$2"
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml

rm -rf /tmp/idekube-charts
mkdir -p /tmp/idekube-charts
tar -xzf /tmp/idekube-charts.tgz -C /tmp/idekube-charts

helm upgrade --install idekube /tmp/idekube-charts/idekube-platform \
  --namespace "${NS}" --create-namespace \
  -f /tmp/cp-values.yaml \
  --wait --timeout 5m

# Create stable 1:1 per-replica NodePort Services for off-cluster Prometheus scraping & pprof/summary checks
python3 - "${NS}" "${REPLICAS}" <<'PY' | kubectl apply -f -
import sys
ns, n = sys.argv[1], int(sys.argv[2])
docs = []
for i in range(n):
    docs.append(f"""apiVersion: v1
kind: Service
metadata:
  name: idekube-apiserver-{i}-ops
  namespace: {ns}
spec:
  type: NodePort
  selector:
    statefulset.kubernetes.io/pod-name: idekube-apiserver-{i}
  ports:
    - name: ops
      port: 9090
      targetPort: 9090
      nodePort: {30900 + i}
""")
print("---\n".join(docs))
PY

kubectl -n "${NS}" get pods -o wide
for i in $(seq 0 $((REPLICAS - 1))); do
  port=$((30900 + i))
  ok=0
  for try in $(seq 1 15); do
    if curl -fsS "http://127.0.0.1:${port}/healthz/readiness" >/dev/null 2>&1 && \
       curl -fsS "http://127.0.0.1:${port}/healthz/liveness" >/dev/null 2>&1; then
      ok=1; break
    fi
    sleep 1
  done
  [[ "${ok}" == "1" ]] || { echo "error: apiserver-${i} ops :${port} failed readiness" >&2; exit 1; }
  echo "  apiserver-${i} ops :${port} READY"
done
REMOTE

# 4. Enroll KWOK worker & deploy idekube-worker onto ik-worker-kwok
log_step "4. Enrolling worker '${WORKER_NAME}' and deploying idekube-worker on ik-worker-kwok"
ADMIN_PASS="$(vm_ssh "${IP_CP}" "export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; kubectl -n '${PLATFORM_NS}' get secret idekube -o jsonpath='{.data.admin-password}' | base64 -d")"

WORKER_INFO="$(vm_ssh "${IP_CP}" bash -s -- "${API_HOST}" "${ADMIN_PASS}" "${WORKER_NAME}" <<'REMOTE'
set -euo pipefail
API_HOST="$1"; ADMIN_PASS="$2"; WORKER_NAME="$3"

for i in $(seq 1 30); do
  if curl -fsS -H "Host: ${API_HOST}" http://127.0.0.1/v1/meta >/dev/null 2>&1; then break; fi
  sleep 2
done

ACCESS="$(curl -fsS -X POST -H "Host: ${API_HOST}" -H "Content-Type: application/json" \
  -d "{\"username\":\"admin\",\"password\":\"${ADMIN_PASS}\"}" \
  http://127.0.0.1/v1/auth/login | jq -r '.tokens.access_token')"

api() {
  local method="$1" path="$2" body="${3:-}"
  if [[ -n "${body}" ]]; then
    curl -fsS -X "${method}" -H "Host: ${API_HOST}" -H "Authorization: Bearer ${ACCESS}" \
      -H "Content-Type: application/json" -d "${body}" "http://127.0.0.1${path}"
  else
    curl -fsS -X "${method}" -H "Host: ${API_HOST}" -H "Authorization: Bearer ${ACCESS}" \
      "http://127.0.0.1${path}"
  fi
}

WORKER_ID="$(api GET /v1/workers | jq -r --arg n "${WORKER_NAME}" '.[] | select(.name == $n) | .id' | head -n1)"
if [[ -n "${WORKER_ID}" ]]; then
  TOKEN="$(api POST "/v1/workers/${WORKER_ID}/token?revoke=true" | jq -r '.token')"
else
  CREATED="$(api POST /v1/workers "{\"name\":\"${WORKER_NAME}\",\"title\":\"KWOK 50-Node Scale Worker\"}")"
  WORKER_ID="$(jq -r '.worker.id' <<<"${CREATED}")"
  TOKEN="$(jq -r '.token' <<<"${CREATED}")"
fi

# Enable analysis plugin so burst-1b & soak can verify distinct end_user_subject DAU metrics
api PUT /v1/plugins/analysis '{"enabled":true}' >/dev/null

# Configure KWOK node selector, kwok-sfs storage classes, and overcommit ratios on worker overrides
OVERRIDES='{
  "overrides": {
    "node_selector": {"idekube.io/pool": "kwok"},
    "cpu_overcommit": 10,
    "memory_overcommit": 4,
    "volume_classes": [
      {"name": "standard", "title": "KWOK SFS", "storage_class": "kwok-sfs", "expandable": true, "shared": false},
      {"name": "shared", "title": "KWOK SFS Shared", "storage_class": "kwok-sfs", "expandable": true, "shared": true}
    ]
  }
}'
api PATCH "/v1/workers/${WORKER_ID}" "${OVERRIDES}" >/dev/null
echo "${WORKER_ID} ${TOKEN}"
REMOTE
)"
read -r WORKER_ID WORKER_TOKEN <<< "${WORKER_INFO}"
echo "  Enrolled worker ${WORKER_NAME}: id=${WORKER_ID}"

WORKER_VALUES="${TMP_STAGE}/worker-values.yaml"
cat > "${WORKER_VALUES}" <<EOF
bundled: false

controlPlane:
  url: "http://${API_HOST}"
  insecure: true

token: "${WORKER_TOKEN}"

workspaces:
  namespace: "${WORKSPACES_NS}"
  domain: "${WS_DOMAIN}"
  scheme: http

gateway:
  image:
    registry: "${DOCKER_MIRROR_HOST}"
    repository: envoyproxy/envoy
    tag: distroless-v1.40.2
    pullPolicy: IfNotPresent
  concurrency: 4
  metricsPort: 9902
  maxConnections: 50000
  resources:
    requests:
      cpu: 500m
      memory: 512Mi
    limits:
      cpu: "2"
      memory: 3Gi
  ingress:
    enabled: true
    className: nginx

agent:
  image:
    registry: "${LOCAL_REGISTRY}"
    repository: idekube-project/idekube-platform-agent
    tag: "${TAG}"
    pullPolicy: IfNotPresent
  replicas: ${AGENT_REPLICAS}
  selfUpgrade: false
  usage: true
  kubeletInsecureTLS: true
  metricsPort: 9091
  pprofEnabled: true
  kubeQPS: "400"
  kubeBurst: "800"
  logLevel: INFO
  tracing:
    enabled: true
    endpoint: "${IP_OBS}:4317"
    protocol: grpc
    insecure: true
    sampleRatio: 0.1
  resources:
    requests:
      cpu: 500m
      memory: 512Mi
    limits:
      cpu: "2"
      memory: 3Gi
  nodeSelector:
    idekube.io/role: system

networkPolicy:
  enabled: true
  ingressNamespace: ingress-nginx
  agentFrom:
    - ipBlock:
        cidr: "10.42.0.0/16"
    - ipBlock:
        cidr: "${PVE_LAB_SUBNET_PREFIX}.0/24"
EOF
vm_scp "${WORKER_VALUES}" "${IP_WORKER}" "/tmp/worker-values.yaml"

K8S_METRICS_TOKEN="$(vm_ssh "${IP_WORKER}" bash -s -- "${WORKER_NS}" "${WORKSPACES_NS}" <<'REMOTE'
set -euo pipefail
WNS="$1"; WSNS="$2"
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml

rm -rf /tmp/idekube-charts
mkdir -p /tmp/idekube-charts
tar -xzf /tmp/idekube-charts.tgz -C /tmp/idekube-charts

helm upgrade --install kwok-worker /tmp/idekube-charts/idekube-platform/charts/idekube-worker \
  --namespace "${WNS}" --create-namespace \
  -f /tmp/worker-values.yaml \
  --wait --timeout 5m >&2

kubectl -n "${WNS}" get pods -o wide >&2

# Read-only ServiceAccount token so ik-obs Prometheus can scrape kube-apiserver /metrics
cat <<'EOF' | kubectl apply -f - >/dev/null
apiVersion: v1
kind: ServiceAccount
metadata:
  name: obs-apiserver-scraper
  namespace: kube-system
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: obs-apiserver-metrics
rules:
  - nonResourceURLs: ["/metrics"]
    verbs: ["get"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRoleBinding
metadata:
  name: obs-apiserver-metrics
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: obs-apiserver-metrics
subjects:
  - kind: ServiceAccount
    name: obs-apiserver-scraper
    namespace: kube-system
EOF
kubectl -n kube-system create token obs-apiserver-scraper --duration=168h
REMOTE
)"

# Wait for worker to register online & report 50-node KWOK inventory
log_step "5. Waiting for worker '${WORKER_NAME}' to connect and advertise 50-node KWOK inventory"
vm_ssh "${IP_CP}" bash -s -- "${API_HOST}" "${ADMIN_PASS}" "${WORKER_NAME}" <<'REMOTE'
set -euo pipefail
API_HOST="$1"; ADMIN_PASS="$2"; WORKER_NAME="$3"
ACCESS="$(curl -fsS -X POST -H "Host: ${API_HOST}" -H "Content-Type: application/json" \
  -d "{\"username\":\"admin\",\"password\":\"${ADMIN_PASS}\"}" \
  http://127.0.0.1/v1/auth/login | jq -r '.tokens.access_token')"

for i in $(seq 1 45); do
  info="$(curl -fsS -H "Host: ${API_HOST}" -H "Authorization: Bearer ${ACCESS}" http://127.0.0.1/v1/workers \
    | jq -r --arg n "${WORKER_NAME}" '.[] | select(.name == $n) | "\(.online) \(.inventory.cpu_m // 0) \(.inventory.memory_mb // 0)"')"
  read -r online cpum memmb <<< "${info:-false 0 0}"
  if [[ "${online}" == "true" && "${cpum}" -ge 3000000 ]]; then
    echo "  Worker ${WORKER_NAME} ONLINE: cpu_m=${cpum} memory_mb=${memmb}"
    exit 0
  fi
  sleep 2
done
echo "error: worker ${WORKER_NAME} did not come online with expected 50-node KWOK capacity (last: ${info:-none})" >&2
exit 1
REMOTE

# 6. Update ik-obs Prometheus file_sd targets & verify all scrape targets are UP
log_step "6. Updating ik-obs Prometheus file_sd targets and verifying all targets UP"
vm_ssh "${IP_OBS}" bash -s -- "${IP_CP}" "${IP_WORKER}" "${APISERVER_REPLICAS}" "${AGENT_REPLICAS}" "${K8S_METRICS_TOKEN}" <<'REMOTE'
set -euo pipefail
IP_CP="$1"; IP_WORKER="$2"; API_REPS="$3"; AGT_REPS="$4"; K8S_TOKEN="$5"

printf '%s' "${K8S_TOKEN}" | sudo tee /opt/idekube-obs/prometheus/targets/worker-k8s.token >/dev/null
sudo chmod 644 /opt/idekube-obs/prometheus/targets/worker-k8s.token

python3 - "${IP_CP}" "${API_REPS}" <<'PY' | sudo tee /opt/idekube-obs/prometheus/targets/idekube-apiserver.json >/dev/null
import json, sys
ip, n = sys.argv[1], int(sys.argv[2])
out = [
    {"targets": [f"{ip}:{30900+i}"], "labels": {"replica": f"idekube-apiserver-{i}", "service": "idekube-apiserver"}}
    for i in range(n)
]
print(json.dumps(out, indent=2))
PY

python3 - "${IP_WORKER}" "${AGT_REPS}" <<'PY' | sudo tee /opt/idekube-obs/prometheus/targets/idekube-agent.json >/dev/null
import json, sys
ip, n = sys.argv[1], int(sys.argv[2])
out = [
    {"targets": [f"{ip}:19091"], "labels": {"__metrics_path__": f"/agent/{i}/metrics", "replica": f"idekube-agent-{i}", "worker": "kwok-scale"}}
    for i in range(n)
]
print(json.dumps(out, indent=2))
PY

python3 - "${IP_WORKER}" "${AGT_REPS}" <<'PY' | sudo tee /opt/idekube-obs/prometheus/targets/idekube-envoy.json >/dev/null
import json, sys
ip, n = sys.argv[1], int(sys.argv[2])
out = [
    {"targets": [f"{ip}:19091"], "labels": {"__metrics_path__": f"/envoy/{i}/stats/prometheus", "replica": f"idekube-envoy-{i}", "worker": "kwok-scale"}}
    for i in range(n)
]
print(json.dumps(out, indent=2))
PY

printf '[{"targets":["%s:6443"],"labels":{"cluster":"ik-worker-kwok"}}]\n' "${IP_WORKER}" \
  | sudo tee /opt/idekube-obs/prometheus/targets/worker-kube-apiserver.json >/dev/null

curl -fsS -X POST http://127.0.0.1:9090/-/reload

echo "Waiting for Prometheus targets to scrape..."
for i in $(seq 1 25); do
  down="$(curl -fsS http://127.0.0.1:9090/api/v1/targets | jq '[.data.activeTargets[] | select(.health != "up")] | length')"
  total="$(curl -fsS http://127.0.0.1:9090/api/v1/targets | jq '.data.activeTargets | length')"
  if (( total >= 18 && down == 0 )); then
    break
  fi
  sleep 2
done
curl -fsS http://127.0.0.1:9090/api/v1/targets | jq -r '.data.activeTargets[] | "\(.labels.job)\t\(.labels.replica // .scrapeUrl)\t\(.health)\t\(.lastError)"'
down="$(curl -fsS http://127.0.0.1:9090/api/v1/targets | jq '[.data.activeTargets[] | select(.health != "up")] | length')"
if (( down > 0 )); then
  echo "error: ${down} Prometheus target(s) not UP" >&2
  exit 1
fi
REMOTE

# Save deployment coordinates locally (git-ignored) and on ik-loadgen
mkdir -p "${REPO_ROOT}/tmp"
cat > "${REPO_ROOT}/tmp/loadtest-deploy.env" <<EOF
LOADTEST_DEPLOY_TAG=${TAG}
LOADTEST_API_HOST=${API_HOST}
LOADTEST_WS_DOMAIN=${WS_DOMAIN}
LOADTEST_ADMIN_PASSWORD=${ADMIN_PASS}
LOADTEST_WORKER_ID=${WORKER_ID}
LOADTEST_WORKER_NAME=${WORKER_NAME}
LOADTEST_PG_URL=postgresql://idekube:${LOADTEST_PG_PASSWORD}@${IP_DATA}:5432/idekube?sslmode=disable
LOADTEST_CP_IP=${IP_CP}
LOADTEST_WORKER_IP=${IP_WORKER}
LOADTEST_DATA_IP=${IP_DATA}
LOADTEST_OBS_IP=${IP_OBS}
EOF
chmod 600 "${REPO_ROOT}/tmp/loadtest-deploy.env"
vm_scp "${REPO_ROOT}/tmp/loadtest-deploy.env" "${IP_LOADGEN}" "/opt/idekube-loadgen/deploy.env"

log_step "Deploy complete! Tag=${TAG}, Worker=${WORKER_NAME} (${WORKER_ID}), saved tmp/loadtest-deploy.env"
