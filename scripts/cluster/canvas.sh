#!/usr/bin/env bash
# Runs a Canvas LMS for developing the Canvas plugin, in the idekube-dev
# namespace, at https://canvas.<WS_DOMAIN>: under the workspaces' wildcard name
# and certificate, so that it needs no DNS record or certificate of its own.
# Canvas must be served over HTTPS: the platform's pages, inside its frames,
# post forms back to it.
#
#   CONTEXT=idekube WS_DOMAIN=ws.example.org SECRET=example-tls scripts/cluster/canvas.sh up
#   scripts/cluster/canvas.sh seed https://idekube.example.org > canvas.json
#   scripts/cluster/canvas.sh down
#
# seed makes Canvas hold the people and courses of e2e/accounts.yaml (ACCOUNTS
# names another file), and a developer key for the REST API whose redirect
# goes to the platform; it prints the ids of the courses and the key.
set -euo pipefail

CONTEXT=${CONTEXT:-idekube}
NAMESPACE=${NAMESPACE:-idekube}
DEV=${CANVAS_NAMESPACE:-idekube-dev}
IMAGE=ghcr.io/edulinq/lms-docker-canvas-base:latest
CACHE=docker.io/valkey/valkey:8-alpine
k() { kubectl --context "$CONTEXT" "$@"; }

up() {
	: "${WS_DOMAIN:?the domain of the workspaces, e.g. ws.example.org}" "${SECRET:?the TLS secret of that domain}"
	local host=canvas.$WS_DOMAIN work
	if [[ "$DEV" != idekube-dev ]]; then
		[[ "$DEV" == idekube-canvas-test-* ]] || { echo "choose a namespace prefixed with idekube-canvas-test-" >&2; exit 1; }
		[[ -z "$(k get namespace "$DEV" --ignore-not-found -o name)" ]] || { echo "use a fresh Canvas test namespace" >&2; exit 1; }
		host=$DEV.$WS_DOMAIN
	fi
	work=$(mktemp -d)
	trap 'rm -rf "$work"' RETURN

	# Canvas's development LTI keys have 512 bits, which no up-to-date verifier
	# accepts: replace them with keys of this installation.
	docker run --rm --entrypoint cat "$IMAGE" /work/canvas-source/config/dynamic_settings.yml >"$work/dynamic_settings.yml"
	docker run --rm --entrypoint ruby "$IMAGE" -ropenssl -rjson -rbase64 -e '
		b = ->(n) { Base64.urlsafe_encode64(n.to_s(2), padding: false) }
		%w[past present future].each do |age|
			k = OpenSSL::PKey::RSA.generate(2048)
			puts JSON.generate({kty: "RSA", e: b.(k.e), n: b.(k.n), kid: "idekube-dev-#{age}-#{Time.now.to_i}", d: b.(k.d), p: b.(k.p),
				q: b.(k.q), dp: b.(k.dmp1), dq: b.(k.dmq1), qi: b.(k.iqmp)})
		end' >"$work/keys"
	python3 - "$work/dynamic_settings.yml" "$work/keys" <<'EOF'
import json, sys
path, keys = sys.argv[1], open(sys.argv[2]).read().split()
lines, out, block = open(path).read().split("\n"), [], False
for line in lines:
    stripped = line.strip()
    if stripped == "lti-keys:":
        block = True
    elif block and stripped.split(":")[0] in ("jwk-past.json", "jwk-present.json", "jwk-future.json"):
        name = stripped.split(":")[0]
        key = keys[["jwk-past.json", "jwk-present.json", "jwk-future.json"].index(name)]
        line = line[: len(line) - len(line.lstrip())] + name + ": " + json.dumps(key)
        if name == "jwk-future.json":
            block = False
    out.append(line)
open(path, "w").write("\n".join(out))
EOF
	printf 'development:\n  domain: "%s"\n  ssl: true\n' "$host" >"$work/domain.yml"
	# Canvas keeps LTI launches in Redis between its authorize and the tool's
	# launch, and caches in the null store unless told otherwise; a shared
	# cache lets seed's Rails runner change what Puma has cached.
	printf 'development:\n  url: redis://localhost:6379/0\n' >"$work/redis.yml"
	printf 'development:\n  cache_store: redis_cache_store\n' >"$work/cache_store.yml"
	# Canvas fetches the platform's public keys and refuses private addresses,
	# which is where the platform is in development.
	printf 'CanvasHttp.blocked_ip_ranges = []\n' >"$work/idekube_dev.rb"

	k apply -f - <<<"apiVersion: v1
kind: Namespace
metadata: {name: $DEV}"
	k -n "$DEV" create configmap canvas-config --from-file="$work/domain.yml" --from-file="$work/dynamic_settings.yml" --from-file="$work/cache_store.yml" --from-file="$work/redis.yml" --from-file="$work/idekube_dev.rb" \
		--dry-run=client -o yaml | k apply -f -
	k -n "$NAMESPACE" get secret "$SECRET" -o json |
		python3 -c 'import json,sys; s=json.load(sys.stdin); print(json.dumps({"apiVersion":"v1","kind":"Secret","type":s["type"],"metadata":{"name":"canvas-tls"},"data":s["data"]}))' |
		k -n "$DEV" apply -f -
	k -n "$DEV" apply -f - <<EOF
apiVersion: apps/v1
kind: Deployment
metadata:
  name: canvas
spec:
  replicas: 1
  strategy: {type: Recreate}
  selector:
    matchLabels: {app: canvas}
  template:
    metadata:
      labels: {app: canvas}
      annotations: {kubectl.kubernetes.io/default-container: canvas, idekube.io/config: "$(sha256sum "$work/dynamic_settings.yml" "$work/domain.yml" "$work/cache_store.yml" "$work/redis.yml" "$work/idekube_dev.rb" | sha256sum | cut -c1-16)"}
    spec:
      containers:
        - name: cache
          image: $CACHE
          args: [--save, "", --appendonly, "no"]
          resources:
            requests: {cpu: 20m, memory: 32Mi}
            limits: {memory: 256Mi}
        - name: canvas
          image: $IMAGE
          imagePullPolicy: IfNotPresent
          env:
            - {name: ADDITIONAL_ALLOWED_HOSTS, value: "$host"}
          ports:
            - {name: http, containerPort: 3000}
          volumeMounts:
            - {name: config, mountPath: /work/canvas-source/config/domain.yml, subPath: domain.yml}
            - {name: config, mountPath: /work/canvas-source/config/dynamic_settings.yml, subPath: dynamic_settings.yml}
            - {name: config, mountPath: /work/canvas-source/config/cache_store.yml, subPath: cache_store.yml}
            - {name: config, mountPath: /work/canvas-source/config/redis.yml, subPath: redis.yml}
            - {name: config, mountPath: /work/canvas-source/config/initializers/idekube_dev.rb, subPath: idekube_dev.rb}
          startupProbe:
            httpGet: {path: /health_check, port: http, httpHeaders: [{name: Host, value: "$host"}]}
            periodSeconds: 10
            failureThreshold: 60
          resources:
            requests: {cpu: 500m, memory: 3Gi}
            limits: {memory: 8Gi}
      volumes:
        - name: config
          configMap: {name: canvas-config}
---
apiVersion: v1
kind: Service
metadata:
  name: canvas
spec:
  selector: {app: canvas}
  ports:
    - {name: http, port: 80, targetPort: http}
---
apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  name: canvas
  annotations:
    nginx.ingress.kubernetes.io/proxy-body-size: 100m
spec:
  ingressClassName: nginx
  tls:
    - {hosts: ["$host"], secretName: canvas-tls}
  rules:
    - host: $host
      http:
        paths:
          - path: /
            pathType: Prefix
            backend:
              service: {name: canvas, port: {name: http}}
EOF
	k -n "$DEV" rollout status deploy/canvas --timeout=15m
	echo "https://$host  (server-owner@test.edulinq.org / server-owner)"
}

seed() {
	local platform=${1:?the external URL of the platform}
	local accounts=${ACCOUNTS:-$(dirname "$0")/../../e2e/accounts.yaml}
	k -n "$DEV" exec -i deploy/canvas -- bash -c 'cd /work/canvas-source && bundle exec rails runner -' <<EOF
wanted = YAML.safe_load(<<'ACCOUNTS')["canvas"]
$(cat "$accounts")
ACCOUNTS
account = Account.default
people = {}
%w[admins teachers students].each do |kind|
  wanted[kind].each do |p|
    pseudonym = Pseudonym.active.find_by(unique_id: p["login"])
    user = pseudonym&.user || User.create!(name: p["name"])
    user.update!(name: p["name"], short_name: p["name"]) if user.name != p["name"]
    pseudonym ||= user.pseudonyms.create!(unique_id: p["login"], account: account,
      password: p["password"], password_confirmation: p["password"])
    unless pseudonym.valid_arbitrary_credentials?(p["password"])
      pseudonym.update!(password: p["password"], password_confirmation: p["password"])
    end
    user.communication_channels.email.find_by(path: p["login"]) ||
      user.communication_channels.create!(path: p["login"], path_type: "email").confirm!
    people[p["login"]] = user
  end
end
admin = Role.get_built_in_role("AccountAdmin", root_account_id: account.resolved_root_account_id)
wanted["admins"].each do |p|
  account.account_users.find_by(user: people[p["login"]]) || account.account_users.create!(user: people[p["login"]], role: admin)
end
courses = {}
wanted["courses"].each do |c|
  course = Course.find_by(course_code: c["code"]) || account.courses.create!(name: c["name"], course_code: c["code"])
  course.update!(name: c["name"]) if course.name != c["name"]
  course.offer! unless course.available?
  enrolled = { "teachers" => "TeacherEnrollment", "students" => "StudentEnrollment" }.flat_map do |kind, type|
    c[kind].map do |login|
      user = people.fetch(login) { raise "course #{c["code"]} names #{login}, who is not one of the #{kind}" }
      found = course.enrollments.where(type: type, user: user).first ||
        (kind == "teachers" ? course.enroll_teacher(user, enrollment_state: "active") : course.enroll_student(user, enrollment_state: "active"))
      found.accept!(true) unless found.active?
      found.id
    end
  end
  # Who the file no longer names leaves the course.
  course.enrollments.where(type: %w[TeacherEnrollment StudentEnrollment]).where.not(id: enrolled).each(&:destroy)
  root = Folder.root_folders(course).first
  c["files"].each do |path, text|
    *dirs, name = path.split("/")
    folder = dirs.reduce(root) { |parent, dir| parent.active_sub_folders.find_by(name: dir) || parent.sub_folders.create!(name: dir, context: course) }
    next if folder.active_file_attachments.find_by(display_name: name)
    file = Tempfile.new(name)
    file.write(text)
    file.close
    Attachment.create!(context: course, folder: folder, filename: name, display_name: name,
      uploaded_data: Rack::Test::UploadedFile.new(file.path, "text/plain", original_filename: name))
  end
  courses[c["code"]] = course.id
end
key = DeveloperKey.find_by(name: "IDEKube files") || DeveloperKey.create!(name: "IDEKube files", account: account,
  redirect_uris: ["$platform/v1/canvas/oauth/callback"])
key.update!(account: account, workflow_state: "active", redirect_uris: ["$platform/v1/canvas/oauth/callback"],
  require_scopes: true, scopes: %w[url:GET|/api/v1/courses/:course_id/folders url:GET|/api/v1/courses/:course_id/files url:GET|/api/v1/files/:id/public_url])
# Disposable instances share the Canvas issuer, so give their dynamically
# registered developer keys a separate ID range.
if "$DEV".start_with?("idekube-canvas-test-")
  DeveloperKey.connection.execute("SELECT setval(pg_get_serial_sequence('developer_keys', 'id'), #{SecureRandom.random_number(800_000_000) + 100_000_000})")
end
binding = DeveloperKeyAccountBinding.find_or_initialize_by(developer_key: key, account: account)
binding.update!(workflow_state: "on")
puts({ courses: courses, api_client_id: key.global_id.to_s, api_client_secret: key.api_key }.to_json)
EOF
}

down() {
	k -n "$DEV" delete deploy/canvas service/canvas ingress/canvas configmap/canvas-config secret/canvas-tls --ignore-not-found
}

"${1:?up, seed or down}" "${@:2}"
