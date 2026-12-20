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
# ---------------------------------------------------------------- setup.sh: sign-in warning, menu, database check
no_login_warning='kann sich niemand anmelden'
setup_dry() { printf 'DB_HOST=db.lan\nDB_PASSWORD=db-secret-value\n%s\n' "$1" > "$tmp/answers"
  deploy/swarm/setup.sh --dry-run --non-interactive --answers-file "$tmp/answers" --env-file "$tmp/none" > "$tmp/setup.log" 2>&1; }
warns_without_sign_in() { setup_dry '' && grep -q "$no_login_warning" "$tmp/setup.log" && grep -q -- '--reconfigure' "$tmp/setup.log"; }
check "setup warns when nobody could sign in" warns_without_sign_in
quiet_with_sign_in() {
  setup_dry 'ADMIN_PASSWORD=break-glass-password-1' && ! grep -q "$no_login_warning" "$tmp/setup.log" || return 1
  setup_dry $'LDAP_URL=ldaps://dc.lan:636\nLDAP_BIND_DN=cn=svc\nLDAP_USER_BASE_DN=ou=u\nLDAP_GROUP_BASE_DN=ou=g' && ! grep -q "$no_login_warning" "$tmp/setup.log"
}
check "setup stays quiet with an emergency account or a directory" quiet_with_sign_in
refuses_quotes() { ! setup_dry 'SMTP_HOST=mail.lan
SMTP_FROM=a"b@example.org
EMAIL_BASE_URL=https://t.example.org' && grep -q 'SMTP_FROM: ohne' "$tmp/setup.log" && ! grep -q 'Env-Datei geschrieben' "$tmp/setup.log"; }
check "setup names a forbidden character before it writes" refuses_quotes

# Fake docker and whiptail: the menu runs on a pseudo terminal and takes its answers from a script ("exit code|text").
mkdir -p "$tmp/bin"
cat > "$tmp/bin/docker" <<'STUB'
#!/usr/bin/env bash
case "$1 ${2:-}" in
  "info --format") case "$3" in *LocalNodeState*) echo active ;; *) echo true ;; esac ;;
  "run "*) echo "sslmode=${PGSSLMODE:-unset}" >> "$FAKE_DIR/psql.log"
    [ "$PGPASSWORD" = right-password ] || { echo 'psql: error: password authentication failed for user "turaco"' >&2; exit 2; } ;;
  "secret inspect") exit 1 ;;
  "secret create") cat > "$FAKE_DIR/secret.$3" ;;
esac
STUB
cat > "$tmp/bin/whiptail" <<'STUB'
#!/usr/bin/env bash
printf '%s ' "$@" | tr '\n' ' ' >> "$FAKE_DIR/ui.log"; echo >> "$FAKE_DIR/ui.log"
line=$(head -n 1 "$FAKE_DIR/script"); [ -n "$line" ] || { echo 'menu script exhausted' >> "$FAKE_DIR/ui.log"; exit 1; }
tail -n +2 "$FAKE_DIR/script" > "$FAKE_DIR/script.next"; mv "$FAKE_DIR/script.next" "$FAKE_DIR/script"
printf '%s' "${line#*|}" >&2
exit "${line%%|*}"
STUB
chmod +x "$tmp/bin/docker" "$tmp/bin/whiptail"
menu_setup() { # script lines...
  rm -f "$tmp"/ui.log "$tmp"/psql.log "$tmp"/secret.* "$tmp/menu.env"
  printf '%s\n' "$@" > "$tmp/script"
  FAKE_DIR="$tmp" PATH="$tmp/bin:$PATH" python3 -I -c 'import os, pty, sys; sys.exit(os.waitstatus_to_exitcode(pty.spawn(sys.argv[1:])))' \
    deploy/swarm/setup.sh --env-file "$tmp/menu.env" --tag sha-1234567 --no-deploy </dev/null
}
# Database section: host, port, name, user, TLS mode, password twice. Emergency account: left empty.
db_section() { printf '%s\n' '0|1' '0|db.lan' '0|5432' '0|turaco' '0|turaco' "0|$1" "0|$2" "0|$2"; }
wrong_password_keeps_inputs() {
  local steps=()
  while IFS= read -r l; do steps+=("$l"); done < <(db_section require wrong-password; printf '%s\n' '0|I' '0|'; db_section require right-password; printf '%s\n' '0|I' '0|')
  menu_setup "${steps[@]}" || return 1
  grep -q 'password authentication failed' "$tmp/ui.log" || { echo 'no database error in the menu'; return 1; }
  # The second pass through the section starts from the values typed before.
  [ "$(grep -c -- '--inputbox Host.* db.lan' "$tmp/ui.log")" = 1 ] || { echo 'host was not kept'; return 1; }
  grep -qx 'DB_HOST=db.lan' "$tmp/menu.env" && [ "$(cat "$tmp/secret.turaco_db_password")" = right-password ] && ! grep -q -- -password "$tmp/menu.env"
}
check "a wrong database password keeps every menu input" wrong_password_keeps_inputs
menu_warns_and_uses_german_buttons() {
  grep -q -- 'Notfallkonto *fehlt' "$tmp/ui.log" && grep -- '--yesno' "$tmp/ui.log" | grep -q "$no_login_warning" || { echo 'no warning in menu or confirmation'; return 1; }
  ! grep -v -- '--yes-button Ja --no-button Nein' "$tmp/ui.log" | grep . && ! grep -v -- '--ok-button OK --cancel-button Zurück' "$tmp/ui.log" | grep . \
    && grep -- '--menu' "$tmp/ui.log" | grep -q -- '--cancel-button Abbrechen'
}
check "menu: warning without any sign-in, German buttons everywhere" menu_warns_and_uses_german_buttons
tls_mode_reaches_database() {
  grep -qx 'DB_SSLMODE=require' "$tmp/menu.env" && grep -qx 'sslmode=require' "$tmp/psql.log" \
    && grep -q 'DB_SSLMODE: ${DB_SSLMODE:-prefer}' deploy/swarm/stack.yaml \
    && settings --set DB_SSLMODE=verify-full && grep -qx 'DB_SSLMODE=verify-full' "$tmp/s.env" && ! settings --set DB_SSLMODE=sometimes
}
check "DB_SSLMODE: menu, database check, stack and settings.sh" tls_mode_reaches_database
exit $fail
