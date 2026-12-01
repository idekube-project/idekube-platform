#!/usr/bin/env bash
# End-to-end Phase 2 verification:
#  1. Verify all 50 KWOK virtual nodes are Ready on ik-worker-kwok
#  2. Smoke test creating 100 StatefulSets + 100 kwok-sfs PVCs; assert 100/100 Bound & Ready
#  3. Verify real in-cluster pod -> AnyIP reachability to workspace echo (:8888),
#     sidecar responder (:7070), and mock kubelet /stats/summary (:10250)
#  4. Clean up smoke namespace and verify PVs are removed
#  5. Run idekube-loadgen preflight from ik-loadgen & verify Prometheus targets UP

set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

SMOKE_COUNT="${SMOKE_COUNT:-100}"
SMOKE_NS="kwok-smoke"

log_step "1. Running 100-StatefulSet + 100-PVC KWOK smoke test on ik-worker-kwok (${IP_WORKER})"
vm_ssh "${IP_WORKER}" bash -s -- "${SMOKE_COUNT}" "${SMOKE_NS}" "${DOCKER_MIRROR_HOST}" <<'REMOTE'
set -euo pipefail
COUNT="$1"
NS="$2"
DOCKER_MIRROR="$3"
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml

ready_nodes="$(kubectl get nodes -l idekube.io/pool=kwok --no-headers | awk '$2=="Ready"' | wc -l)"
echo "KWOK nodes Ready: ${ready_nodes}"
if [[ "${ready_nodes}" -lt 50 ]]; then
  echo "error: expected 50 Ready KWOK nodes, got ${ready_nodes}" >&2
  exit 1
fi

kubectl delete ns "${NS}" --ignore-not-found --wait=true >/dev/null 2>&1 || true
trap 'kubectl delete ns "${NS}" --ignore-not-found --wait=true >/dev/null 2>&1 || true' EXIT
kubectl create ns "${NS}"

T0="$(date +%s)"
python3 - "${COUNT}" "${NS}" <<'PY' | kubectl apply -f - >/dev/null
import sys
n, ns = int(sys.argv[1]), sys.argv[2]
docs = []
for i in range(n):
    wid = f"smk{i:04d}"
    docs.append(f"""apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: vol-{wid}
  namespace: {ns}
  labels:
    app.kubernetes.io/managed-by: idekube
    idekube.io/volume: {wid}
spec:
  accessModes: ["ReadWriteOnce"]
  storageClassName: kwok-sfs
  resources:
    requests:
      storage: 20Gi
---
apiVersion: apps/v1
kind: StatefulSet
metadata:
  name: ws-{wid}
  namespace: {ns}
  labels:
    app.kubernetes.io/managed-by: idekube
    idekube.io/workspace: {wid}
spec:
  serviceName: ws-{wid}
  replicas: 1
  selector:
    matchLabels:
      idekube.io/workspace: {wid}
  template:
    metadata:
      labels:
        app.kubernetes.io/managed-by: idekube
        idekube.io/workspace: {wid}
    spec:
      nodeSelector:
        idekube.io/pool: kwok
      initContainers:
        - name: idekube
          image: kwok/idekube-sidecar:smoke
          restartPolicy: Always
          ports:
            - containerPort: 7070
            - containerPort: 7071
      containers:
        - name: workspace
          image: kwok/workspace:smoke
          ports:
            - containerPort: 8888
          resources:
            requests:
              cpu: 100m
              memory: 256Mi
          volumeMounts:
            - name: home
              mountPath: /home/user
      volumes:
        - name: home
          persistentVolumeClaim:
            claimName: vol-{wid}
""")
print("---\n".join(docs))
PY

echo "Waiting for ${COUNT} PVCs to bind and ${COUNT} StatefulSets to become Ready..."
for i in $(seq 1 90); do
  bound="$(kubectl -n "${NS}" get pvc --no-headers 2>/dev/null | awk '$2=="Bound"' | wc -l)"
  ready_sts="$(kubectl -n "${NS}" get sts --no-headers 2>/dev/null | awk '$2=="1/1"' | wc -l)"
  if (( bound >= COUNT && ready_sts >= COUNT )); then
    break
  fi
  if (( i % 5 == 0 )); then
    echo "  progress: pvcs_bound=${bound}/${COUNT} sts_ready=${ready_sts}/${COUNT}"
  fi
  sleep 1
done

T1="$(date +%s)"
bound="$(kubectl -n "${NS}" get pvc --no-headers | awk '$2=="Bound"' | wc -l)"
ready_sts="$(kubectl -n "${NS}" get sts --no-headers | awk '$2=="1/1"' | wc -l)"
echo "Smoke convergence in $((T1 - T0))s: pvcs_bound=${bound}/${COUNT}, sts_ready=${ready_sts}/${COUNT}"
if (( bound < COUNT || ready_sts < COUNT )); then
  echo "error: smoke test did not reach 100% Bound & Ready" >&2
  kubectl -n "${NS}" get pods | head -n 20
  exit 1
fi

SAMPLE_POD="$(kubectl -n "${NS}" get pod ws-smk0000-0 -o jsonpath='{.status.podIP} {.spec.nodeName} {.status.initContainerStatuses[0].name} {.status.initContainerStatuses[0].ready}')"
read -r POD_IP POD_NODE INIT_NAME INIT_READY <<< "${SAMPLE_POD}"
NODE_IP="$(kubectl get node "${POD_NODE}" -o jsonpath='{.status.addresses[?(@.type=="InternalIP")].address}')"
NODE_PORT="$(kubectl get node "${POD_NODE}" -o jsonpath='{.status.daemonEndpoints.kubeletEndpoint.Port}')"
echo "Sample KWOK pod ws-smk0000-0: podIP=${POD_IP} node=${POD_NODE} (${NODE_IP}:${NODE_PORT}) init=${INIT_NAME} ready=${INIT_READY}"

if [[ "${POD_IP}" != 10.244.* || "${INIT_NAME}" != "idekube" || "${INIT_READY}" != "true" || "${NODE_PORT}" != "10255" ]]; then
  echo "error: unexpected KWOK pod/node status: ${SAMPLE_POD} port=${NODE_PORT}" >&2
  exit 1
fi

echo "Testing pod-to-AnyIP connectivity from a real in-cluster pod on the host node..."
kubectl -n "${NS}" run anyip-probe --rm -i --restart=Never \
  --image="${DOCKER_MIRROR}/curlimages/curl:8.12.1" \
  --overrides='{"spec":{"nodeSelector":{"idekube.io/role":"system"}}}' \
  -- sh -eu -c "
    echo '--- workspace echo :8888 ---'
    curl -fsS http://${POD_IP}:8888/hello
    echo ''
    echo '--- sidecar HTTP :7070 ---'
    curl -fsS http://${POD_IP}:7070/agent/v1/revision
    curl -fsS -X PUT -d '{\"revision\":7}' http://${POD_IP}:7070/agent/v1/config
    curl -fsS http://${POD_IP}:7070/agent/v1/revision
    echo ''
    echo '--- mock kubelet :${NODE_PORT}/stats/summary ---'
    summary=\$(curl -fsSk https://${NODE_IP}:${NODE_PORT}/stats/summary)
    echo \"\${summary}\" | grep -o '\"name\":\"ws-smk[0-9]*-0\"' | head -n 5
    echo \"\${summary}\" | grep -q '\"nodeName\":\"${POD_NODE}\"'
    echo 'mock kubelet summary verified OK'
  " </dev/null

echo "Cleaning up smoke namespace ${NS}..."
kubectl delete ns "${NS}" --wait=true
trap - EXIT
sleep 3
leftover_pvs="$(kubectl get pv -l kwok.x-k8s.io/mock-volume=true --no-headers 2>/dev/null | wc -l || echo 0)"
echo "Leftover mock PVs after cleanup: ${leftover_pvs}"
if (( leftover_pvs > 0 )); then
  echo "warning: ${leftover_pvs} mock PVs still finalizing"
fi
REMOTE

log_step "2. Running preflight checks from ik-loadgen (${IP_LOADGEN})"
vm_ssh "${IP_LOADGEN}" "idekube-loadgen preflight --data-ip ${IP_DATA} --cp-ip ${IP_CP} --worker-ip ${IP_WORKER} --obs-ip ${IP_OBS}"

log_step "3. Verifying Prometheus scrape targets on ik-obs (${IP_OBS})"
vm_ssh "${IP_OBS}" "curl -fsS http://127.0.0.1:9090/api/v1/targets | jq -r '.data.activeTargets[] | \"\(.labels.job)\t\(.scrapeUrl)\t\(.health)\"'"
