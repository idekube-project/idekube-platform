#!/usr/bin/env bash
# End-to-end check of a running installation: sign in, run a workspace, reach
# it through the ingress, stop, resize, restart and delete it.
#
#   scripts/test/e2e.sh               # the `make minikube.up` installation
#   CONTEXT=prod NAMESPACE=idekube BASE_URL=https://idekube.example.org scripts/test/e2e.sh
set -euo pipefail

CONTEXT=${CONTEXT:-idekube}
NAMESPACE=${NAMESPACE:-idekube}
k() { kubectl --context "$CONTEXT" -n "$NAMESPACE" "$@"; }
BASE_URL=${BASE_URL:-http://$(k get ingress idekube -o jsonpath='{.spec.rules[0].host}')}
PASSWORD=${PASSWORD:-$(k get secret idekube -o jsonpath='{.data.admin-password}' | base64 -d)}

field() { python3 -c "import json,sys; print(json.load(sys.stdin)$1)"; }
api() { curl -sS --fail-with-body -H "authorization: Bearer $TOKEN" -H 'content-type: application/json' "$@"; }
step() { printf '\n== %s\n' "$*"; }
jar=$(mktemp)
trap 'rm -f "$jar"' EXIT

step "sign in at $BASE_URL"
TOKEN=$(curl -sS --fail-with-body "$BASE_URL/v1/auth/login" -H 'content-type: application/json' \
  -d "{\"username\":\"admin\",\"password\":\"$PASSWORD\"}" | field "['tokens']['access_token']")
api "$BASE_URL/v1/system"; echo

step "publish a template and create a workspace"
source="name: e2e-$RANDOM
image: traefik/whoami:v1.10
home: /data
resources: {cpu: 500m, memory: 256Mi, storage: 128Mi}"
template=$(api -X POST "$BASE_URL/v1/templates" \
  -d "$(python3 -c 'import json,sys; print(json.dumps({"source": sys.argv[1]}))' "$source")" | field "['id']")
api -X POST "$BASE_URL/v1/templates/$template/revisions/1/submit" >/dev/null
api -X POST "$BASE_URL/v1/templates/$template/revisions/1/approve" -d '{}' >/dev/null
workspace=$(api -X POST "$BASE_URL/v1/workspaces" -d "{\"name\":\"e2e\",\"template_id\":\"$template\"}")
id=$(field "['id']" <<<"$workspace")
url=$(field "['url']" <<<"$workspace")
echo "workspace $id at $url"

wait_phase() {
  for _ in $(seq 60); do
    state=$(api "$BASE_URL/v1/workspaces/$id")
    [ "$(field "['phase']" <<<"$state")" = "$1" ] && { echo "phase: $1"; return; }
    sleep 2
  done
  echo "timed out waiting for '$1': $state" >&2
  exit 1
}
expect() { [ "$2" = "$3" ] && echo "ok: $1 ($3)" || { echo "FAILED: $1: expected $2, got $3" >&2; exit 1; }; }

wait_phase running
volume=$(api "$BASE_URL/v1/volumes?workspace_id=$id" | field "['items'][0]['id']")
owned() { k get deployment,service,secret,ingress -l "idekube.io/workspace=$id" "$@"; k get persistentvolumeclaim --ignore-not-found "vol-$volume" "$@"; }
owned

if [ "$url" != None ]; then
  step "reach the workspace through the ingress"
  sleep 5 # let the ingress controller pick the new host up
  expect "a visitor without a session is sent to sign in" 302 "$(curl -s -o /dev/null -w '%{http_code}' "$url")"
  ticket_url=$(api -X POST "$BASE_URL/v1/workspaces/$id/session" -d '{"path":"/"}' | field "['url']")
  expect "a ticket opens the workspace" 200 "$(curl -s -o /dev/null -c "$jar" -w '%{http_code}' "$ticket_url")"
  expect "the session cookie keeps it open" 200 "$(curl -s -o /dev/null -b "$jar" -w '%{http_code}' "${url}again")"
fi

step "stop, resize, start"
api -X POST "$BASE_URL/v1/workspaces/$id/stop" >/dev/null
wait_phase stopped
expect "a stopped workspace keeps nothing but its volume" "persistentvolumeclaim/vol-$volume" "$(owned -o name)"
api -X PATCH "$BASE_URL/v1/workspaces/$id" -d '{"memory_mb":384}' >/dev/null
api -X POST "$BASE_URL/v1/workspaces/$id/start" >/dev/null
wait_phase running
expect "the new limit is applied" 384Mi \
  "$(k get deployment "ws-$id" -o jsonpath='{.spec.template.spec.containers[0].resources.limits.memory}')"

step "delete"
api -X DELETE "$BASE_URL/v1/workspaces/$id"
for _ in $(seq 60); do
  left=$(owned -o name | wc -l)
  [ "$left" = 0 ] && break
  sleep 2
done
expect "nothing is left in the cluster" 0 "$left"
api -X DELETE "$BASE_URL/v1/templates/$template"

printf '\nall checks passed\n'
