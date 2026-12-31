#!/usr/bin/env bash
# Runs a command with a temporary Postgres in TEST_POSTGRES_DSN:
#
#   scripts/test-db.sh go test -race ./...
#
# It creates its own container, on a free port, and removes only that one.
set -euo pipefail

pg="goblueprint-test-pg-$$"
trap 'docker rm -f "$pg" >/dev/null 2>&1 || true' EXIT
docker run -d --rm --name "$pg" --tmpfs /var/lib/postgresql/data \
  -e POSTGRES_PASSWORD=postgres -p 127.0.0.1::5432 postgres:16-alpine \
  -c fsync=off -c max_connections=300 >/dev/null
for i in $(seq 121); do
  # Over TCP: while it initializes, Postgres only listens on the socket.
  if docker exec "$pg" pg_isready -h 127.0.0.1 -q 2>/dev/null; then break; fi
  if [ "$i" = 121 ]; then
    echo "Postgres did not start" >&2
    exit 1
  fi
  sleep 0.25
done
TEST_POSTGRES_DSN="postgres://postgres:postgres@$(docker port "$pg" 5432/tcp | head -n 1)/postgres?sslmode=disable"
export TEST_POSTGRES_DSN
"$@"
