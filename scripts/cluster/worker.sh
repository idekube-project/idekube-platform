#!/usr/bin/env bash
# Runs a second worker for developing what takes more than one: a cluster of
# its own, the minikube profile <CONTEXT>-plain on the first one's Docker
# network, enrolled in the platform of CONTEXT as the worker "plain". Its
# network is minikube's default, which enforces no network policy, so that it
# also shows what the platform says of such a worker. It is cordoned: nothing
# goes to it but what names it, as the @workers end-to-end specs do.
#
#   scripts/cluster/worker.sh up     # the cluster, the worker and its agent
#   scripts/cluster/worker.sh sync   # the agent of the release the platform runs now; nothing without the cluster
#   scripts/cluster/worker.sh down   # the cluster; the worker stays enrolled, and the next up gives it a new token
set -euo pipefail

CONTEXT=${CONTEXT:-idekube}
NAMESPACE=${NAMESPACE:-idekube}
REGISTRY=${REGISTRY:-ghcr.io/idekube-project}
WORKER=${WORKER:-plain}
SECOND=$CONTEXT-plain
CHART=$(dirname "$0")/../../deploy/helm/idekube-platform/charts/idekube-worker
k() { kubectl --context "$CONTEXT" -n "$NAMESPACE" "$@"; }
there() { minikube -p "$SECOND" status >/dev/null 2>&1; }

# The release the platform runs, unless TAG names one.
tag() {
	[ -n "${TAG:-}" ] && { echo "$TAG"; return; }
	k get deploy idekube-agent -o jsonpath='{.spec.template.spec.containers[0].image}' | sed 's/.*://'
}

# load hands the second cluster the images its agent and its workspaces'
# sidecars run: it pulls from no registry.
load() {
	minikube -p "$SECOND" image load "$REGISTRY/idekube-platform-agent:$1" "$REGISTRY/idekube-platform-sidecar:$1"
}

# api calls the platform as its administrator: api <method> <path> [body].
api() {
	local body=${3:-}
	curl -fsS -X "$1" "$URL$2" -H "Authorization: Bearer $ACCESS" -H 'Content-Type: application/json' ${body:+-d "$body"}
}
field() { python3 -c 'import json, sys; print(json.load(sys.stdin)'"$1"')'; }

# token enrolls the worker, or gives the one there a new token, and prints it.
token() {
	local password id enrolled
	password=$(k get secret idekube -o jsonpath='{.data.admin-password}' | base64 -d)
	ACCESS=$(curl -fsS -X POST "$URL/v1/auth/login" -H 'Content-Type: application/json' \
		-d "{\"username\":\"admin\",\"password\":\"$password\"}" | field '["tokens"]["access_token"]')
	id=$(api GET /v1/workers | python3 -c 'import json, sys
print(next((w["id"] for w in json.load(sys.stdin) if w["name"] == sys.argv[1]), ""))' "$WORKER")
	if [ -n "$id" ]; then
		api POST "/v1/workers/$id/token?revoke=true" | field '["token"]'
		return
	fi
	enrolled=$(api POST /v1/workers "{\"name\":\"$WORKER\",\"title\":\"Plain\"}")
	api PATCH "/v1/workers/$(field '["worker"]["id"]' <<<"$enrolled")" '{"state":"cordoned"}' >/dev/null
	field '["token"]' <<<"$enrolled"
}

up() {
	local ip release secret
	# Each cluster's kube-proxy and kubelet watch files; the default of 128
	# does not last for two.
	[ "$(sysctl -n fs.inotify.max_user_instances)" -ge 512 ] ||
		echo "warning: fs.inotify.max_user_instances is under 512, and a second cluster may fail with 'too many open files': sudo sysctl fs.inotify.max_user_instances=512" >&2
	# Beside the first node, on its network, where each reaches the other.
	ip=$(minikube -p "$CONTEXT" ip | awk -F. '{print $1 "." $2 "." $3 "." $4 + 1}')
	there || minikube -p "$SECOND" start --network="$CONTEXT" --static-ip="$ip" --addons=ingress --cpus=2 --memory=3072
	release=$(tag)
	load "$release"
	if helm --kube-context "$SECOND" -n "$NAMESPACE" status "$WORKER" >/dev/null 2>&1; then
		helm --kube-context "$SECOND" -n "$NAMESPACE" upgrade "$WORKER" "$CHART" --reuse-values \
			--set agent.image.tag="$release" --wait --timeout 5m
		return
	fi
	URL=$(k get configmap idekube-settings -o jsonpath='{.data.settings\.yaml}' | sed -n 's/^ *external_url: //p')
	secret=$(token)
	# Its workspaces are served on nip.io names over HTTP: a platform served
	# over HTTPS shows them, but its pages cannot call them.
	helm --kube-context "$SECOND" -n "$NAMESPACE" upgrade --install "$WORKER" "$CHART" --create-namespace \
		--set controlPlane.url="$URL" --set controlPlane.insecure="$([ "${URL#https}" = "$URL" ] && echo true || echo false)" \
		--set token="$secret" --set agent.image.tag="$release" --set agent.replicas=1 \
		--set workspaces.domain="ws.$ip.nip.io" --set workspaces.scheme=http --set gateway.ingress.enabled=true \
		--wait --timeout 5m
}

sync() {
	there || return 0
	local release
	release=$(tag)
	load "$release"
	helm --kube-context "$SECOND" -n "$NAMESPACE" upgrade "$WORKER" "$CHART" --reuse-values \
		--set agent.image.tag="$release" --wait --timeout 5m
}

down() {
	! there || minikube -p "$SECOND" delete
}

"${1:?up, sync or down}"
