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
# seed creates a course with a teacher, a student and files, and a developer key
# for the REST API whose redirect goes to the platform; it prints what it made.
set -euo pipefail

CONTEXT=${CONTEXT:-idekube}
NAMESPACE=${NAMESPACE:-idekube}
DEV=idekube-dev
IMAGE=ghcr.io/edulinq/lms-docker-canvas-base:latest
CACHE=docker.io/valkey/valkey:8-alpine
k() { kubectl --context "$CONTEXT" "$@"; }

up() {
	: "${WS_DOMAIN:?the domain of the workspaces, e.g. ws.example.org}" "${SECRET:?the TLS secret of that domain}"
	local host=canvas.$WS_DOMAIN work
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
	k -n "$DEV" exec -i deploy/canvas -- bash -c 'cd /work/canvas-source && bundle exec rails runner -' <<EOF
account = Account.default
person = lambda do |login, name|
  user = Pseudonym.active.find_by(unique_id: login)&.user || User.create!(name: name)
  user.pseudonyms.first || user.pseudonyms.create!(unique_id: login, password: "#{login}-pw1", password_confirmation: "#{login}-pw1", account: account)
  user.communication_channels.email.first || user.communication_channels.create!(path: login, path_type: "email").confirm!
  user
end
teacher = person.call("teacher@example.test", "Tess Teacher")
student = person.call("student@example.test", "Stu Student")
course = Course.find_by(course_code: "INTRO-101") || account.courses.create!(name: "Introduction to Programming", course_code: "INTRO-101")
course.offer! unless course.available?
course.enroll_teacher(teacher, enrollment_state: "active") unless course.teachers.include?(teacher)
course.enroll_student(student, enrollment_state: "active") unless course.students.include?(student)
root = Folder.root_folders(course).first
labs = root.sub_folders.find_by(name: "labs") || root.sub_folders.create!(name: "labs", context: course)
{ "README.md" => [root, "# Introduction to Programming\n"], "lab1.py" => [labs, "print('hello from lab 1')\n"] }.each do |name, (folder, text)|
  next if folder.active_file_attachments.find_by(display_name: name)
  file = Tempfile.new(name)
  file.write(text)
  file.close
  Attachment.create!(context: course, folder: folder, filename: name, display_name: name,
    uploaded_data: Rack::Test::UploadedFile.new(file.path, "text/plain", original_filename: name))
end
key = DeveloperKey.find_by(name: "IDEKube files") || DeveloperKey.create!(name: "IDEKube files", account: account,
  redirect_uris: ["$platform/v1/canvas/oauth/callback"], require_scopes: false)
key.update!(account: account, workflow_state: "active", redirect_uris: ["$platform/v1/canvas/oauth/callback"])
binding = DeveloperKeyAccountBinding.find_or_initialize_by(developer_key: key, account: account)
binding.update!(workflow_state: "on")
puts({ course: course.id, teacher: "teacher@example.test", teacher_password: "teacher@example.test-pw1",
  student: "student@example.test", student_password: "student@example.test-pw1",
  api_client_id: key.global_id.to_s, api_client_secret: key.api_key }.to_json)
EOF
}

down() {
	k -n "$DEV" delete deploy/canvas service/canvas ingress/canvas configmap/canvas-config secret/canvas-tls --ignore-not-found
}

"${1:?up, seed or down}" "${@:2}"
