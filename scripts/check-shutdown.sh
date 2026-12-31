#!/usr/bin/env bash
# Checks the graceful shutdown in the container of the Dockerfile: with a request in progress,
# `docker stop` lets it end, refuses new ones, and the container exits with 0 and loses no event.
# It exits with an error if a check fails. It needs Docker, curl and python3.
# With IMAGE=<image> it checks that image and builds nothing.
set -euo pipefail
cd "$(dirname "$0")/.."

id="goblueprint-shutdown-$$-$RANDOM"
work=$(mktemp -d)
network=
built=
# Only what this run created, by the ids Docker gave: a name could be someone else's.
cleanup() {
  local file
  for file in "$work"/*.cid; do
    if [ -s "$file" ]; then docker rm -f -v "$(cat "$file")" >/dev/null 2>&1 || true; fi
  done
  if [ -n "$network" ]; then docker network rm "$network" >/dev/null 2>&1 || true; fi
  if [ -n "$built" ]; then docker rmi "$built" >/dev/null 2>&1 || true; fi
  rm -rf "$work"
}
trap cleanup EXIT

die() {
  echo "FAIL - $1" >&2
  docker logs --tail 30 "$id-app" >&2 2>&1 || true
  exit 1
}

check() {
  local name=$1
  shift
  if "$@"; then echo "ok   - $name"; else die "$name"; fi
}

# Retries a command every quarter of a second, up to a minute.
wait_for() {
  local what=$1
  shift
  for _ in $(seq 240); do
    if "$@" >/dev/null 2>&1; then return; fi
    sleep 0.25
  done
  die "$what did not happen"
}

# The address on this machine of a container port published on a random one.
address() { docker port "$1" "$2" | head -n 1; }

image=${IMAGE:-}
if [ -z "$image" ]; then
  echo "building the image"
  docker build -q -t "$id" . >/dev/null
  image=$id
  built=$id
fi

echo "starting PostgreSQL, the account service and the application"
network=$(docker network create "$id")
docker run -d --cidfile "$work/pg.cid" --name "$id-pg" --network "$id" --network-alias pg \
  -e POSTGRES_PASSWORD=postgres postgres:16-alpine >/dev/null
docker run -d --cidfile "$work/wm.cid" --name "$id-wm" --network "$id" --network-alias wiremock \
  -p 127.0.0.1::8080 wiremock/wiremock:3.9.1 >/dev/null
wiremock="http://$(address "$id-wm" 8080)"
# Over TCP: while it initializes, Postgres only listens on the socket.
wait_for "PostgreSQL ready" docker exec "$id-pg" pg_isready -q -h 127.0.0.1 -U postgres
wait_for "WireMock ready" curl -sf "$wiremock/__admin/mappings"
# An account service that takes 5 s to answer.
curl -sf -o /dev/null "$wiremock/__admin/mappings" -d '{"request":{"method":"POST","url":"/accounts"},
  "response":{"status":200,"headers":{"Content-Type":"application/json"},"body":"{\"id\":\"account-1\"}","fixedDelayMilliseconds":5000}}'

environment=(-e DB_HOST=pg -e DB_NAME=postgres -e DB_USER=postgres -e DB_PASSWORD=postgres -e DB_SSLMODE=disable
  -e ACCOUNT_URL=http://wiremock:8080 -e ACCOUNT_TIMEOUT=15s -e NOTIFICATION_URL=http://localhost:1)
docker run --cidfile "$work/migrate.cid" --name "$id-migrate" --network "$id" "${environment[@]}" "$image" migrate ||
  die "the migrations were not applied"
docker run -d --cidfile "$work/app.cid" --name "$id-app" --network "$id" -p 127.0.0.1::8080 \
  "${environment[@]}" "$image" >/dev/null
app="http://$(address "$id-app" 8080)"
wait_for "the application ready" curl -sf "$app/health/ready"

user=$(curl -sf -H 'Content-Type: application/json' -d '{"name":"Stop","email":"stop@test.com","age":30}' "$app/users" |
  python3 -I -c 'import json, sys; print(json.load(sys.stdin)["id"])')

curl -s -o "$work/body" -w '%{http_code}' --max-time 30 -X POST "$app/users/$user/account" >"$work/status" &
in_progress=$!
called() { curl -sf "$wiremock/__admin/requests" | grep -q '"url" : "/accounts"'; }
wait_for "the call to the account service" called

started=$(date +%s)
docker stop -t 30 "$id-app" >/dev/null &
stopping=$!
refused() { ! curl -s -o /dev/null --max-time 2 "$app/health/live"; }
wait_for "the end of the new connections" refused
check "a new request is refused while the one in progress goes on" kill -0 "$in_progress"
wait "$in_progress" || die "the request in progress got no answer"
answered=$(cat "$work/status")
check "the request in progress ends with 200 (got $answered)" [ "$answered" = 200 ]
linked() {
  python3 -I -c 'import json, sys
body = json.load(open(sys.argv[1]))
sys.exit(not (body["id"] == sys.argv[2] and body["account_id"] == "account-1"))' "$work/body" "$user"
}
check "it answers with the account linked to the user" linked
wait "$stopping"
took=$(($(date +%s) - started))
check "the container stops in less than 26 s (took ${took} s)" [ "$took" -lt 26 ]
code=$(docker inspect -f '{{.State.ExitCode}}' "$id-app")
check "the exit code is 0 (got $code)" [ "$code" = 0 ]

docker logs "$id-app" >"$work/app.log" 2>&1 || die "docker logs failed"
# grep exits with 1 when nothing matches, and with more when it could not search.
errors=$(grep -E '"level":"(error|fatal)"|^panic' "$work/app.log") || [ $? -eq 1 ] || die "the log was not searched"
check "no errors in the log${errors:+: $errors}" [ -z "$errors" ]
# The two events of the user: delivered, or waiting for another attempt.
rows=$(docker exec "$id-pg" psql -qtA -U postgres -c "SELECT count(*) FROM outbox
  WHERE status = 'SENT' OR (status = 'PENDING' AND attempts < 10 AND next_attempt_at <= now() + interval '5 minutes')")
check "no event was lost (got $rows of 2)" [ "$rows" = 2 ]
