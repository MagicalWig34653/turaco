#!/usr/bin/env bash
# Run from a manager. A Swarm config provides a cross-host deployment mutex.
set -euo pipefail
cd "$(dirname "$0")/../deploy/swarm"
STACK=${STACK:-turaco}
[[ "$STACK" =~ ^[a-z][a-z0-9-]*$ ]] || exit 2
# shellcheck source=../deploy/swarm/lock.sh
. ./lock.sh
lock=$(lock_name)
# deploy/swarm/update.sh takes the lock before it writes the tag and hands it over with TURACO_DEPLOY_LOCK_TOKEN.
if [[ -n "${TURACO_DEPLOY_LOCK_TOKEN:-}" ]]; then
  if ! lock_read || [[ "$LOCK_SEEN_TOKEN" != "$TURACO_DEPLOY_LOCK_TOKEN" ]]; then
    echo "Deploy-Sperre $lock gehört nicht diesem Lauf (Übergabe von update.sh fehlgeschlagen); nichts geändert." >&2
    exit 2
  fi
elif ! lock_acquire swarm-deploy.sh "${TURACO_IMAGE_TAG:-edge}"; then
  if lock_read; then lock_report >&2; else echo "Deploy-Sperre $lock konnte nicht angelegt werden: $LOCK_ERR" >&2; fi
  exit 1
fi
migration_running=0
# German explanation of a failed migration: what happened, the last log lines, and the next step.
migration_failed_report() { # TASK-ID
  local task="$1" lines
  lines=$(docker service logs --tail 60 --no-task-ids "${STACK}_migrate" 2>&1 | grep -iE 'denied|access|error|fatal|refused|unknown|timed out|connect' | tail -n 3 || true)
  {
    echo "Die Datenbank-Migration ist fehlgeschlagen (Task $task). Es wurde nichts ausgerollt, die laufende Version bleibt unverändert."
    [[ -z "$lines" ]] || { echo "Letzte Zeilen der Migration:"; printf '%s\n' "$lines" | sed 's/^/  /'; }
    echo "Meist stimmt der Datenbank-Zugang nicht (Passwort, Host, Benutzerrechte) oder die Datenbank ist nicht erreichbar."
    echo "Nächster Schritt: Passwort im Datenbankserver und im Secret auf denselben Wert bringen (ALTER USER ... PASSWORD ...;"
    echo "deploy/swarm/settings.sh --secret DB_PASSWORD legt das Secret neu an), dann deploy/swarm/update.sh erneut starten."
  } >&2
}
work_dir=$(mktemp -d "${TMPDIR:-/tmp}/${STACK}-deploy.XXXXXX")
cleanup() {
  rm -rf "$work_dir"
  if [[ $migration_running == 1 ]]; then
    echo "Migration state uncertain; deployment lock retained: $lock. Inspect task before manually removing lock." >&2
  else
    docker config rm "$lock" >/dev/null
  fi
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
# The migration runs with the worker image (it carries turaco-migrate). MIGRATE_IMAGE overrides it (smoke test),
# extra stack files are passed as space separated STACK_EXTRA_FILES.
image=${MIGRATE_IMAGE:-ghcr.io/magicalwig34653/turaco/turaco-worker:${TURACO_IMAGE_TAG:-edge}}
compose_args=(-c stack.yaml)
if [[ -n "${LDAP_URL:-}" ]]; then compose_args+=(-c stack.ldap.yaml); fi
if [[ -n "${SMTP_HOST:-}" ]]; then compose_args+=(-c stack.mail.yaml); fi
if [[ -n "${SMTP_HOST:-}" && -n "${SMTP_USERNAME:-}" ]]; then compose_args+=(-c stack.mail-auth.yaml); fi
# Optional placement (PLACEMENT_CONSTRAINTS, PLACEMENT_PREFERENCES, EXCLUDE_LABEL): see placement.sh.
# shellcheck source=../deploy/swarm/placement.sh
. ./placement.sh
rc=0; placement_prepare "$work_dir/placement.yaml" || rc=$?
case $rc in 0) compose_args+=(-c "$work_dir/placement.yaml") ;; 1) ;; *) exit 2 ;; esac
for f in ${STACK_EXTRA_FILES:-}; do compose_args+=(-c "$f"); done
# Docker's own progress lines are English and say nothing new here; errors stay visible on stderr. Docker before 26 has
# no --detach for stacks.
detach=()
! docker stack deploy --help 2>/dev/null | grep -q -- --detach || detach=(--detach=true)
deploy_stack() { docker stack deploy ${detach[@]+"${detach[@]}"} --resolve-image never --prune "${compose_args[@]}" "$STACK" >/dev/null; }
# First installation, or a removed/outdated migration service: create it without starting the application.
if ! docker service inspect "${STACK}_backend" >/dev/null 2>&1; then
  API_REPLICAS=0 WORKER_REPLICAS=0 WEB_REPLICAS=0 deploy_stack
else
  secret=${DB_PASSWORD_SECRET:-turaco_db_password}
  carried=" $(docker service inspect --format '{{range .Spec.TaskTemplate.ContainerSpec.Secrets}}{{.SecretName}} {{end}}' "${STACK}_migrate" 2>/dev/null || true)"
  # After a password rotation the migration must log in with the new secret before the stack is deployed.
  if [[ "$carried" != *" $secret "* ]]; then
    old=$(docker service inspect --format '{{range .Spec.TaskTemplate.ContainerSpec.Secrets}}{{.SecretName}} {{end}}' "${STACK}_migrate" 2>/dev/null || true)
    args=()
    for name in $old; do args+=(--secret-rm "$name"); done
    docker service update --detach ${args[@]+"${args[@]}"} --secret-add "source=$secret,target=db_password" "${STACK}_migrate" >/dev/null
  fi
fi
old_tasks=$(docker service ps --no-trunc --format '{{.ID}}' "${STACK}_migrate")
docker service scale "${STACK}_migrate=0" >/dev/null
migration_running=1
docker service update --detach --image "$image" --force --replicas 1 "${STACK}_migrate" >/dev/null
for ((i=0; i<120; i++)); do
  task=''
  while IFS= read -r candidate; do
    if ! grep -Fxq "$candidate" <<< "$old_tasks"; then task=$candidate; break; fi
  done < <(docker service ps --no-trunc --format '{{.ID}}' "${STACK}_migrate")
  if [[ -z "$task" ]]; then sleep 2; continue; fi
  state=$(docker inspect --format '{{.Status.State}}' "$task")
  case "$state" in
    complete) migration_running=0; break ;;
    failed|rejected) migration_running=0; migration_failed_report "$task"; exit 1 ;;
  esac
  sleep 2
done
[[ $i -lt 120 ]] || { echo 'Die Migration wurde nach 4 Minuten nicht fertig. Prüfen: docker service ps --no-trunc '"${STACK}_migrate"'; danach deploy/swarm/update.sh erneut starten.' >&2; exit 1; }
deploy_stack
echo "Datenbank ist auf dem neuen Stand; das Ausrollen läuft."
