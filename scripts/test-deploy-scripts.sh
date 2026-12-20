#!/usr/bin/env bash
# Tests of the operations scripts that need no Docker daemon. Usage: scripts/test-deploy-scripts.sh
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
fail=0
check() { # NAME command...
  local name="$1"; shift
  if "$@" >"$tmp/out" 2>&1; then echo "ok   $name"; else echo "FAIL $name"; sed 's/^/     /' "$tmp/out" | tail -n 15; fail=1; fi
}

# The image name must be read even when stack.yaml has many image lines (no SIGPIPE under pipefail).
image_base_survives_long_stack() {
  mkdir -p "$tmp/long"
  awk 'BEGIN { for (i = 0; i < 20000; i++) print "    image: ghcr.io/o/r/turaco-api:x" }' > "$tmp/long/stack.yaml"
  local out
  out=$(SCRIPT_DIR="$tmp/long" bash -c 'set -euo pipefail; . deploy/swarm/lib.sh; stack_image_base') || { echo "exit $?"; return 1; }
  [ "$out" = ghcr.io/o/r/turaco-api ]
}
check "image name from a long stack file" image_base_survives_long_stack

workflow_lists_match() {
  local wf=.github/workflows/deploy-branch.yml f p ok=0 files
  files=$(awk '/^ *files="/ { on = 1 } on { print } on && /"$/ && !/files="[^"]*$/ { exit }' "$wf" | sed 's/.*files="//; s/"$//')
  [ -n "$files" ] || return 1
  for f in $files; do
    [ -f "$f" ] || { echo "listed but missing: $f"; ok=1; }
    case "$f" in deploy/swarm/*) p='deploy/swarm/**' ;; *) p="$f" ;; esac
    grep -qF -- "- '$p'" "$wf" || { echo "not in paths: $f"; ok=1; }
  done
  for f in deploy/swarm/*; do
    case " $(echo $files) " in *" $f "*) ;; *) echo "not copied to the deploy branch: $f"; ok=1 ;; esac
  done
  return $ok
}
check "deploy branch gets every operations file" workflow_lists_match

answers() { printf 'DB_HOST=db.lan\nDB_PASSWORD=db-secret-value\nADMIN_PASSWORD=%s\nPUBLIC_BASE_URL=https://t.example.org\n' "$1" > "$tmp/answers"; }
setup_writes_env() {
  answers break-glass-password-1
  printf 'CUSTOM_LINE=kept\nDB_HOST=old.lan\n' > "$tmp/env"
  deploy/swarm/setup.sh --dry-run --non-interactive --answers-file "$tmp/answers" --env-file "$tmp/env" > "$tmp/setup.log"
  local written; written=$(sed -n 's/^Env-Datei geschrieben: \(.*\) (Modus 600)$/\1/p' "$tmp/setup.log")
  [ -n "$written" ] && [ "$written" != "$tmp/env" ] || return 1
  grep -qx 'DB_HOST=db.lan' "$written" && grep -qx 'CUSTOM_LINE=kept' "$written" && grep -qx 'AUTH_EMERGENCY_LOGIN_ENABLED=true' "$written" \
    && ! grep -qE 'db-secret-value|break-glass-password-1' "$written" "$tmp/setup.log" \
    && [ "$(ls -l "$written" | cut -c1-10)" = -rw------- ] && grep -qx 'DB_HOST=old.lan' "$tmp/env"
}
check "setup --dry-run: env file 0600, no secrets, original untouched" setup_writes_env
setup_rejects() { answers short; ! deploy/swarm/setup.sh --dry-run --non-interactive --answers-file "$tmp/answers" --env-file "$tmp/none" 2>"$tmp/err" && grep -q '16 Zeichen' "$tmp/err"; }
check "setup refuses a short emergency password" setup_rejects

printf 'TURACO_IMAGE_TAG=sha-0000000\nWEB_PORT=38090\nDB_HOST=db.lan\nDB_PORT=5432\nDB_NAME=turaco\nDB_USER=turaco\nPUBLIC_BASE_URL=https://t.example.org\n' > "$tmp/base.env"
chmod 600 "$tmp/base.env"
settings() { cp "$tmp/base.env" "$tmp/s.env"; deploy/swarm/settings.sh --env "$tmp/s.env" "$@"; }
settings_sets() { settings --set API_REPLICAS=3 --set 'PLACEMENT_CONSTRAINTS=node.role==worker' && grep -qx 'API_REPLICAS=3' "$tmp/s.env" && settings --check; }
check "settings --set and --check" settings_sets
settings_rejects() { ! settings --set API_REPLICAS=many && ! grep -q API_REPLICAS "$tmp/s.env"; }
check "settings refuses a bad value" settings_rejects
example_keys_known() {
  local k ok=0
  for k in $(sed -n 's/^#\{0,1\} \{0,1\}\([A-Z][A-Z0-9_]*\)=.*/\1/p' .env.example); do
    cut -f1 deploy/swarm/config-extra.tsv | grep -x -- "$k" >/dev/null || { echo "unknown to settings.sh: $k"; ok=1; }
  done
  return $ok
}
check "every key of .env.example is known to settings" example_keys_known

update_dry_run() {
  cp "$tmp/base.env" "$tmp/u.env"
  deploy/swarm/update.sh --dry-run --env-file "$tmp/u.env" --tag sha-1234567 > "$tmp/update.log"
  grep -q 'würde TURACO_IMAGE_TAG=sha-1234567 setzen' "$tmp/update.log" && cmp -s "$tmp/base.env" "$tmp/u.env"
}
check "update --dry-run changes nothing" update_dry_run
placement_overlay() {
  bash -c '. deploy/swarm/placement.sh; PLACEMENT_CONSTRAINTS="node.role==worker" placement_prepare "$1" && grep -q "node.role == worker" "$1"' _ "$tmp/p.yaml" \
    && ! bash -c '. deploy/swarm/placement.sh; PLACEMENT_CONSTRAINTS="bogus" placement_prepare "$1"' _ "$tmp/p.yaml"
}
check "placement overlay and invalid input" placement_overlay
exit $fail
