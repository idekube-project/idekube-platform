#!/usr/bin/env bash
# Runs a Zitadel OpenID Connect identity provider in the idekube-dev namespace,
# at https://zitadel.<WS_DOMAIN>: under the workspaces' wildcard name and
# certificate, so that both Chrome and the API server trust it with no extra
# DNS record or CA setup. Its data lives in the pod and is gone with it.
#
#   CONTEXT=idekube WS_DOMAIN=ws.example.org SECRET=example-tls scripts/cluster/zitadel.sh up
#   scripts/cluster/zitadel.sh seed https://idekube.example.org > e2e/zitadel.json
#   scripts/cluster/zitadel.sh register https://idekube.example.org e2e/zitadel.json
#   scripts/cluster/zitadel.sh down
#
# seed creates an IDEKube project, a confidential OIDC Web application (redirect
# URI <platform>/v1/auth/oidc/zitadel/callback) and test users via Zitadel's
# REST API, registers the provider in the platform's auth.providers settings,
# and prints the issuer, client credentials, admin PAT and seeded users as JSON.
set -euo pipefail

CONTEXT=${CONTEXT:-idekube}
NAMESPACE=${NAMESPACE:-idekube}
DEV=idekube-dev
IMAGE=ghcr.io/zitadel/zitadel:v2.71.19
POSTGRES=docker.io/library/postgres:17-alpine
# 32-byte development masterkey required by Zitadel.
MASTERKEY=idekube-dev-zitadel-masterkey-32
k() { kubectl --context "$CONTEXT" "$@"; }

up() {
	: "${WS_DOMAIN:?the domain of the workspaces, e.g. ws.example.org}" "${SECRET:?the TLS secret of that domain}"
	local host=zitadel.$WS_DOMAIN

	k apply -f - <<<"apiVersion: v1
kind: Namespace
metadata: {name: $DEV}"
	k -n "$NAMESPACE" get secret "$SECRET" -o json |
		python3 -c 'import json,sys; s=json.load(sys.stdin); print(json.dumps({"apiVersion":"v1","kind":"Secret","type":s["type"],"metadata":{"name":"zitadel-tls"},"data":s["data"]}))' |
		k -n "$DEV" apply -f -

	k -n "$DEV" apply -f - <<EOF
apiVersion: apps/v1
kind: Deployment
metadata:
  name: zitadel
spec:
  replicas: 1
  strategy: {type: Recreate}
  selector:
    matchLabels: {app: zitadel}
  template:
    metadata:
      labels: {app: zitadel}
      annotations: {kubectl.kubernetes.io/default-container: zitadel}
    spec:
      # Prevent Kubernetes from injecting ZITADEL_PORT=tcp://... from the zitadel Service.
      enableServiceLinks: false
      initContainers:
        - name: pat-dir
          image: $POSTGRES
          imagePullPolicy: IfNotPresent
          command: ["sh", "-c", "chmod 0777 /zitadel-pat"]
          volumeMounts:
            - {name: pat, mountPath: /zitadel-pat}
        - name: postgres
          image: $POSTGRES
          imagePullPolicy: IfNotPresent
          restartPolicy: Always
          env:
            - {name: POSTGRES_USER, value: postgres}
            - {name: POSTGRES_PASSWORD, value: postgres}
            - {name: POSTGRES_DB, value: postgres}
          ports:
            - {name: postgres, containerPort: 5432}
          readinessProbe:
            exec:
              command: ["pg_isready", "-U", "postgres"]
            periodSeconds: 2
            failureThreshold: 30
          volumeMounts:
            - {name: pgdata, mountPath: /var/lib/postgresql/data}
            - {name: pat, mountPath: /zitadel-pat}
          resources:
            requests: {cpu: 50m, memory: 128Mi}
            limits: {memory: 512Mi}
      containers:
        - name: zitadel
          image: $IMAGE
          imagePullPolicy: IfNotPresent
          args:
            - start-from-init
            - --masterkey
            - "$MASTERKEY"
            - --tlsMode
            - disabled
          env:
            - {name: ZITADEL_PORT, value: "8080"}
            - {name: ZITADEL_DATABASE_POSTGRES_HOST, value: 127.0.0.1}
            - {name: ZITADEL_DATABASE_POSTGRES_PORT, value: "5432"}
            - {name: ZITADEL_DATABASE_POSTGRES_DATABASE, value: zitadel}
            - {name: ZITADEL_DATABASE_POSTGRES_USER_USERNAME, value: zitadel}
            - {name: ZITADEL_DATABASE_POSTGRES_USER_PASSWORD, value: zitadel}
            - {name: ZITADEL_DATABASE_POSTGRES_USER_SSL_MODE, value: disable}
            - {name: ZITADEL_DATABASE_POSTGRES_ADMIN_USERNAME, value: postgres}
            - {name: ZITADEL_DATABASE_POSTGRES_ADMIN_PASSWORD, value: postgres}
            - {name: ZITADEL_DATABASE_POSTGRES_ADMIN_SSL_MODE, value: disable}
            - {name: ZITADEL_EXTERNALDOMAIN, value: "$host"}
            - {name: ZITADEL_EXTERNALPORT, value: "443"}
            - {name: ZITADEL_EXTERNALSECURE, value: "true"}
            - {name: ZITADEL_TLS_ENABLED, value: "false"}
            - {name: ZITADEL_DEFAULTINSTANCE_DOMAINPOLICY_USERLOGINMUSTBEDOMAIN, value: "false"}
            - {name: ZITADEL_FIRSTINSTANCE_PATPATH, value: /zitadel-pat/admin.pat}
            - {name: ZITADEL_FIRSTINSTANCE_ORG_NAME, value: IDEKube}
            - {name: ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_USERNAME, value: idekube-admin}
            - {name: ZITADEL_FIRSTINSTANCE_ORG_MACHINE_MACHINE_NAME, value: "IDEKube Admin"}
            - {name: ZITADEL_FIRSTINSTANCE_ORG_MACHINE_PAT_EXPIRATIONDATE, value: "2099-01-01T00:00:00Z"}
          ports:
            - {name: http, containerPort: 8080}
          volumeMounts:
            - {name: pat, mountPath: /zitadel-pat}
          startupProbe:
            httpGet: {path: /debug/ready, port: http}
            periodSeconds: 3
            failureThreshold: 80
          readinessProbe:
            httpGet: {path: /debug/ready, port: http}
            periodSeconds: 5
          resources:
            requests: {cpu: 100m, memory: 256Mi}
            limits: {memory: 1Gi}
      volumes:
        - name: pgdata
          emptyDir: {}
        - name: pat
          emptyDir: {}
---
apiVersion: v1
kind: Service
metadata:
  name: zitadel
spec:
  selector: {app: zitadel}
  ports:
    - {name: http, port: 80, targetPort: http}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: zitadel
  annotations:
    nginx.ingress.kubernetes.io/proxy-buffer-size: 16k
spec:
  ingressClassName: nginx
  tls:
    - {hosts: ["$host"], secretName: zitadel-tls}
  rules:
    - host: $host
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service: {name: zitadel, port: {name: http}}
EOF
	k -n "$DEV" rollout status deploy/zitadel --timeout=10m
	echo "https://$host" >&2
}

platform_url() {
	if [ -n "${1:-}" ]; then
		printf '%s\n' "${1%/}"
		return
	fi
	local url
	url=$(k -n "$NAMESPACE" get configmap idekube-settings -o jsonpath='{.data.settings\.yaml}' | sed -n 's/^ *external_url: //p')
	: "${url:?could not determine external_url from configmap idekube-settings; pass the platform URL explicitly}"
	printf '%s\n' "${url%/}"
}

register() {
	local platform seed_file work password
	platform=$(platform_url "${1:-}")
	seed_file=${2:-}
	work=$(mktemp)
	trap 'rm -f "$work"' RETURN
	if [ "$seed_file" = "-" ]; then
		cat >"$work"
	elif [ -n "$seed_file" ]; then
		cp "$seed_file" "$work"
	else
		if [ ! -t 0 ]; then
			cat >"$work"
		fi
		if [ ! -s "$work" ]; then
			seed_file=$(dirname "$0")/../../e2e/zitadel.json
			[ -f "$seed_file" ] || { echo "seed file $seed_file not found; pass a seed JSON file or pipe it on stdin" >&2; exit 1; }
			cp "$seed_file" "$work"
		fi
	fi
	password=${ADMIN_PASSWORD:-}
	if [ -z "${ADMIN_TOKEN:-}" ] && [ -z "$password" ]; then
		password=$(k -n "$NAMESPACE" get secret idekube -o jsonpath='{.data.admin-password}' | base64 -d)
	fi
	ADMIN_TOKEN=${ADMIN_TOKEN:-} ADMIN_PASSWORD=$password python3 - "$platform" "$work" <<'EOF'
import json
import os
import sys
import time
import urllib.error
import urllib.request

platform = sys.argv[1].rstrip("/")
with open(sys.argv[2], encoding="utf-8") as fh:
    seed = json.load(fh)

for key in ("issuer", "client_id", "client_secret"):
    if not seed.get(key):
        raise RuntimeError(f"seed JSON is missing required field {key!r}")

def call(method, path, body=None, token=None, allow=()):
    headers = {"Accept": "application/json"}
    if token:
        headers["Authorization"] = f"Bearer {token}"
    data = None
    if body is not None:
        headers["Content-Type"] = "application/json"
        data = json.dumps(body).encode()
    req = urllib.request.Request(platform + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            raw = resp.read().decode()
            return resp.status, (json.loads(raw) if raw else {})
    except urllib.error.HTTPError as err:
        raw = err.read().decode()
        parsed = json.loads(raw) if raw.startswith("{") else {}
        if err.code in allow:
            return err.code, parsed
        raise RuntimeError(f"{method} {path}: {err.code} {raw}") from err

# Wait until the platform ingress serves /v1/meta cleanly.
for attempt in range(30):
    try:
        status, _ = call("GET", "/v1/meta")
        if status == 200:
            break
    except Exception:
        if attempt == 29:
            raise
        time.sleep(2)

token = os.environ.get("ADMIN_TOKEN", "").strip()
if not token:
    password = os.environ.get("ADMIN_PASSWORD", "")
    if not password:
        raise RuntimeError("ADMIN_TOKEN or ADMIN_PASSWORD is required to register the Zitadel OIDC provider")
    status, login = call(
        "POST",
        "/v1/auth/login",
        {"username": "admin", "password": password},
        allow=(401,),
    )
    token = (login.get("tokens") or {}).get("access_token", "")
    if status != 200 or not token:
        raise RuntimeError(
            "bootstrap admin login did not return tokens (check admin-password or set ADMIN_TOKEN if MFA is enabled)"
        )

# Keep existing providers verbatim so their masked secrets are preserved by PATCH /v1/settings/auth.
_, sections = call("GET", "/v1/settings", token=token)
auth_section = next((s for s in sections if s.get("name") == "auth"), None)
if auth_section is None:
    raise RuntimeError("GET /v1/settings returned no 'auth' section")
existing = (auth_section.get("value") or {}).get("providers") or []

entry = {
    "name": "zitadel",
    "display_name": "Zitadel",
    "issuer": seed["issuer"],
    "client_id": seed["client_id"],
    "client_secret": seed["client_secret"],
    "scopes": ["openid", "profile", "email"],
    "auto_create": True,
}

updated = []
replaced = False
for provider in existing:
    if provider.get("name") == "zitadel":
        if not replaced:
            updated.append(entry)
            replaced = True
    else:
        updated.append(provider)
if not replaced:
    updated.append(entry)

call("PATCH", "/v1/settings/auth", {"providers": updated}, token=token)

# Verify /v1/meta advertises the registered Zitadel provider across replicas.
advertised = False
for attempt in range(15):
    _, meta = call("GET", "/v1/meta")
    providers = (meta.get("auth") or {}).get("providers") or []
    if any(p.get("name") == "zitadel" for p in providers):
        advertised = True
        break
    if attempt < 14:
        time.sleep(1)
if not advertised:
    raise RuntimeError("GET /v1/meta did not advertise provider 'zitadel' after PATCH /v1/settings/auth")

print(f"registered OIDC provider 'zitadel' on {platform} (issuer: {seed['issuer']})", file=sys.stderr)
EOF
}

seed() {
	local platform host pat out
	platform=$(platform_url "${1:-}")
	host=$(k -n "$DEV" get ingress zitadel -o jsonpath='{.spec.rules[0].host}')
	pat=$(k -n "$DEV" exec deploy/zitadel -c postgres -- cat /zitadel-pat/admin.pat)
	out=$(python3 - "https://$host" "$pat" "$platform" <<'EOF'
import json
import sys
import time
import urllib.error
import urllib.request

issuer, pat, platform = sys.argv[1], sys.argv[2].strip(), sys.argv[3]
headers = {
    "Authorization": f"Bearer {pat}",
    "Content-Type": "application/json",
    "Accept": "application/json",
}

def call(method, path, body=None, allow=(), allow_no_change=False):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(issuer + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            raw = resp.read().decode()
            return resp.status, (json.loads(raw) if raw else {})
    except urllib.error.HTTPError as err:
        raw = err.read().decode()
        parsed = json.loads(raw) if raw.startswith("{") else {}
        if err.code in allow or (allow_no_change and err.code == 400 and "No changes" in parsed.get("message", "")):
            return err.code, parsed
        raise RuntimeError(f"{method} {path}: {err.code} {raw}") from err

# Wait until the ingress routes HTTPS traffic to Zitadel cleanly.
for attempt in range(30):
    try:
        status, _ = call("GET", "/.well-known/openid-configuration")
        if status == 200:
            break
    except Exception:
        if attempt == 29:
            raise
        time.sleep(2)

# 1. Project with role assertions enabled so userinfo carries project roles.
_, projects = call(
    "POST",
    "/management/v1/projects/_search",
    {"queries": [{"nameQuery": {"name": "IDEKube", "method": "TEXT_QUERY_METHOD_EQUALS"}}]},
)
items = projects.get("result") or []
if items:
    project_id = items[0]["id"]
    call(
        "PUT",
        f"/management/v1/projects/{project_id}",
        {"name": "IDEKube", "projectRoleAssertion": True, "projectRoleCheck": False},
        allow_no_change=True,
    )
else:
    _, created = call(
        "POST",
        "/management/v1/projects",
        {"name": "IDEKube", "projectRoleAssertion": True, "projectRoleCheck": False},
    )
    project_id = created["id"]

# Ensure the project role exists for user_filter assertions.
call(
    "POST",
    f"/management/v1/projects/{project_id}/roles",
    {"roleKey": "idekube-member", "displayName": "IDEKube Member", "group": "idekube"},
    allow=(409,),
)

# 2. Confidential OIDC Web application (POST auth matches both AuthStyleInParams and AuthStyleAutoDetect).
redirect_uri = f"{platform}/v1/auth/oidc/zitadel/callback"
_, apps = call(
    "POST",
    f"/management/v1/projects/{project_id}/apps/_search",
    {"queries": [{"nameQuery": {"name": "IDEKube", "method": "TEXT_QUERY_METHOD_EQUALS"}}]},
)
app_items = apps.get("result") or []
if app_items:
    app = app_items[0]
    app_id = app["id"]
    client_id = app["oidcConfig"]["clientId"]
    call(
        "PUT",
        f"/management/v1/projects/{project_id}/apps/{app_id}/oidc_config",
        {
            "redirectUris": [redirect_uri],
            "responseTypes": ["OIDC_RESPONSE_TYPE_CODE"],
            "grantTypes": ["OIDC_GRANT_TYPE_AUTHORIZATION_CODE"],
            "appType": "OIDC_APP_TYPE_WEB",
            "authMethodType": "OIDC_AUTH_METHOD_TYPE_POST",
            "postLogoutRedirectUris": [platform],
            "version": "OIDC_VERSION_1_0",
            "devMode": False,
            "accessTokenType": "OIDC_TOKEN_TYPE_BEARER",
            "accessTokenRoleAssertion": True,
            "idTokenRoleAssertion": True,
            "idTokenUserinfoAssertion": True,
            "skipNativeAppSuccessPage": True,
        },
        allow_no_change=True,
    )
    _, rotated = call(
        "POST",
        f"/management/v1/projects/{project_id}/apps/{app_id}/oidc_config/_generate_client_secret",
        {},
    )
    client_secret = rotated["clientSecret"]
else:
    _, created = call(
        "POST",
        f"/management/v1/projects/{project_id}/apps/oidc",
        {
            "name": "IDEKube",
            "redirectUris": [redirect_uri],
            "responseTypes": ["OIDC_RESPONSE_TYPE_CODE"],
            "grantTypes": ["OIDC_GRANT_TYPE_AUTHORIZATION_CODE"],
            "appType": "OIDC_APP_TYPE_WEB",
            "authMethodType": "OIDC_AUTH_METHOD_TYPE_POST",
            "postLogoutRedirectUris": [platform],
            "version": "OIDC_VERSION_1_0",
            "devMode": False,
            "accessTokenType": "OIDC_TOKEN_TYPE_BEARER",
            "accessTokenRoleAssertion": True,
            "idTokenRoleAssertion": True,
            "idTokenUserinfoAssertion": True,
            "skipNativeAppSuccessPage": True,
        },
    )
    app_id = created["appId"]
    client_id = created["clientId"]
    client_secret = created["clientSecret"]

# 3. Seeded human accounts with verified emails and non-expiring passwords.
org_id = None
_, org = call("GET", "/management/v1/orgs/me")
org_id = org["org"]["id"]

wanted_users = [
    {
        "key": "member",
        "username": "zoe-member",
        "password": "Zitadel-User1!",
        "first_name": "Zoe",
        "last_name": "Member",
        "display_name": "Zoe Member",
        "email": "zoe.member@allowed.example.test",
        "roles": ["idekube-member"],
    },
    {
        "key": "linker",
        "username": "zack-linker",
        "password": "Zitadel-User1!",
        "first_name": "Zack",
        "last_name": "Linker",
        "display_name": "Zack Linker",
        "email": "zack.linker@allowed.example.test",
        "roles": ["idekube-member"],
    },
    {
        "key": "outsider",
        "username": "zane-outsider",
        "password": "Zitadel-User1!",
        "first_name": "Zane",
        "last_name": "Outsider",
        "display_name": "Zane Outsider",
        "email": "zane.outsider@outside.example.test",
        "roles": [],
    },
]

users_out = {}
for spec in wanted_users:
    _, found = call(
        "POST",
        "/v2/users",
        {"queries": [{"userNameQuery": {"userName": spec["username"], "method": "TEXT_QUERY_METHOD_EQUALS"}}]},
    )
    existing = found.get("result") or []
    if existing:
        user_id = existing[0]["userId"]
        call(
            "POST",
            f"/v2/users/{user_id}/password",
            {"newPassword": {"password": spec["password"], "changeRequired": False}},
        )
    else:
        _, created = call(
            "POST",
            "/v2/users/human",
            {
                "username": spec["username"],
                "organization": {"orgId": org_id},
                "profile": {
                    "givenName": spec["first_name"],
                    "familyName": spec["last_name"],
                    "displayName": spec["display_name"],
                    "preferredLanguage": "en",
                },
                "email": {"email": spec["email"], "isVerified": True},
                "password": {"password": spec["password"], "changeRequired": False},
            },
        )
        user_id = created["userId"]
    if spec["roles"]:
        call(
            "POST",
            f"/management/v1/users/{user_id}/grants",
            {"projectId": project_id, "roleKeys": spec["roles"]},
            allow=(409,),
        )
    users_out[spec["key"]] = {
        "id": user_id,
        "username": spec["username"],
        "password": spec["password"],
        "email": spec["email"],
        "display_name": spec["display_name"],
        "roles": spec["roles"],
    }

print(
    json.dumps(
        {
            "issuer": issuer,
            "org_id": org_id,
            "project_id": project_id,
            "app_id": app_id,
            "client_id": client_id,
            "client_secret": client_secret,
            "pat": pat,
            "users": users_out,
        },
        indent=2,
    )
)
EOF
	)
	register "$platform" <<<"$out"
	printf '%s\n' "$out"
}

down() {
	k -n "$DEV" delete deploy/zitadel service/zitadel ingress/zitadel secret/zitadel-tls --ignore-not-found
}

"${1:?up, seed, register or down}" "${@:2}"
