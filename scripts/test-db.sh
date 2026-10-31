#!/usr/bin/env bash
# Starts or removes the disposable PostgreSQL container for DB-backed tests. Called by make db-up / db-down.
set -euo pipefail

usage() {
  echo "usage: $0 up <container> <image> <host-port> <ready-timeout-seconds> | down <container>" >&2
  exit 2
}

up() {
  local container=$1 image=$2 port=$3 timeout=$4
  local state current_image
  state=$(docker container inspect -f '{{.State.Status}}' "$container" 2>/dev/null || true)
  if [[ -n "$state" ]]; then
    current_image=$(docker container inspect -f '{{.Config.Image}}' "$container")
    if [[ "$current_image" != "$image" ]]; then
      echo "container $container runs $current_image, not $image; run make db-down first" >&2
      exit 1
    fi
  fi
  case "$state" in
    running) ;;
    "")
      docker run --detach --name "$container" \
        --publish "127.0.0.1:${port}:5432" \
        --env POSTGRES_HOST_AUTH_METHOD=trust \
        "$image" >/dev/null
      ;;
    *) docker start "$container" >/dev/null ;;
  esac
  # TCP readiness: the image's init-time server listens on the Unix socket only, so this waits for the real server.
  local deadline=$((SECONDS + timeout))
  until docker exec "$container" pg_isready --quiet --host 127.0.0.1 --username postgres; do
    if ((SECONDS >= deadline)); then
      echo "PostgreSQL in $container was not ready within ${timeout}s" >&2
      docker logs --tail 50 "$container" >&2
      exit 1
    fi
    sleep 1
  done
}

down() {
  local container=$1
  if docker container inspect "$container" >/dev/null 2>&1; then
    docker rm --force --volumes "$container" >/dev/null
  fi
}

case "${1:-}" in
  up) [[ $# -eq 5 ]] || usage; up "$2" "$3" "$4" "$5" ;;
  down) [[ $# -eq 2 ]] || usage; down "$2" ;;
  *) usage ;;
esac
