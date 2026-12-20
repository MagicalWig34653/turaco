# shellcheck shell=bash
# Shared by scripts/backup-db.sh and scripts/restore-db.sh. Source this file, do not execute it.
# Uses the PostgreSQL client tools of a throwaway container; the database is reached with the values of .env.
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENV_FILE="${ENV_FILE:-$ROOT/.env}"
PG_IMAGE="${PG_IMAGE:-postgres:18.6-alpine}"
db_value() { sed -n "s/^$1=//p" "$ENV_FILE" | tail -n 1 | tr -d "\"'\r"; }
db_setup() {
  [ -f "$ENV_FILE" ] || { echo "Env-Datei $ENV_FILE fehlt (zuerst deploy/swarm/setup.sh ausführen)." >&2; exit 1; }
  PGHOST="$(db_value DB_HOST)"; PGPORT="$(db_value DB_PORT)"; PGDATABASE="$(db_value DB_NAME)"; PGUSER="$(db_value DB_USER)"
  export PGHOST PGPORT="${PGPORT:-5432}" PGDATABASE="${PGDATABASE:-turaco}" PGUSER="${PGUSER:-turaco}"
  if [ -z "${PGPASSWORD:-}" ]; then
    [ -t 0 ] || { echo "PGPASSWORD setzen (Passwort des Datenbankbenutzers)." >&2; exit 1; }
    printf 'Passwort von %s@%s (Eingabe wird nicht angezeigt): ' "$PGUSER" "$PGHOST" >&2
    IFS= read -rs PGPASSWORD; echo >&2
  fi
  export PGPASSWORD
}
pg_container() { # extra docker args..., -- command...
  local args=()
  while [ "$1" != -- ]; do args+=("$1"); shift; done; shift
  docker run --rm -i ${DB_NETWORK:+--network "$DB_NETWORK"} -e PGHOST -e PGPORT -e PGDATABASE -e PGUSER -e PGPASSWORD ${args[@]+"${args[@]}"} "$PG_IMAGE" "$@"
}
