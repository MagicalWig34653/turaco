#!/usr/bin/env bash
# Restore into a new, empty database: scripts/restore-db.sh BACKUP_DIRECTORY NEW_DATABASE
# The database must exist and be empty; an existing installation is never overwritten.
set -euo pipefail
. "$(dirname "$0")/db-common.sh"
[ $# -eq 2 ] || { echo "Aufruf: scripts/restore-db.sh BACKUP_VERZEICHNIS NEUE_LEERE_DATENBANK" >&2; exit 64; }
[ -f "$1/turaco.dump" ] || { echo "$1/turaco.dump fehlt." >&2; exit 1; }
db_setup
[ "$2" != "$PGDATABASE" ] || { echo "Ziel ist die produktive Datenbank $2; bitte eine neue, leere Datenbank angeben." >&2; exit 1; }
export PGDATABASE="$2"
tables="$(pg_container -- psql -Atc "select count(*) from information_schema.tables where table_schema not in ('pg_catalog','information_schema')")"
[ "$tables" = 0 ] || { echo "Datenbank $2 ist nicht leer ($tables Tabellen); nichts geändert." >&2; exit 1; }
pg_container -- pg_restore --no-owner --exit-on-error --single-transaction -d "$2" < "$1/turaco.dump"
echo "Wiederhergestellt in $2. Zum Umschalten: deploy/swarm/settings.sh --set DB_NAME=$2, dann anwenden."
