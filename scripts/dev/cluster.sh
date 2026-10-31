#!/usr/bin/env bash
# The kind development environment behind make dev-up, dev-down, and dev-status. Every kind, kubectl, and helm call
# names the kubeconfig under DEV_KIND_DIR and the cluster's context explicitly, so the user's kubeconfig and contexts
# are never read or changed. Secrets are created once and kept while the cluster lives, so the KEK and the database password stay stable
# across runs; their values are never printed.
set -euo pipefail

usage() {
  echo "usage: $0 up | down | status | logs <dir> (configured through environment variables; see scripts/makefile/dev.mk)" >&2
  exit 2
}

root=$(cd "$(dirname "$0")/../.." && pwd)
: "${DEV_CLUSTER:?}" "${DEV_NAMESPACE:?}" "${DEV_RELEASE:?}" "${DEV_KIND_DIR:?}" "${DEV_READY_TIMEOUT:?}"
: "${KIND:?}" "${KUBECTL:?}" "${HELM:?}" "${DOCKER:?}"

kubeconfig=$DEV_KIND_DIR/kubeconfig
context=kind-$DEV_CLUSTER
chart=$root/deploy/helm/idekube-platform
dev_values=$root/deploy/dev/idekube-platform-values.yaml
postgres_manifest=$root/deploy/dev/postgres.yaml
postgres_secret=idekube-dev-postgres
dsn_secret=idekube-db
dsn_key=dsn
kek_secret=idekube-kek
kek_key=keys

export KUBECONFIG=$kubeconfig
export HELM_CONFIG_HOME=$DEV_KIND_DIR/helm/config HELM_CACHE_HOME=$DEV_KIND_DIR/helm/cache HELM_DATA_HOME=$DEV_KIND_DIR/helm/data

# command keeps KUBECTL=kubectl from resolving to these functions.
kubectl() { command "$KUBECTL" --kubeconfig "$kubeconfig" --context "$context" "$@"; }
helm() { command "$HELM" --kubeconfig "$kubeconfig" --kube-context "$context" "$@"; }
step() { echo "===========> $*"; }

# Exits instead of returning false when kind fails, also when called as a condition.
cluster_exists() {
  local clusters
  clusters=$("$KIND" get clusters) || exit 1
  grep -qx "$DEV_CLUSTER" <<<"$clusters"
}

require() {
  local tool
  for tool in "$@"; do
    command -v "$tool" >/dev/null || { echo "$tool is required but not on PATH" >&2; exit 1; }
  done
}

ensure_cluster() {
  if cluster_exists; then
    step "Reusing kind cluster $DEV_CLUSTER"
    "$KIND" export kubeconfig --name "$DEV_CLUSTER" --kubeconfig "$kubeconfig"
  else
    step "Creating kind cluster $DEV_CLUSTER with $KIND_NODE_IMAGE"
    "$KIND" create cluster --name "$DEV_CLUSTER" --image "$KIND_NODE_IMAGE" --kubeconfig "$kubeconfig" --wait 120s
  fi
}

load_images() {
  if ! "$DOCKER" image inspect "$POSTGRES_IMAGE" >/dev/null 2>&1; then
    step "Pulling $POSTGRES_IMAGE"
    "$DOCKER" pull --quiet "$POSTGRES_IMAGE" >/dev/null
  fi
  step "Loading $platform_image and $POSTGRES_IMAGE into $DEV_CLUSTER"
  "$KIND" load docker-image --name "$DEV_CLUSTER" "$platform_image" "$POSTGRES_IMAGE"
}

apply_namespace() {
  step "Applying namespace $DEV_NAMESPACE (Pod Security restricted)"
  kubectl apply -f - <<YAML
apiVersion: v1
kind: Namespace
metadata:
  name: $DEV_NAMESPACE
  labels:
    pod-security.kubernetes.io/enforce: restricted
    pod-security.kubernetes.io/enforce-version: latest
    pod-security.kubernetes.io/warn: restricted
    pod-security.kubernetes.io/audit: restricted
YAML
}

secret_exists() {
  local name
  name=$(kubectl --namespace "$DEV_NAMESPACE" get secret "$1" --ignore-not-found --output name) || exit 1
  [[ -n $name ]]
}

random_hex() {
  od -An -N "$1" -tx1 /dev/urandom | tr -d ' \n'
}

create_secrets() {
  local password kek
  if ! secret_exists "$postgres_secret"; then
    step "Creating Secret $postgres_secret"
    password=$(random_hex 24)
    kubectl --namespace "$DEV_NAMESPACE" create secret generic "$postgres_secret" \
      --from-file=password=<(printf '%s' "$password") >/dev/null
  fi
  if ! secret_exists "$dsn_secret"; then
    step "Creating Secret $dsn_secret"
    password=$(kubectl --namespace "$DEV_NAMESPACE" get secret "$postgres_secret" -o jsonpath='{.data.password}' | base64 --decode)
    kubectl --namespace "$DEV_NAMESPACE" create secret generic "$dsn_secret" \
      --from-file="$dsn_key"=<(printf 'postgres://postgres:%s@postgres.%s.svc:5432/idekube?sslmode=disable' "$password" "$DEV_NAMESPACE") >/dev/null
  fi
  if ! secret_exists "$kek_secret"; then
    step "Creating Secret $kek_secret with a new KEK"
    kek=$(head -c 32 /dev/urandom | base64 | tr -d '\n')
    kubectl --namespace "$DEV_NAMESPACE" create secret generic "$kek_secret" \
      --from-file="$kek_key"=<(printf '1:%s\n' "$kek") >/dev/null
  fi
}

deploy_postgres() {
  step "Deploying PostgreSQL ($POSTGRES_IMAGE)"
  sed "s|@POSTGRES_IMAGE@|$POSTGRES_IMAGE|g" "$postgres_manifest" | kubectl --namespace "$DEV_NAMESPACE" apply -f -
  kubectl --namespace "$DEV_NAMESPACE" rollout status deployment/postgres --timeout "$DEV_READY_TIMEOUT"
}

deploy_platform() {
  local image_id
  image_id=$("$DOCKER" image inspect --format '{{.Id}}' "$platform_image")
  step "Installing release $DEV_RELEASE of the idekube-platform chart with $platform_image"
  # The image ID annotation rolls the pods when a rebuilt image keeps its tag.
  helm upgrade --install "$DEV_RELEASE" "$chart" --namespace "$DEV_NAMESPACE" --values "$dev_values" \
    --set-string image.repository="$PLATFORM_IMAGE_REPOSITORY" --set-string image.tag="$PLATFORM_IMAGE_TAG" \
    --set-string database.dsnSecret.name="$dsn_secret" --set-string database.dsnSecret.key="$dsn_key" \
    --set-string keyProvider.file.secretName="$kek_secret" --set-string keyProvider.file.secretKey="$kek_key" \
    --set-string "podAnnotations.idekube\.io/dev-image-id=$image_id" \
    --wait --timeout "$DEV_READY_TIMEOUT"
  local deployment
  for deployment in $(release_deployments); do
    kubectl --namespace "$DEV_NAMESPACE" rollout status "$deployment" --timeout "$DEV_READY_TIMEOUT"
  done
}

release_deployments() {
  kubectl --namespace "$DEV_NAMESPACE" get deployments --selector "app.kubernetes.io/instance=$DEV_RELEASE" --output name
}

# check_ready port-forwards to the ops port of one Deployment and prints the status and body of GET /readyz.
check_ready() {
  local deployment=$1 port log body local_port="" status forwarder
  port=$(kubectl --namespace "$DEV_NAMESPACE" get "$deployment" \
    --output jsonpath='{.spec.template.spec.containers[0].ports[?(@.name=="ops")].containerPort}')
  log=$DEV_KIND_DIR/port-forward.log
  body=$DEV_KIND_DIR/readyz.body
  kubectl --namespace "$DEV_NAMESPACE" port-forward --address 127.0.0.1 "$deployment" ":$port" >"$log" 2>&1 &
  forwarder=$!
  for _ in $(seq 1 50); do
    local_port=$(sed -n 's/^Forwarding from 127\.0\.0\.1:\([0-9]*\) -> .*/\1/p' "$log" | head -n 1)
    [[ -n $local_port ]] && break
    kill -0 "$forwarder" 2>/dev/null || break
    sleep 0.2
  done
  if [[ -z $local_port ]]; then
    kill "$forwarder" 2>/dev/null || true
    echo "port-forward to $deployment failed:" >&2
    cat "$log" >&2
    return 1
  fi
  status=$(curl --silent --show-error --max-time 10 --output "$body" --write-out '%{http_code}' "http://127.0.0.1:$local_port/readyz") || status=000
  kill "$forwarder"
  wait "$forwarder" 2>/dev/null || true
  echo "GET /readyz of $deployment (ops port $port): HTTP $status"
  cat "$body"
  echo
  [[ $status == 200 ]]
}

up() {
  require "$DOCKER" "$KUBECTL" curl
  : "${KIND_NODE_IMAGE:?}" "${PLATFORM_IMAGE_REPOSITORY:?}" "${PLATFORM_IMAGE_TAG:?}" "${POSTGRES_IMAGE:?}"
  platform_image=$PLATFORM_IMAGE_REPOSITORY:$PLATFORM_IMAGE_TAG
  mkdir -p "$DEV_KIND_DIR"
  chmod 700 "$DEV_KIND_DIR"
  ensure_cluster
  load_images
  apply_namespace
  create_secrets
  deploy_postgres
  deploy_platform
  step "Checking readiness"
  local deployment failed=0
  for deployment in $(release_deployments); do
    check_ready "$deployment" || failed=1
  done
  kubectl --namespace "$DEV_NAMESPACE" get pods --output wide
  if ((failed)); then
    echo "a platform process is not ready" >&2
    exit 1
  fi
  step "dev environment ready in ${SECONDS}s; kubeconfig $kubeconfig, context $context, namespace $DEV_NAMESPACE"
}

down() {
  if cluster_exists; then
    step "Deleting kind cluster $DEV_CLUSTER"
    mkdir -p "$DEV_KIND_DIR"
    "$KIND" delete cluster --name "$DEV_CLUSTER" --kubeconfig "$kubeconfig"
  fi
  step "Removing $DEV_KIND_DIR"
  rm -rf "$DEV_KIND_DIR"
}

status() {
  if ! cluster_exists; then
    echo "kind cluster $DEV_CLUSTER does not exist; run make dev-up"
    return
  fi
  [[ -f $kubeconfig ]] || "$KIND" export kubeconfig --name "$DEV_CLUSTER" --kubeconfig "$kubeconfig"
  step "kind cluster $DEV_CLUSTER: kubeconfig $kubeconfig, context $context"
  kubectl get nodes --output wide
  kubectl --namespace "$DEV_NAMESPACE" get deployments,pods,services --output wide
  helm --namespace "$DEV_NAMESPACE" list
}

# logs keeps diagnostics of a failed run before dev-down deletes the cluster; one missing piece does not stop the rest.
logs() {
  local dir=${1:-} pod failed=0
  [[ -n $dir ]] || usage
  if ! cluster_exists; then
    echo "kind cluster $DEV_CLUSTER does not exist; no logs to collect" >&2
    return
  fi
  [[ -f $kubeconfig ]] || "$KIND" export kubeconfig --name "$DEV_CLUSTER" --kubeconfig "$kubeconfig"
  rm -rf "$dir"
  mkdir -p "$dir/pods"
  step "Writing the state of $DEV_NAMESPACE, its pod logs, and the kind node logs to $dir"
  kubectl --namespace "$DEV_NAMESPACE" get deployments,pods,services,endpointslices,events --output wide >"$dir/namespace.txt" 2>&1 || failed=1
  helm --namespace "$DEV_NAMESPACE" list >"$dir/helm.txt" 2>&1 || failed=1
  for pod in $(kubectl --namespace "$DEV_NAMESPACE" get pods --output name); do
    kubectl --namespace "$DEV_NAMESPACE" logs "$pod" --all-containers --prefix --timestamps >"$dir/pods/${pod#pod/}.log" 2>&1 || failed=1
    # Only pods whose containers restarted have previous logs.
    kubectl --namespace "$DEV_NAMESPACE" logs "$pod" --all-containers --prefix --timestamps --previous \
      >"$dir/pods/${pod#pod/}.previous.log" 2>/dev/null || rm -f "$dir/pods/${pod#pod/}.previous.log"
  done
  "$KIND" export logs "$dir/kind" --name "$DEV_CLUSTER" >/dev/null || failed=1
  if ((failed)); then
    echo "some diagnostics could not be collected; see the files in $dir" >&2
    return 1
  fi
}

case "${1:-}" in
  up) up ;;
  down) down ;;
  status) status ;;
  logs) logs "${2:-}" ;;
  *) usage ;;
esac
