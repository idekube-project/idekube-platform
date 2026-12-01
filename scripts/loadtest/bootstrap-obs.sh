#!/usr/bin/env bash
# Bootstrap ik-obs (8204): Full 5-pillar observability stack isolated off-SUT:
# Prometheus v3 (exemplars), Grafana (pre-provisioned), OTel Collector (tail sampling),
# Tempo, Loki, Alloy, and node_exporter.

set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

log_step "Bootstrapping ik-obs (${IP_OBS})"

vm_ssh "${IP_OBS}" bash -s -- \
  "${IP_DATA}" \
  "${IP_CP}" \
  "${IP_WORKER}" \
  "${IP_OBS}" \
  "${IP_LOADGEN}" \
  "${DOCKER_MIRROR_HOST}" \
  "${QUAY_MIRROR_HOST}" \
  "${LOADTEST_GRAFANA_PASSWORD}" <<'REMOTE'
set -euo pipefail
IP_DATA="$1"; IP_CP="$2"; IP_WORKER="$3"; IP_OBS="$4"; IP_LOADGEN="$5"
DOCKER_MIRROR="$6"; QUAY_MIRROR="$7"; GRAFANA_PASS="$8"

export DEBIAN_FRONTEND=noninteractive
sudo apt-get update -qq
sudo apt-get install -y -qq docker.io docker-compose-v2 >/dev/null

sudo mkdir -p /etc/docker
sudo tee /etc/docker/daemon.json >/dev/null <<EOF
{
  "registry-mirrors": ["https://${DOCKER_MIRROR}"],
  "log-driver": "json-file",
  "log-opts": {"max-size": "50m", "max-file": "3"}
}
EOF
sudo systemctl enable --now docker
sudo systemctl restart docker

sudo mkdir -p \
  /opt/idekube-obs/prometheus/targets \
  /opt/idekube-obs/prometheus/rules \
  /opt/idekube-obs/prometheus/data \
  /opt/idekube-obs/grafana/provisioning/datasources \
  /opt/idekube-obs/grafana/data \
  /opt/idekube-obs/otel \
  /opt/idekube-obs/tempo/data \
  /opt/idekube-obs/loki/data \
  /opt/idekube-obs/alloy

sudo chmod 777 /opt/idekube-obs/prometheus/data /opt/idekube-obs/grafana/data /opt/idekube-obs/tempo/data /opt/idekube-obs/loki/data

# Empty file_sd targets populated once idekube-platform & idekube-worker are deployed.
for f in idekube-apiserver.json idekube-agent.json idekube-envoy.json worker-kube-apiserver.json; do
  if [[ ! -f "/opt/idekube-obs/prometheus/targets/${f}" ]]; then
    echo '[]' | sudo tee "/opt/idekube-obs/prometheus/targets/${f}" >/dev/null
  fi
done
if [[ ! -f /opt/idekube-obs/prometheus/targets/worker-k8s.token ]]; then
  sudo touch /opt/idekube-obs/prometheus/targets/worker-k8s.token
  sudo chmod 644 /opt/idekube-obs/prometheus/targets/worker-k8s.token
fi

sudo tee /opt/idekube-obs/prometheus/rules/meta-observability.yml >/dev/null <<'EOF'
groups:
  - name: idekube-meta-observability
    rules:
      - alert: TargetScrapeSlow
        expr: scrape_duration_seconds > 5
        for: 1m
        labels:
          severity: warning
        annotations:
          summary: "Prometheus target {{ $labels.job }}/{{ $labels.instance }} scrape duration > 5s"
      - alert: TargetSeriesBudgetExceeded
        expr: scrape_samples_scraped{job=~"idekube-.*"} > 10000
        for: 1m
        labels:
          severity: critical
        annotations:
          summary: "IDEKube target {{ $labels.job }}/{{ $labels.instance }} exceeded 10k active series budget"
      - alert: ReplicaScrapeDown
        expr: up{job=~"idekube-.*"} == 0
        for: 1m
        labels:
          severity: critical
        annotations:
          summary: "IDEKube target {{ $labels.job }}/{{ $labels.instance }} is down / missed scrape"
EOF

sudo tee /opt/idekube-obs/prometheus/prometheus.yml >/dev/null <<EOF
global:
  scrape_interval: 15s
  evaluation_interval: 15s

rule_files:
  - /etc/prometheus/rules/*.yml

scrape_configs:
  - job_name: prometheus
    static_configs:
      - targets: ['127.0.0.1:9090']

  - job_name: node_exporter
    static_configs:
      - targets: ['${IP_DATA}:9100']
        labels: {host: ik-data}
      - targets: ['${IP_CP}:9100']
        labels: {host: ik-cp}
      - targets: ['${IP_WORKER}:9100']
        labels: {host: ik-worker-kwok}
      - targets: ['${IP_OBS}:9100']
        labels: {host: ik-obs}
      - targets: ['${IP_LOADGEN}:9100']
        labels: {host: ik-loadgen}

  - job_name: postgres_exporter
    static_configs:
      - targets: ['${IP_DATA}:9187']

  - job_name: redis_exporter
    static_configs:
      - targets: ['${IP_DATA}:9121']

  - job_name: kwok_sim_responder
    static_configs:
      - targets: ['${IP_WORKER}:19090']

  - job_name: worker_etcd
    static_configs:
      - targets: ['${IP_WORKER}:2381']

  - job_name: otel_collector
    static_configs:
      - targets: ['otel-collector:8888']

  - job_name: tempo
    static_configs:
      - targets: ['tempo:3200']

  - job_name: loki
    static_configs:
      - targets: ['loki:3100']

  - job_name: idekube-apiserver
    scrape_protocols: [OpenMetricsText1.0.0, OpenMetricsText0.0.1, PrometheusText0.0.4]
    file_sd_configs:
      - files: ['/etc/prometheus/targets/idekube-apiserver.json']
        refresh_interval: 10s

  - job_name: idekube-agent
    scrape_protocols: [OpenMetricsText1.0.0, OpenMetricsText0.0.1, PrometheusText0.0.4]
    file_sd_configs:
      - files: ['/etc/prometheus/targets/idekube-agent.json']
        refresh_interval: 10s

  - job_name: idekube-envoy
    params:
      filter: ['^(server\.|http\.gateway\.|cluster\.agent\.)']
    file_sd_configs:
      - files: ['/etc/prometheus/targets/idekube-envoy.json']
        refresh_interval: 10s
    metric_relabel_configs:
      - source_labels: [envoy_cluster_name]
        regex: '(ws|side)-.+'
        action: drop

  - job_name: worker-kube-apiserver
    scheme: https
    tls_config:
      insecure_skip_verify: true
    authorization:
      credentials_file: /etc/prometheus/targets/worker-k8s.token
    file_sd_configs:
      - files: ['/etc/prometheus/targets/worker-kube-apiserver.json']
        refresh_interval: 15s
EOF

sudo tee /opt/idekube-obs/otel/config.yaml >/dev/null <<'EOF'
receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 0.0.0.0:4317
      http:
        endpoint: 0.0.0.0:4318

processors:
  memory_limiter:
    check_interval: 1s
    limit_mib: 1536
    spike_limit_mib: 512
  tail_sampling:
    decision_wait: 5s
    num_traces: 100000
    expected_new_traces_per_sec: 2000
    policies:
      - name: errors-policy
        type: status_code
        status_code:
          status_codes: [ERROR]
      - name: slow-traces-policy
        type: latency
        latency:
          threshold_ms: 500
      - name: baseline-sample
        type: probabilistic
        probabilistic:
          sampling_percentage: 1
  batch:
    timeout: 2s
    send_batch_size: 2048

exporters:
  otlp/tempo:
    endpoint: tempo:4317
    tls:
      insecure: true

service:
  telemetry:
    metrics:
      address: 0.0.0.0:8888
  pipelines:
    traces:
      receivers: [otlp]
      processors: [memory_limiter, tail_sampling, batch]
      exporters: [otlp/tempo]
EOF

sudo tee /opt/idekube-obs/tempo/tempo.yaml >/dev/null <<'EOF'
stream_over_http_enabled: true
server:
  http_listen_port: 3200
  grpc_listen_port: 9095

distributor:
  receivers:
    otlp:
      protocols:
        grpc:
          endpoint: "0.0.0.0:4317"

ingester:
  max_block_duration: 5m

compactor:
  compaction:
    block_retention: 24h

storage:
  trace:
    backend: local
    wal:
      path: /var/tempo/wal
    local:
      path: /var/tempo/blocks
EOF

sudo tee /opt/idekube-obs/loki/loki.yaml >/dev/null <<'EOF'
auth_enabled: false
server:
  http_listen_port: 3100
common:
  instance_addr: 127.0.0.1
  path_prefix: /var/loki
  storage:
    filesystem:
      chunks_directory: /var/loki/chunks
      rules_directory: /var/loki/rules
  replication_factor: 1
  ring:
    kvstore:
      store: inmemory
schema_config:
  configs:
    - from: 2024-01-01
      store: tsdb
      object_store: filesystem
      schema: v13
      index:
        prefix: index_
        period: 24h
limits_config:
  allow_structured_metadata: true
  ingestion_rate_mb: 32
  ingestion_burst_size_mb: 64
  max_streams_per_user: 50000
EOF

sudo tee /opt/idekube-obs/alloy/config.alloy >/dev/null <<'EOF'
loki.write "local" {
  endpoint {
    url = "http://loki:3100/loki/api/v1/push"
  }
}

loki.source.api "ingest" {
  http {
    listen_address = "0.0.0.0"
    listen_port    = 3500
  }
  forward_to = [loki.write.local.receiver]
}
EOF

sudo tee /opt/idekube-obs/grafana/provisioning/datasources/datasources.yaml >/dev/null <<'EOF'
apiVersion: 1
datasources:
  - name: Prometheus
    uid: prometheus
    type: prometheus
    access: proxy
    url: http://prometheus:9090
    isDefault: true
    jsonData:
      httpMethod: POST
      exemplarTraceIdDestinations:
        - name: trace_id
          datasourceUid: tempo
  - name: Tempo
    uid: tempo
    type: tempo
    access: proxy
    url: http://tempo:3200
    jsonData:
      tracesToLogsV2:
        datasourceUid: loki
  - name: Loki
    uid: loki
    type: loki
    access: proxy
    url: http://loki:3100
    jsonData:
      derivedFields:
        - name: TraceID
          matcherRegex: '"trace_id":"([a-f0-9]+)"'
          datasourceUid: tempo
          url: "$${__value.raw}"
EOF

sudo tee /opt/idekube-obs/compose.yaml >/dev/null <<EOF
services:
  prometheus:
    image: ${QUAY_MIRROR}/prometheus/prometheus:v3.1.0
    container_name: ik-prometheus
    restart: unless-stopped
    ports:
      - "9090:9090"
    command:
      - --config.file=/etc/prometheus/prometheus.yml
      - --storage.tsdb.path=/prometheus
      - --storage.tsdb.retention.time=7d
      - --enable-feature=exemplar-storage
      - --web.enable-admin-api
      - --web.enable-lifecycle
      - --web.enable-remote-write-receiver
    volumes:
      - /opt/idekube-obs/prometheus/prometheus.yml:/etc/prometheus/prometheus.yml:ro
      - /opt/idekube-obs/prometheus/targets:/etc/prometheus/targets:ro
      - /opt/idekube-obs/prometheus/rules:/etc/prometheus/rules:ro
      - /opt/idekube-obs/prometheus/data:/prometheus

  tempo:
    image: ${DOCKER_MIRROR}/grafana/tempo:2.7.2
    container_name: ik-tempo
    restart: unless-stopped
    ports:
      - "3200:3200"
    command: ["-config.file=/etc/tempo/tempo.yaml"]
    volumes:
      - /opt/idekube-obs/tempo/tempo.yaml:/etc/tempo/tempo.yaml:ro
      - /opt/idekube-obs/tempo/data:/var/tempo

  otel-collector:
    image: ${DOCKER_MIRROR}/otel/opentelemetry-collector-contrib:0.120.0
    container_name: ik-otel-collector
    restart: unless-stopped
    depends_on:
      - tempo
    ports:
      - "4317:4317"
      - "4318:4318"
      - "8888:8888"
    command: ["--config=/etc/otel/config.yaml"]
    volumes:
      - /opt/idekube-obs/otel/config.yaml:/etc/otel/config.yaml:ro

  loki:
    image: ${DOCKER_MIRROR}/grafana/loki:3.4.2
    container_name: ik-loki
    restart: unless-stopped
    ports:
      - "3100:3100"
    command: ["-config.file=/etc/loki/loki.yaml"]
    volumes:
      - /opt/idekube-obs/loki/loki.yaml:/etc/loki/loki.yaml:ro
      - /opt/idekube-obs/loki/data:/var/loki

  alloy:
    image: ${DOCKER_MIRROR}/grafana/alloy:v1.7.5
    container_name: ik-alloy
    restart: unless-stopped
    depends_on:
      - loki
    ports:
      - "12345:12345"
      - "3500:3500"
    command: ["run", "--server.http.listen-addr=0.0.0.0:12345", "/etc/alloy/config.alloy"]
    volumes:
      - /opt/idekube-obs/alloy/config.alloy:/etc/alloy/config.alloy:ro

  grafana:
    image: ${DOCKER_MIRROR}/grafana/grafana:11.5.2
    container_name: ik-grafana
    restart: unless-stopped
    ports:
      - "3000:3000"
    environment:
      GF_SECURITY_ADMIN_USER: admin
      GF_SECURITY_ADMIN_PASSWORD: "${GRAFANA_PASS}"
      GF_USERS_ALLOW_SIGN_UP: "false"
    volumes:
      - /opt/idekube-obs/grafana/provisioning:/etc/grafana/provisioning:ro
      - /opt/idekube-obs/grafana/data:/var/lib/grafana

  node_exporter:
    image: ${DOCKER_MIRROR}/prom/node-exporter:v1.9.1
    container_name: ik-node-exporter
    restart: unless-stopped
    network_mode: host
    pid: host
    command:
      - --path.rootfs=/host
      - --collector.filesystem.mount-points-exclude=^/(sys|proc|dev|host|etc)($$|/)
    volumes:
      - /:/host:ro,rslave
EOF

sudo docker compose -f /opt/idekube-obs/compose.yaml up -d

echo "Waiting for Prometheus, Grafana, Tempo, Loki, OTel Collector, Alloy..."
for url in \
  http://127.0.0.1:9090/-/ready \
  http://127.0.0.1:3000/api/health \
  http://127.0.0.1:3200/ready \
  http://127.0.0.1:3100/ready \
  http://127.0.0.1:8888/metrics \
  http://127.0.0.1:12345/-/ready; do
  ok=0
  for i in $(seq 1 45); do
    if curl -fsS "${url}" >/dev/null 2>&1; then ok=1; break; fi
    sleep 2
  done
  if (( ok == 0 )); then
    echo "error: timed out waiting for ${url}" >&2
    exit 1
  fi
  echo "  READY: ${url}"
done

echo "ik-obs bootstrap complete."
REMOTE
