#!/usr/bin/env bash
# Swarm smoke test with default values: runs deploy/swarm/setup.sh non-interactively against a throwaway external
# PostgreSQL, then checks start page, readiness and the break-glass sign-in through the published port.
# Usage: scripts/swarm-smoke.sh IMAGE_TAG   (the three images must exist locally under that tag)
# Needs a single-node Docker host; only resources named with this run's prefix are removed.
set -euo pipefail
cd "$(dirname "$0")/.."
TAG=${1:?usage: scripts/swarm-smoke.sh IMAGE_TAG}
STACK="turaco-smoke-$$"
NET="${STACK}-db-net" DB="${STACK}-db" PORT=38090
tmp=$(mktemp -d)
state=$(docker info --format '{{.Swarm.LocalNodeState}}')
[[ "$state" == inactive || $(docker node ls -q | wc -l | tr -d ' ') == 1 ]] || { echo 'Smoke needs a single-node swarm; refusing changes.' >&2; exit 1; }
cleanup() {
  local result=$?
  trap - EXIT
  if [[ $result != 0 ]]; then
    docker logs --tail 15 "$DB" 2>&1 || true
    docker stack ps "$STACK" --no-trunc 2>/dev/null || true
    for s in backend worker web migrate; do docker service logs --tail 30 "${STACK}_$s" 2>&1 || true; done
  fi
  docker stack rm "$STACK" >/dev/null 2>&1 || true
  for _ in $(seq 60); do docker network inspect "${STACK}_internal" >/dev/null 2>&1 || break; sleep 2; done
  docker config rm "${STACK}_deployment-lock" >/dev/null 2>&1 || true
  docker rm -f -v "$DB" >/dev/null 2>&1 || true
  for _ in $(seq 30); do docker network rm "$NET" >/dev/null 2>&1 && break; sleep 2; done
  docker secret rm "${STACK}_db_password" >/dev/null 2>&1 || true
  rm -rf "$tmp"
  if [[ "$state" == inactive ]]; then docker swarm leave --force >/dev/null 2>&1 || true; fi
  exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

[[ "$state" != inactive ]] || docker swarm init >/dev/null
db_password=$(openssl rand -hex 24) admin_password=$(openssl rand -hex 16)
docker network create --driver overlay --attachable "$NET" >/dev/null
POSTGRES_PASSWORD="$db_password" docker run -d --name "$DB" --network "$NET" -e POSTGRES_USER=turaco -e POSTGRES_DB=turaco \
  -e POSTGRES_PASSWORD postgres:18.6-alpine >/dev/null
for _ in $(seq 60); do docker exec "$DB" pg_isready -q -h 127.0.0.1 -U turaco -d turaco && break; sleep 2; done
docker exec "$DB" pg_isready -q -h 127.0.0.1 -U turaco -d turaco

cat > "$tmp/extdb.yaml" <<YAML
version: '3.8'
services:
  backend: {networks: {internal: {aliases: [turaco-api]}, extdb: {}}}
  migrate: {networks: [internal, extdb]}
  worker: {networks: [internal, extdb]}
networks:
  extdb: {external: true, name: $NET}
YAML
# The database check stops a wrong password and an encryption the server does not offer, before anything is written.
for case in 'DB_PASSWORD=wrong' "DB_PASSWORD=$db_password"$'\n''DB_SSLMODE=require'; do
  (umask 077; printf 'DB_HOST=%s\n%s\nCHECK_NETWORK=%s\n' "$DB" "$case" "$NET" > "$tmp/answers")
  if deploy/swarm/setup.sh --non-interactive --yes --stack "$STACK" --tag "$TAG" --env-file "$tmp/.env" \
    --answers-file "$tmp/answers" >"$tmp/refused.log" 2>&1 || [[ -e "$tmp/.env" ]]; then
    echo 'FAIL: setup.sh accepted a database it cannot sign in to' >&2; exit 1
  fi
  grep -q 'Anmeldung an der Datenbank fehlgeschlagen' "$tmp/refused.log" || { cat "$tmp/refused.log"; exit 1; }
done
(umask 077; printf 'DB_HOST=%s\nDB_PASSWORD=%s\nADMIN_PASSWORD=%s\nCHECK_NETWORK=%s\nDB_SSLMODE=disable\n' "$DB" "$db_password" "$admin_password" "$NET" > "$tmp/answers")
STACK_EXTRA_FILES="$tmp/extdb.yaml" deploy/swarm/setup.sh --non-interactive --yes --stack "$STACK" --tag "$TAG" \
  --env-file "$tmp/.env" --answers-file "$tmp/answers" | tee "$tmp/setup.log"
if grep -qF "$db_password" "$tmp/setup.log" "$tmp/.env" || grep -qF "$admin_password" "$tmp/setup.log" "$tmp/.env"; then
  echo 'FAIL: a password shows up in the output or the env file' >&2; exit 1
fi
[[ "$(docker service inspect --format '{{.Spec.TaskTemplate.ContainerSpec.Env}}' "${STACK}_backend")" == *DB_SSLMODE=disable* ]] \
  || { echo 'FAIL: DB_SSLMODE did not reach the API' >&2; exit 1; }
base="http://127.0.0.1:$PORT"
page=$(curl -fsS -D "$tmp/headers" "$base/")
grep -qi '^content-type: text/html' "$tmp/headers" && [[ "$page" == *'<div id="root"'* ]] || { echo 'FAIL: start page' >&2; exit 1; }
curl -fsS -o /dev/null "$base/health/ready"
printf '{"login":"admin","password":"%s"}' "$admin_password" > "$tmp/login.json"
curl -fsS -D "$tmp/headers" -o /dev/null -H "Origin: $base" -H 'Content-Type: application/json' --data-binary @"$tmp/login.json" \
  "$base/api/v1/auth/emergency-login"
cookie=$(sed -n 's/^[Ss]et-[Cc]ookie: \([^;]*\).*/\1/p' "$tmp/headers" | tr -d '\r' | paste -sd ';' -)
session=$(curl -fsS -H "Cookie: $cookie" "$base/api/v1/auth/session")
[[ "$session" == *'platform-administrator'* || "$session" == *'access.role'* || "$session" == *'permissions'* ]] || { echo "FAIL: session without rights: $session" >&2; exit 1; }
echo "Smoke OK: setup.sh with default values, start page, readiness and break-glass sign-in on port $PORT."
