#!/usr/bin/env bash
# First installation of Turaco on a Docker Swarm manager: asks for the settings in a menu (whiptail), writes .env in the
# repository root (mode 0600, ignored by git), creates the Swarm secrets, migrates the external PostgreSQL, rolls out
# the stack, creates the break-glass account and checks that the web interface answers.
#
# Usage: deploy/swarm/setup.sh [options]
#   --env-file FILE      env file to write and, when it exists, to read as defaults (default: .env)
#   --answers-file FILE  KEY=VALUE answers (names as in .env.example, plus the secret values DB_PASSWORD, ADMIN_PASSWORD,
#                        SMTP_PASSWORD, LDAP_BIND_PASSWORD, and ADMIN_LOGIN, SWARM_ADVERTISE_ADDR, CHECK_NETWORK);
#                        the file is parsed, never executed
#   --non-interactive    no menu; take the answers file, the existing env file and the defaults
#   --reconfigure        show the menu again although the env file already exists (its values are the defaults)
#   --stack NAME         stack name (default: turaco)
#   --tag TAG            image tag instead of the newest sha- tag
#   --swarm-init         non-interactive: run `docker swarm init` when no swarm is active
#   --skip-checks        skip the database connection check
#   --no-deploy          write env file and create secrets only
#   --dry-run            no docker calls; writes the env file to a temporary directory and shows the plan
#   --yes                do not ask for the final confirmation
# Secret values are never written to the env file and never printed.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
ENV_FILE=""; ANSWERS_FILE=""; NONINTERACTIVE=0; STACK_ARG=""; TAG_ARG=""; SWARM_INIT=0; SKIP_CHECKS=0; NO_DEPLOY=0; DRY=0; YES=0; RECONFIGURE=0
# shellcheck source=secrets.sh
. "$SCRIPT_DIR/secrets.sh"
while [ $# -gt 0 ]; do
  case "$1" in
    --env-file) need_value "$@"; ENV_FILE="$2"; shift 2 ;;
    --answers-file) need_value "$@"; ANSWERS_FILE="$2"; shift 2 ;;
    --non-interactive) NONINTERACTIVE=1; shift ;;
    --reconfigure) RECONFIGURE=1; shift ;;
    --stack) need_value "$@"; STACK_ARG="$2"; shift 2 ;;
    --tag) need_value "$@"; TAG_ARG="$2"; shift 2 ;;
    --swarm-init) SWARM_INIT=1; shift ;;
    --skip-checks) SKIP_CHECKS=1; shift ;;
    --no-deploy) NO_DEPLOY=1; shift ;;
    --dry-run) DRY=1; shift ;;
    --yes|-y) YES=1; shift ;;
    -h|--help) sed -n '2,20p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "Unbekannte Option: $1 (siehe --help)" >&2; exit 64 ;;
  esac
done
[ -n "$ENV_FILE" ] || ENV_FILE="$(env_default_file "$REPO_ROOT")"

say() { printf '%s\n' "$*"; }
die() { echo "Fehler: $*" >&2; exit 1; }
# shellcheck source=lib.sh
. "$SCRIPT_DIR/lib.sh"

# ---------------------------------------------------------------- answers: defaults < env file < answers file
KEYS="TURACO_STACK TURACO_IMAGE_TAG WEB_PORT API_REPLICAS WORKER_REPLICAS WEB_REPLICAS DB_HOST DB_PORT DB_NAME DB_USER DB_SSLMODE
PUBLIC_BASE_URL SESSION_COOKIE_SECURE AUTH_EMERGENCY_LOGIN_ENABLED LDAP_URL LDAP_BIND_DN LDAP_USER_BASE_DN
LDAP_GROUP_BASE_DN SMTP_HOST SMTP_PORT SMTP_SECURITY SMTP_FROM EMAIL_BASE_URL SMTP_USERNAME DB_PASSWORD_SECRET
SMTP_PASSWORD_SECRET LDAP_PASSWORD_SECRET"
for k in $KEYS; do printf -v "$k" '%s' ''; done
ADMIN_LOGIN=admin; ADMIN_PASSWORD=""; DB_PASSWORD=""; SMTP_PASSWORD=""; LDAP_BIND_PASSWORD=""; SWARM_ADVERTISE_ADDR=""; CHECK_NETWORK=""
read_kv() { # file allowed-names...
  local file="$1" line key val; shift
  local allowed=" $* "
  while IFS= read -r line || [ -n "$line" ]; do
    line="${line%$'\r'}"
    case "$line" in ''|'#'*) continue ;; *=*) ;; *) continue ;; esac
    key="${line%%=*}"; val="${line#*=}"
    [[ "$allowed" == *" $key "* ]] || continue
    case "$val" in \"*\") val="${val:1:${#val}-2}" ;; \'*\') val="${val:1:${#val}-2}" ;; esac
    printf -v "$key" '%s' "$val"
  done < "$file"
}
# shellcheck disable=SC2086
[ ! -f "$ENV_FILE" ] || read_kv "$ENV_FILE" $KEYS
if [ -n "$ANSWERS_FILE" ]; then
  [ -f "$ANSWERS_FILE" ] || die "Antwortdatei nicht gefunden: $ANSWERS_FILE"
  # shellcheck disable=SC2086
  read_kv "$ANSWERS_FILE" $KEYS ADMIN_LOGIN ADMIN_PASSWORD DB_PASSWORD SMTP_PASSWORD LDAP_BIND_PASSWORD SWARM_ADVERTISE_ADDR CHECK_NETWORK
fi
[ -z "$STACK_ARG" ] || TURACO_STACK="$STACK_ARG"
[ -z "$TAG_ARG" ] || TURACO_IMAGE_TAG="$TAG_ARG"
TURACO_STACK="${TURACO_STACK:-turaco}"; WEB_PORT="${WEB_PORT:-38090}"; DB_PORT="${DB_PORT:-5432}"; DB_NAME="${DB_NAME:-turaco}"
DB_USER="${DB_USER:-turaco}"; DB_SSLMODE="${DB_SSLMODE:-prefer}"; API_REPLICAS="${API_REPLICAS:-2}"; WORKER_REPLICAS="${WORKER_REPLICAS:-1}"
WEB_REPLICAS="${WEB_REPLICAS:-2}"; SESSION_COOKIE_SECURE="${SESSION_COOKIE_SECURE:-true}"; SMTP_SECURITY="${SMTP_SECURITY:-starttls}"
[[ "$TURACO_STACK" =~ ^[a-z][a-z0-9-]{0,30}$ ]] || die "Ungültiger Stack-Name: $TURACO_STACK"
DB_PASSWORD_SECRET="${DB_PASSWORD_SECRET:-${TURACO_STACK}_db_password}"
SMTP_PASSWORD_SECRET="${SMTP_PASSWORD_SECRET:-${TURACO_STACK}_smtp_password}"
LDAP_PASSWORD_SECRET="${LDAP_PASSWORD_SECRET:-${TURACO_STACK}_ldap_bind_password}"

have_secret() { [ "$DRY" = 0 ] && docker secret inspect "$1" >/dev/null 2>&1; }

# True when the values leave no way to sign in: no directory, no new and no enabled emergency account.
nobody_can_sign_in() { [ -z "$LDAP_URL" ] && [ -z "$ADMIN_PASSWORD" ] && [ "$AUTH_EMERGENCY_LOGIN_ENABLED" != true ]; }
NO_SIGN_IN="Achtung: Ohne Notfallkonto und ohne Verzeichnis kann sich niemand anmelden."
warn_sign_in() { ! nobody_can_sign_in || say "$NO_SIGN_IN Nachholen: deploy/swarm/setup.sh --reconfigure (Bereich Notfallkonto)."; }

# Prints what is wrong with the current values (one line per problem); empty when everything can be installed.
problems() {
  local k
  for k in $KEYS; do
    case "${!k}" in *[\$\`\\\"\']*) echo "$k: ohne \$, \`, \\ und Anführungszeichen." ;; esac
  done
  [ -n "$DB_HOST" ] || echo "Datenbank: der Host fehlt."
  [[ "$DB_HOST" != *example.internal ]] || echo "Datenbank: der Host ist noch der Platzhalter."
  [[ "$DB_HOST$DB_NAME$DB_USER" != *[[:space:]]* ]] || echo "Datenbank: Host, Name und Benutzer ohne Leerzeichen."
  case "$DB_SSLMODE" in disable|prefer|require|verify-full) ;; *) echo "Datenbank: Verschlüsselung ist disable, prefer, require oder verify-full." ;; esac
  [[ "$DB_PORT" =~ ^[0-9]{1,5}$ ]] || echo "Datenbank: der Port muss eine Zahl sein."
  [[ "$WEB_PORT" =~ ^[0-9]{1,5}$ ]] || echo "Zugriff: der Port muss eine Zahl sein."
  [ -z "$PUBLIC_BASE_URL" ] || [[ "$PUBLIC_BASE_URL" =~ ^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?$ ]] || echo "Zugriff: Adresse wie https://turaco.example.org (ohne Pfad)."
  [ -n "$DB_PASSWORD" ] || have_secret "$DB_PASSWORD_SECRET" || [ "$DRY" = 1 ] || echo "Datenbank: das Passwort fehlt."
  if [ -n "$ADMIN_PASSWORD" ]; then
    [ "${#ADMIN_PASSWORD}" -ge 16 ] || echo "Notfallkonto: das Passwort braucht mindestens 16 Zeichen."
    [[ "$ADMIN_LOGIN" =~ ^[A-Za-z0-9._-]{1,64}$ ]] || echo "Notfallkonto: Anmeldename aus Buchstaben, Ziffern, . _ -"
  fi
  if [ -n "$LDAP_URL" ]; then
    for k in LDAP_BIND_DN LDAP_USER_BASE_DN LDAP_GROUP_BASE_DN; do [ -n "${!k}" ] || echo "Verzeichnis: $k fehlt."; done
    [ -n "$LDAP_BIND_PASSWORD" ] || have_secret "$LDAP_PASSWORD_SECRET" || [ "$DRY" = 1 ] || echo "Verzeichnis: das Passwort des Dienstkontos fehlt."
  fi
  if [ -n "$SMTP_HOST" ]; then
    [ -n "$SMTP_FROM" ] || echo "E-Mail: die Absenderadresse fehlt."
    [[ "$EMAIL_BASE_URL" == https://* ]] || echo "E-Mail: die öffentliche Adresse für Links muss mit https:// beginnen."
    [ -z "$SMTP_USERNAME" ] || [ -n "$SMTP_PASSWORD" ] || have_secret "$SMTP_PASSWORD_SECRET" || [ "$DRY" = 1 ] || echo "E-Mail: das Passwort fehlt."
  fi
}

# Signs in to the database once; prints the database's own message on failure. Nothing to do without a new password.
DB_CHECKED=""
db_check() {
  [ "$DRY" = 0 ] && [ "$SKIP_CHECKS" = 0 ] && [ -n "$DB_PASSWORD" ] || return 0
  local now="$DB_USER@$DB_HOST:$DB_PORT/$DB_NAME $DB_SSLMODE $DB_PASSWORD" out root=""
  [ "$now" != "$DB_CHECKED" ] || return 0
  [ "$DB_SSLMODE" != verify-full ] || root=system
  say "Datenbank-Anmeldung prüfen ($DB_USER@$DB_HOST:$DB_PORT/$DB_NAME) ..." >&2
  out="$(PGPASSWORD="$DB_PASSWORD" PGSSLMODE="$DB_SSLMODE" docker run -q --rm ${CHECK_NETWORK:+--network "$CHECK_NETWORK"} \
    -e PGPASSWORD -e PGSSLMODE ${root:+-e PGSSLROOTCERT=$root} \
    postgres:18.6-alpine psql -h "$DB_HOST" -p "$DB_PORT" -U "$DB_USER" -d "$DB_NAME" -Atc 'select 1' 2>&1)" \
    || { printf '%s\n' "$out" | tail -n 4; return 1; }
  DB_CHECKED="$now"
}

# ---------------------------------------------------------------- menu
wt() { "$UI" --backtitle "Turaco (Swarm): Einrichtung" "${BUTTONS[@]}" "$@" 3>&1 1>&2 2>&3; }
input() { # variable title text
  local v; v="$(wt --title "$2" --inputbox "$3" 12 74 "${!1}")" || return 1
  printf -v "$1" '%s' "$v"
}
password() { # variable title text; empty input keeps the old value
  local a b
  a="$(wt --title "$2" --passwordbox "$3" 12 74)" || return 1
  [ -n "$a" ] || return 0
  b="$(wt --title "$2" --passwordbox "Zur Sicherheit noch einmal:" 10 74)" || return 1
  if [ "$a" = "$b" ]; then printf -v "$1" '%s' "$a"; else wt --title "$2" --msgbox "Die Eingaben stimmen nicht überein. Nichts übernommen." 9 60 || true; fi
}
shown() { if [ -n "$1" ]; then printf '%s' "$1"; else printf '%s' "${2:-fehlt noch}"; fi; }
menu() {
  local choice="1" p
  command -v whiptail >/dev/null 2>&1 && UI=whiptail || { command -v dialog >/dev/null 2>&1 && UI=dialog; } \
    || die "whiptail (oder dialog) fehlt: apt install whiptail. Ohne Menü: --non-interactive --answers-file DATEI"
  local s=button; [ "$UI" = whiptail ] || s=label
  BUTTONS=("--ok-$s" OK "--cancel-$s" Zurück "--yes-$s" Ja "--no-$s" Nein)
  local account cancel="--cancel-$s" errf
  errf="$(mktemp)"
  [ -t 0 ] || die "keine Terminal-Eingabe: --non-interactive mit --answers-file verwenden"
  while :; do
    if [ -n "$ADMIN_PASSWORD" ]; then account="$ADMIN_LOGIN"
    elif [ "$AUTH_EMERGENCY_LOGIN_ENABLED" = true ]; then account="vorhanden"
    elif [ -n "$LDAP_URL" ]; then account="kein neues Konto"
    else account="fehlt: ohne Verzeichnis keine Anmeldung"; fi
    choice="$(wt --title "Turaco einrichten" "$cancel" Abbrechen --default-item "$choice" --menu "Bereiche ausfüllen, dann Installieren." 20 76 7 \
      1 "Datenbank      $(shown "$DB_HOST")" \
      2 "Zugriff        $(shown "$PUBLIC_BASE_URL" "Port $WEB_PORT")" \
      3 "Notfallkonto   $account" \
      4 "Verzeichnis    $(shown "$LDAP_URL" "aus")" \
      5 "E-Mail         $(shown "$SMTP_HOST" "aus")" \
      I "Installieren")" || die "abgebrochen; es wurde nichts geändert"
    case "$choice" in
      1) input DB_HOST "Datenbank" "Host der PostgreSQL 18 (von allen Swarm-Knoten erreichbar):" || continue
         input DB_PORT "Datenbank" "Port:" || continue
         input DB_NAME "Datenbank" "Name der Datenbank (sie muss schon existieren):" || continue
         input DB_USER "Datenbank" "Benutzer:" || continue
         DB_SSLMODE="$(wt --title "Datenbank" --default-item "$DB_SSLMODE" --menu "Verschlüsselung zur Datenbank:" 15 74 4 \
           prefer "verschlüsselt, wenn der Server es anbietet" \
           require "immer verschlüsselt" \
           verify-full "verschlüsselt, Zertifikat und Name werden geprüft" \
           disable "unverschlüsselt (nur in einem abgeschotteten Netz)")" || continue
         password DB_PASSWORD "Datenbank" "Passwort des Benutzers$(have_secret "$DB_PASSWORD_SECRET" && echo ' (leer lassen: vorhandenes behalten)'):" || continue ;;
      2) input PUBLIC_BASE_URL "Zugriff" "Öffentliche Adresse hinter dem TLS-Proxy, z. B. https://turaco.example.org:" || continue
         input WEB_PORT "Zugriff" "Port auf diesem Server, auf den der Proxy zeigt:" || continue ;;
      3) input ADMIN_LOGIN "Notfallkonto" "Anmeldename. Das Konto ist die erste Anmeldung ohne Verzeichnis; jede Nutzung wird protokolliert." || continue
         password ADMIN_PASSWORD "Notfallkonto" "Passwort (mindestens 16 Zeichen; leer lassen: kein Konto anlegen):" || continue ;;
      4) input LDAP_URL "Verzeichnis" "Active Directory/LDAP, z. B. ldaps://dc.example.internal:636 (leer: aus):" || continue
         [ -n "$LDAP_URL" ] || continue
         input LDAP_BIND_DN "Verzeichnis" "Lesendes Dienstkonto (DN):" || continue
         input LDAP_USER_BASE_DN "Verzeichnis" "Suchbasis der Benutzer:" || continue
         input LDAP_GROUP_BASE_DN "Verzeichnis" "Suchbasis der Gruppen:" || continue
         password LDAP_BIND_PASSWORD "Verzeichnis" "Passwort des Dienstkontos:" || continue ;;
      5) input SMTP_HOST "E-Mail" "Mailserver (leer: kein Versand):" || continue
         [ -n "$SMTP_HOST" ] || continue
         input SMTP_FROM "E-Mail" "Absenderadresse:" || continue
         [ -n "$EMAIL_BASE_URL" ] || EMAIL_BASE_URL="$PUBLIC_BASE_URL"
         input EMAIL_BASE_URL "E-Mail" "Adresse für Links in E-Mails (https):" || continue
         input SMTP_USERNAME "E-Mail" "Benutzer am Mailserver (leer: ohne Anmeldung):" || continue
         [ -z "$SMTP_USERNAME" ] || password SMTP_PASSWORD "E-Mail" "Passwort:" || continue ;;
      I) p="$(problems)"
         if [ -n "$p" ]; then wt --title "Noch nicht vollständig" --msgbox "$p" 16 76 || true; continue; fi
         if ! db_check >"$errf"; then
           wt --title "Datenbank nicht erreichbar" --msgbox "Die Anmeldung an der Datenbank ist fehlgeschlagen. Deine Eingaben bleiben erhalten; bitte unter Datenbank korrigieren.\n\n$(cat "$errf")" 18 76 || true
           choice=1; continue
         fi
         p="Jetzt installieren?\n\nStack: $TURACO_STACK\nDatenbank: $DB_USER@$DB_HOST:$DB_PORT/$DB_NAME\nPort: $WEB_PORT"
         ! nobody_can_sign_in || p="$p\n\n$NO_SIGN_IN"
         [ "$YES" = 1 ] || wt --title "Installieren" --yesno "$p" 16 70 || continue
         rm -f "$errf"
         return 0 ;;
    esac
  done
}

# ---------------------------------------------------------------- preflight
if [ "$DRY" = 0 ]; then
  command -v docker >/dev/null 2>&1 || die "docker fehlt"
  docker info >/dev/null 2>&1 || die "Docker-Daemon nicht erreichbar"
  case "$(docker info --format '{{.Swarm.LocalNodeState}}')" in
    active) [ "$(docker info --format '{{.Swarm.ControlAvailable}}')" = true ] || die "dieser Knoten ist ein Swarm-Worker; auf einem Manager ausführen" ;;
    inactive)
      if [ "$SWARM_INIT" = 0 ]; then
        [ "$NONINTERACTIVE" = 0 ] && [ -t 0 ] || die "kein aktiver Swarm; mit --swarm-init erlauben"
        printf "Docker Swarm ist nicht aktiv. Jetzt 'docker swarm init' ausführen? [j/N] "; read -r a
        case "$a" in j|J|y|Y) ;; *) die "ohne Swarm kein Deploy" ;; esac
      fi
      docker swarm init ${SWARM_ADVERTISE_ADDR:+--advertise-addr "$SWARM_ADVERTISE_ADDR"} >/dev/null
      say "Swarm initialisiert." ;;
    *) die "unerwarteter Swarm-Status" ;;
  esac
fi

if [ "$NONINTERACTIVE" = 0 ] && [ "$RECONFIGURE" = 0 ] && [ -f "$ENV_FILE" ] && [ -z "$(problems)" ]; then
  say "Vorhandene $ENV_FILE wird verwendet (Werte ändern: deploy/swarm/settings.sh oder setup.sh --reconfigure)."
elif [ "$NONINTERACTIVE" = 0 ]; then
  menu
fi
p="$(problems)"; [ -z "$p" ] || die "$p"
warn_sign_in

# ---------------------------------------------------------------- image tag
IMAGE_BASE="$(stack_image_base)"; REPO="${IMAGE_BASE#ghcr.io/}"
if [ -z "$TURACO_IMAGE_TAG" ]; then
  TURACO_IMAGE_TAG=edge
  if [ "$DRY" = 0 ] && command -v curl >/dev/null 2>&1; then
    found="$( (find_newest_sha_tag >/dev/null 2>&1; printf '%s' "$TAG") || true)"
    [ -z "$found" ] || TURACO_IMAGE_TAG="$found"
  fi
fi
[[ "$TURACO_IMAGE_TAG" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$ ]] || die "Ungültiger Image-Tag: $TURACO_IMAGE_TAG"

# ---------------------------------------------------------------- database check
db_check || die "Anmeldung an der Datenbank fehlgeschlagen (Meldung oben). Nichts geändert; mit --skip-checks überspringbar."

# ---------------------------------------------------------------- env file
# Only a run that creates the account may switch the emergency sign-in on.
[ -z "$ADMIN_PASSWORD" ] || [ "$NO_DEPLOY" = 1 ] || AUTH_EMERGENCY_LOGIN_ENABLED=true
TARGET="$ENV_FILE"; [ "$DRY" = 0 ] || TARGET="$(mktemp -d)/.env"
write_env() {
  local tmp k line key
  tmp="$(umask 077; mktemp "${TARGET}.XXXXXX")"
  {
    echo "# Written by deploy/swarm/setup.sh. No secret values in this file; change values with deploy/swarm/settings.sh."
    for k in $KEYS; do
      [ -n "${!k}" ] || continue
      case "${!k}" in *[\$\`\\\"\']*) echo "Fehler: $k enthält nicht erlaubte Zeichen." >&2; return 1 ;; esac
      case "${!k}" in *[[:space:]]*) printf '%s="%s"\n' "$k" "${!k}" ;; *) printf '%s=%s\n' "$k" "${!k}" ;; esac
    done
    # Lines of an existing file that this script does not own are kept.
    if [ -f "$ENV_FILE" ]; then
      while IFS= read -r line || [ -n "$line" ]; do
        case "$line" in '# Written by deploy/swarm/setup.sh'*) continue ;; esac
        if [[ "$line" =~ ^([A-Z_][A-Z0-9_]*)= ]]; then
          key="${BASH_REMATCH[1]}"; [[ " $(echo $KEYS) " != *" $key "* ]] || continue
        fi
        printf '%s\n' "$line"
      done < "$ENV_FILE"
    fi
  } > "$tmp" || { rm -f "$tmp"; exit 1; }
  if [ -f "$TARGET" ] && ! cmp -s "$tmp" "$TARGET"; then cp -p "$TARGET" "${TARGET}.bak"; chmod 600 "${TARGET}.bak"; fi
  mv "$tmp" "$TARGET"; chmod 600 "$TARGET"
}
write_env
say "Env-Datei geschrieben: $TARGET (Modus 600)"
if [ "$DRY" = 1 ]; then
  say "Trockenlauf: würde die Swarm-Secrets anlegen, die Datenbank migrieren, Image-Tag $TURACO_IMAGE_TAG ausrollen und Port $WEB_PORT prüfen."
  exit 0
fi

# ---------------------------------------------------------------- secrets
create_secret() { # name value
  [ -n "$2" ] || return 0
  if have_secret "$1"; then say "Secret $1 ist schon da und bleibt unverändert (ändern: settings.sh)."; return 0; fi
  printf '%s' "$2" | docker secret create "$1" - >/dev/null
  say "Secret $1 angelegt."
}
create_secret "$DB_PASSWORD_SECRET" "$DB_PASSWORD"
[ -z "$LDAP_URL" ] || create_secret "$LDAP_PASSWORD_SECRET" "$LDAP_BIND_PASSWORD"
[ -z "$SMTP_USERNAME" ] || create_secret "$SMTP_PASSWORD_SECRET" "$SMTP_PASSWORD"
[ "$NO_DEPLOY" = 0 ] || { say "--no-deploy: Env-Datei und Secrets sind bereit."; [ -z "$ADMIN_PASSWORD" ] || say "Das Notfallkonto wird erst beim Ausrollen angelegt: setup.sh ohne --no-deploy mit --reconfigure."; exit 0; }

# ---------------------------------------------------------------- deploy
say "Datenbank migrieren und ausrollen ..."
(
  set -a
  # shellcheck disable=SC1090
  . "$ENV_FILE"
  set +a
  export STACK="$TURACO_STACK"
  "$REPO_ROOT/scripts/swarm-deploy.sh"
)
for s in backend worker web; do wait_for_rollout "${TURACO_STACK}_$s" 600; done

# ---------------------------------------------------------------- break-glass account
ADMIN_NOTE=""
if [ -n "$ADMIN_PASSWORD" ]; then
  cid="$(docker ps -q --filter "label=com.docker.swarm.service.name=${TURACO_STACK}_worker" | awk 'NR == 1')"
  if [ -z "$cid" ]; then
    ADMIN_NOTE="Der Worker läuft auf einem anderen Knoten: Notfallkonto dort anlegen (docs/BETRIEB.md, Abschnitt Erste Anmeldung)."
  elif out="$(printf '%s' "$ADMIN_PASSWORD" | docker exec -i "$cid" turaco-admin emergency create --login "$ADMIN_LOGIN" --display-name "Notfall-Administrator" --password-stdin 2>&1)"; then
    uid="$(printf '%s' "$out" | sed -n 's/.*(user \([0-9a-f-]*\)).*/\1/p')"
    docker exec "$cid" turaco-admin role grant --role platform-administrator --user "$uid" >/dev/null
    docker exec "$cid" turaco-admin emergency enable --login "$ADMIN_LOGIN" >/dev/null
    ADMIN_NOTE="Notfallkonto '$ADMIN_LOGIN' ist angelegt: Anmeldeseite, Notfall-Anmeldung."
  elif [[ "$out" == *"already exists"* ]]; then
    ADMIN_NOTE="Notfallkonto '$ADMIN_LOGIN' gab es schon; unverändert (Passwort ändern: turaco-admin emergency set-password)."
  else
    die "Notfallkonto nicht angelegt (nachholen: setup.sh --reconfigure): $out"
  fi
fi

# ---------------------------------------------------------------- check
ok=0
for _ in $(seq 1 30); do
  if command -v curl >/dev/null 2>&1; then curl -fsS -m 5 -o /dev/null "http://127.0.0.1:${WEB_PORT}/health/ready" 2>/dev/null && { ok=1; break; }
  else wget -q -T 5 -O /dev/null "http://127.0.0.1:${WEB_PORT}/health/ready" 2>/dev/null && { ok=1; break; }; fi
  sleep 2
done
say ""
[ -z "$ADMIN_NOTE" ] || say "$ADMIN_NOTE"
[ -n "$LDAP_URL" ] && say "Verzeichnis: nach dem ersten Abgleich den ersten Administrator festlegen (docs/BETRIEB.md)."
say "Nächste Schritte: TLS-Proxy auf Port $WEB_PORT zeigen lassen${PUBLIC_BASE_URL:+ ($PUBLIC_BASE_URL)}; Sicherung einrichten (scripts/backup-db.sh); Updates mit deploy/swarm/update.sh."
warn_sign_in
[ "$ok" = 1 ] || die "Die Weboberfläche antwortet noch nicht auf Port $WEB_PORT: docker service ps ${TURACO_STACK}_web; docker service logs ${TURACO_STACK}_backend"
say "Fertig: Turaco läuft auf Port $WEB_PORT."
