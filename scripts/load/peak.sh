#!/usr/bin/env bash
# Runs peak.js against the service in a container of 1 CPU and 1 GB, with 20 connections.
# See README.md. It needs Docker and Go.
set -euo pipefail
cd "$(dirname "$0")/../.."

work=$(mktemp -d)
# Names of this run only: the cleanup must never reach the containers of another one.
run="goblueprint-load-$(basename "$work" | tr -cd 'A-Za-z0-9' | tr '[:upper:]' '[:lower:]')-$RANDOM"
cleanup() {
  docker rm -f -v "$run-k6" "$run-app" "$run-pg" >/dev/null 2>&1 || true
  docker network rm "$run" >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

arch=$(docker version -f '{{.Server.Arch}}')
CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -o "$work/service" ./scripts/load/server
base=$(sed -n 's/^FROM \([^ ]*\)$/\1/p' Dockerfile) # the same as the image

docker network create "$run" >/dev/null
docker run -d --name "$run-pg" --network "$run" --network-alias pg -e POSTGRES_PASSWORD=postgres postgres:16-alpine >/dev/null
from_network() { docker exec "$run-pg" wget -q -O - "$@"; }
retry() {
  for _ in $(seq 120); do
    if "$@" >/dev/null 2>&1; then return; fi
    sleep 0.5
  done
  echo "it did not start: $*" >&2
  docker logs --tail 20 "$run-app" >&2 || true
  exit 1
}
retry docker exec "$run-pg" pg_isready -q -h 127.0.0.1 -U postgres

docker run -d --name "$run-app" --network "$run" --network-alias app --cpus 1 --memory 1g -v "$work/service":/service:ro \
  -e ENVIRONMENT=load -e DB_HOST=pg -e DB_NAME=postgres -e DB_USER=postgres -e DB_PASSWORD=postgres -e DB_SSLMODE=disable \
  -e DB_MIGRATE_AT_START=true -e DB_MAX_POOL_SIZE="${DB_MAX_POOL_SIZE:-20}" -e JOBS_ENABLED=false \
  --entrypoint /service "$base" >/dev/null
retry from_network http://app:8080/health/ready

id=$(from_network --header 'Content-Type: application/json' \
  --post-data '{"name":"Load","email":"load@test.com","age":30}' http://app:8080/users | sed -E 's/.*"id":"([^"]+)".*/\1/')

failed=0
measure() {
  echo "== $1"
  # In the network of Docker: through a published port, the proxy of the computer resets some of
  # the connections that open at once, and they would count as errors of the service.
  docker run --rm -i --name "$run-k6" --network "$run" -v "$PWD/scripts/load":/load:ro grafana/k6 \
    run -q -e URL="http://app:8080$2" /load/peak.js || failed=1
  echo "memory: $(docker stats --no-stream --format '{{.MemUsage}}' "$run-app")"
}
measure "GET /users/{id}" "/users/$id"
measure "50 ms query" "/load/slow"
echo "errors in the log: $(docker logs "$run-app" 2>&1 | grep -c '"level":"\(error\|fatal\)"' || true)"
exit "$failed"
