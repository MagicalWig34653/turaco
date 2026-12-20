#!/usr/bin/env bash
# Database backup: scripts/backup-db.sh NEW_DIRECTORY  (PGPASSWORD or hidden prompt; DB_NETWORK for a Docker network).
set -euo pipefail
. "$(dirname "$0")/db-common.sh"
[ $# -eq 1 ] || { echo "Aufruf: scripts/backup-db.sh NEUES_BACKUP_VERZEICHNIS" >&2; exit 64; }
db_setup
umask 077
mkdir "$1" || { echo "Verzeichnis $1 existiert schon; nichts überschrieben." >&2; exit 1; }
pg_container -- pg_dump --format=custom --no-owner > "$1/turaco.dump"
echo "Sicherung: $1/turaco.dump"
