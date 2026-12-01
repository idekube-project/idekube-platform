#!/usr/bin/env bash
# Bootstrap ik-data (8201): PostgreSQL 17 (tuned + pg_stat_statements + postgres_exporter),
# Valkey 8 (+ redis_exporter), local OCI registry (:5000), and node_exporter (:9100).

set -euo pipefail
source "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/lib.sh"

log_step "Bootstrapping ik-data (${IP_DATA})"

vm_ssh "${IP_DATA}" bash -s -- \
  "${IP_DATA}" \
  "${DOCKER_MIRROR_HOST}" \
  "${LOADTEST_PG_PASSWORD}" \
  "${LOADTEST_VALKEY_PASSWORD}" <<'REMOTE'
set -euo pipefail
IP_DATA="$1"
DOCKER_MIRROR="$2"
PG_PASS="$3"
VALKEY_PASS="$4"

export DEBIAN_FRONTEND=noninteractive
sudo apt-get update -qq
sudo apt-get install -y -qq docker.io docker-compose-v2 postgresql-client-16 >/dev/null

sudo mkdir -p /etc/docker
sudo tee /etc/docker/daemon.json >/dev/null <<EOF
{
  "registry-mirrors": ["https://${DOCKER_MIRROR}"],
  "insecure-registries": ["${IP_DATA}:5000", "127.0.0.1:5000"],
  "log-driver": "json-file",
  "log-opts": {"max-size": "50m", "max-file": "3"}
}
EOF
sudo systemctl enable --now docker
sudo systemctl restart docker

sudo mkdir -p /opt/idekube-data/pgdata /opt/idekube-data/valkey /opt/idekube-data/registry /opt/idekube-data/initdb
sudo chmod 755 /opt/idekube-data

sudo tee /opt/idekube-data/initdb/01-extensions.sql >/dev/null <<'EOF'
CREATE EXTENSION IF NOT EXISTS pg_stat_statements;
EOF

sudo tee /opt/idekube-data/valkey.conf >/dev/null <<EOF
bind 0.0.0.0
port 6379
protected-mode yes
appendonly yes
dir /data
maxmemory 2gb
maxmemory-policy volatile-lru
requirepass ${VALKEY_PASS}
EOF
sudo chmod 644 /opt/idekube-data/valkey.conf

sudo tee /opt/idekube-data/compose.yaml >/dev/null <<EOF
services:
  postgres:
    image: ${DOCKER_MIRROR}/library/postgres:17-alpine
    container_name: ik-postgres
    restart: unless-stopped
    ports:
      - "5432:5432"
    environment:
      POSTGRES_USER: idekube
      POSTGRES_DB: idekube
      POSTGRES_PASSWORD: "${PG_PASS}"
      PGDATA: /var/lib/postgresql/data/pgdata
    command:
      - postgres
      - -c
      - max_connections=400
      - -c
      - shared_buffers=4GB
      - -c
      - effective_cache_size=10GB
      - -c
      - work_mem=16MB
      - -c
      - maintenance_work_mem=512MB
      - -c
      - wal_buffers=64MB
      - -c
      - max_wal_size=4GB
      - -c
      - checkpoint_completion_target=0.9
      - -c
      - random_page_cost=1.1
      - -c
      - shared_preload_libraries=pg_stat_statements
      - -c
      - pg_stat_statements.track=all
      - -c
      - track_io_timing=on
      - -c
      - log_min_duration_statement=500ms
    volumes:
      - /opt/idekube-data/pgdata:/var/lib/postgresql/data
      - /opt/idekube-data/initdb:/docker-entrypoint-initdb.d:ro
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U idekube -d idekube"]
      interval: 5s
      timeout: 3s
      retries: 20

  postgres_exporter:
    image: ${DOCKER_MIRROR}/prometheuscommunity/postgres-exporter:v0.17.1
    container_name: ik-postgres-exporter
    restart: unless-stopped
    depends_on:
      postgres:
        condition: service_healthy
    ports:
      - "9187:9187"
    environment:
      DATA_SOURCE_URI: "postgres:5432/idekube?sslmode=disable"
      DATA_SOURCE_USER: idekube
      DATA_SOURCE_PASS: "${PG_PASS}"
      PG_EXPORTER_EXTEND_QUERY_PATH: ""

  valkey:
    image: ${DOCKER_MIRROR}/valkey/valkey:8-alpine
    container_name: ik-valkey
    restart: unless-stopped
    ports:
      - "6379:6379"
    command: ["valkey-server", "/etc/valkey/valkey.conf"]
    volumes:
      - /opt/idekube-data/valkey.conf:/etc/valkey/valkey.conf:ro
      - /opt/idekube-data/valkey:/data
    healthcheck:
      test: ["CMD-SHELL", "REDISCLI_AUTH='${VALKEY_PASS}' valkey-cli ping | grep -q PONG"]
      interval: 5s
      timeout: 3s
      retries: 20

  redis_exporter:
    image: ${DOCKER_MIRROR}/oliver006/redis_exporter:v1.70.0
    container_name: ik-redis-exporter
    restart: unless-stopped
    depends_on:
      valkey:
        condition: service_healthy
    ports:
      - "9121:9121"
    environment:
      REDIS_ADDR: "redis://valkey:6379"
      REDIS_PASSWORD: "${VALKEY_PASS}"

  registry:
    image: ${DOCKER_MIRROR}/library/registry:2
    container_name: ik-registry
    restart: unless-stopped
    ports:
      - "5000:5000"
    environment:
      REGISTRY_STORAGE_DELETE_ENABLED: "true"
    volumes:
      - /opt/idekube-data/registry:/var/lib/registry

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

sudo docker compose -f /opt/idekube-data/compose.yaml up -d --wait

echo "Verifying PostgreSQL + pg_stat_statements..."
PGPASSWORD="${PG_PASS}" psql -h 127.0.0.1 -U idekube -d idekube -c "CREATE EXTENSION IF NOT EXISTS pg_stat_statements; SELECT count(*) AS pg_stat_rows FROM pg_stat_statements;"
echo "Verifying Valkey..."
sudo docker exec -e REDISCLI_AUTH="${VALKEY_PASS}" ik-valkey valkey-cli ping
echo "Verifying Registry & Exporters..."
curl -fsS http://127.0.0.1:5000/v2/ >/dev/null
pg_m="$(curl -fsS http://127.0.0.1:9187/metrics)"; grep -q "^pg_up 1" <<<"${pg_m}"
rd_m="$(curl -fsS http://127.0.0.1:9121/metrics)"; grep -q "^redis_up 1" <<<"${rd_m}"
nd_m="$(curl -fsS http://127.0.0.1:9100/metrics)"; grep -q "^node_cpu_seconds_total" <<<"${nd_m}"
echo "ik-data bootstrap complete."
REMOTE
