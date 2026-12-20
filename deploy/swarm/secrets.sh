#!/usr/bin/env bash
# Gemeinsame Helfer für Geheimnisse und die Vollständigkeitsprüfung (setup.sh, settings.sh, update.sh). Mit `.` einbinden.
# Vorlage für alle Projekte mit Deploy-Branch (Karte 7F49288E): Geheimnisse werden direkt eingegeben (verdeckt oder per stdin),
# das Skript legt das Swarm-Secret selbst an; eine Änderung legt ein neues Secret mit versioniertem Namen an (name_v2, name_v3 ...),
# das alte wird erst nach erfolgreichem Rollout entfernt (sec_retire_run). Werte stehen nie in Argumenten, Dateien oder Ausgaben.

_sec_say() { if declare -F say >/dev/null 2>&1; then say "$*"; else printf '%s\n' "$*"; fi; }

# Standard-Env-Datei (Lino 3.12.: .env im Wurzelordner). Eine alte deploy/swarm/stack.env wird weiter gelesen, solange es keine
# .env gibt; env_default_note sagt dann, wie sie umzieht. Ausgabe: der Pfad.
env_default_file() { # WURZEL
  if [ ! -f "$1/.env" ] && [ -f "$1/deploy/swarm/stack.env" ]; then printf '%s' "$1/deploy/swarm/stack.env"; else printf '%s' "$1/.env"; fi
}
env_default_note() { # WURZEL DATEI -> Hinweis auf stderr, wenn DATEI die alte stack.env ist
  [ "$2" = "$1/deploy/swarm/stack.env" ] || return 0
  [ ! -f "$1/.env" ] || return 0
  printf '%s\n' "Hinweis: Alte Env-Datei $2 wird gelesen. Bitte umziehen: mv $2 $1/.env (Vorlage: $1/.env.example)." >&2
}

# Nächster freier versionierter Name: turaco_db_password -> turaco_db_password_v2 -> turaco_db_password_v3.
sec_next_name() {
  local n="$1" base ver
  if [[ $n =~ ^(.*)_v([0-9]+)$ ]]; then base="${BASH_REMATCH[1]}"; ver=$((BASH_REMATCH[2] + 1)); else base="$n"; ver=2; fi
  while docker secret inspect "${base}_v${ver}" >/dev/null 2>&1; do ver=$((ver + 1)); done
  printf '%s_v%s' "$base" "$ver"
}

# Zufallswerte für Schlüssel, nach denen niemand gefragt wird.
sec_random_hex() { openssl rand -hex 32; }
sec_random_b64() { openssl rand -base64 32 | tr -d '\n'; }

# Liste der Secrets, die nach einem erfolgreichen Rollout entfernt werden (nur Namen, nie Werte), neben der Env-Datei.
sec_retire_add() { # ENV_FILE NAME
  local list="$1.retire"
  if [ -f "$list" ] && grep -qxF -- "$2" "$list"; then return 0; fi
  ( umask 077; printf '%s\n' "$2" >> "$list" )
}
# True, solange ein laufender Task eines Dienstes des Stacks das Secret noch eingebunden hat (alte Replikate während des
# Rolling Updates, Rollback-Ziel): dann darf es nicht entfernt werden.
sec_in_use_by_tasks() { # STACK NAME
  local svc t
  for svc in $(docker service ls --filter "name=${1}_" --format '{{.Name}}' 2>/dev/null); do
    for t in $(docker service ps "$svc" --filter desired-state=running -q 2>/dev/null); do
      if docker inspect --format '{{range .Spec.ContainerSpec.Secrets}}{{.SecretName}} {{end}}' "$t" 2>/dev/null | grep -qw -- "$2"; then return 0; fi
    done
  done
  return 1
}
# Entfernt die vorgemerkten Secrets, die keine Variable der Env-Datei mehr nennt und die kein laufender Task mehr trägt (mit STACK:
# wartet bis SEC_RETIRE_WAIT Sekunden, Standard 180, auf das Ende des Rolling Updates). Ein Secret, das noch benutzt wird, bleibt
# vorgemerkt; ein Fehler ist kein Abbruch.
sec_retire_run() { # ENV_FILE [STACK]
  local env="$1" stack="${2:-}" list="$1.retire" name keep="" kept=0 waited limit="${SEC_RETIRE_WAIT:-180}"
  [ -s "$list" ] || return 0
  while IFS= read -r name || [ -n "$name" ]; do
    [ -n "$name" ] || continue
    if grep -qE "^[A-Z0-9_]*_SECRET=[\"']?${name}[\"']?\$" "$env" 2>/dev/null; then
      continue # wird noch genutzt (z. B. nach einem zurückgespielten Update): nicht entfernen, nicht mehr vormerken
    fi
    if ! docker secret inspect "$name" >/dev/null 2>&1; then continue; fi
    waited=0
    while [ -n "$stack" ] && sec_in_use_by_tasks "$stack" "$name" && [ "$waited" -lt "$limit" ]; do sleep 3; waited=$((waited + 3)); done
    if { [ -z "$stack" ] || ! sec_in_use_by_tasks "$stack" "$name"; } && docker secret rm "$name" >/dev/null 2>&1; then
      _sec_say "Altes Secret '$name' entfernt."
    else
      _sec_say "Altes Secret '$name' ist noch in Benutzung und bleibt vorerst bestehen (wird beim nächsten Update erneut versucht)."
      keep+="$name"$'\n'; kept=1
    fi
  done < "$list"
  if [ "$kept" = 1 ]; then printf '%s' "$keep" > "$list"; else : > "$list"; fi
  return 0
}

# Wert einer Variable aus der Env-Datei (ohne Anführungszeichen; leer, wenn fehlt oder auskommentiert).
env_file_value() { # DATEI KEY
  sed -n "s/^$2=//p" "$1" | tail -n 1 | tr -d "\"'\r"
}

# Vollständigkeit der Env-Datei: meldet auf Deutsch, was fehlt und was zu tun ist. Rückgabe 1 bei Lücken, sonst 0 ohne Ausgabe.
env_incomplete_report() { # DATEI
  local f="$1" missing="" k verb
  [ -f "$f" ] || { printf 'Einrichtung unvollständig (Env-Datei %s fehlt): zuerst deploy/swarm/setup.sh ausführen.\n' "$f" >&2; return 1; }
  _need() { for k in "$@"; do [ -n "$(env_file_value "$f" "$k")" ] || missing+="${missing:+, }$k"; done; }
  _need DB_HOST DB_NAME DB_USER
  if [ -n "$(env_file_value "$f" SMTP_HOST)" ]; then _need EMAIL_BASE_URL SMTP_FROM; fi
  if [ -n "$(env_file_value "$f" LDAP_URL)" ]; then _need LDAP_BIND_DN LDAP_USER_BASE_DN LDAP_GROUP_BASE_DN; fi
  unset -f _need
  [ -z "$missing" ] && return 0
  verb=fehlt; case "$missing" in *,*) verb=fehlen ;; esac
  printf 'Einrichtung unvollständig (%s %s in %s): zuerst deploy/swarm/setup.sh ausführen, es übernimmt die vorhandenen Werte und ergänzt die fehlenden.\n' "$missing" "$verb" "$f" >&2
  return 1
}

# Fehlende Swarm-Secrets, die die Env-Datei benennt (oder die Standardnamen). Braucht docker auf einem Manager.
env_missing_secrets_report() { # DATEI
  local f="$1" pair var def name missing="" enabled
  for pair in ":DB_PASSWORD_SECRET:turaco_db_password" "SMTP_USERNAME:SMTP_PASSWORD_SECRET:turaco_smtp_password" "LDAP_URL:LDAP_PASSWORD_SECRET:turaco_ldap_bind_password"; do
    enabled="${pair%%:*}"; pair="${pair#*:}"; var="${pair%%:*}"; def="${pair#*:}"
    [ -z "$enabled" ] || [ -n "$(env_file_value "$f" "$enabled")" ] || continue
    name="$(env_file_value "$f" "$var")"; name="${name:-$def}"
    docker secret inspect "$name" >/dev/null 2>&1 || missing+="${missing:+, }$name"
  done
  [ -z "$missing" ] && return 0
  printf 'Einrichtung unvollständig (Swarm-Secret %s fehlt): zuerst deploy/swarm/setup.sh ausführen, es legt fehlende Secrets an (Werte werden verdeckt abgefragt, Zufallsschlüssel entstehen selbst).\n' "$missing" >&2
  return 1
}

# Wert nach "--option" prüfen: ohne Wert eine deutsche Meldung statt "parameter null or not set".
need_value() { # OPTION [WERT...]  (Aufruf: need_value "$@" im case-Zweig)
  if [ $# -lt 2 ] || [ -z "${2:-}" ]; then
    printf 'Fehler: %s braucht einen Wert (siehe --help).\n' "$1" >&2
    exit 64
  fi
}

# Mehrzeiligen Text (.pem/.p8) EINGEFÜGT lesen, ohne dass etwas auf dem Bildschirm erscheint. Ergebnis in PEM_INPUT.
# Das Terminal-Echo ist für die GANZE Eingabe aus (stty -echo bis zum Ende), nicht nur während eines einzelnen "read -s": sonst erscheinen
# Zeilen, die zwischen zwei Lesevorgängen ankommen, im Klartext. Bei Abbruch stellt der EXIT-Trap das Terminal wieder her.
# Nicht der INT/TERM-Trap: "read -n" schreibt beim Abbruch danach noch seinen eigenen Zwischenstand (Echo aus) zurück, erst EXIT läuft später.
# Ende der Eingabe: die Zeile -----END ...----- (im Terminal sofort beim letzten Strich, auch ohne Zeilenumbruch), eine Zeile END oder
# EIN Strg-D. Dafür liest das Terminal Zeichen für Zeichen (-icanon): zeilenweise bliebe eine Zeile ohne Umbruch beim ersten Strg-D hängen.
# Der Hinweistext (PEM_PROMPT) wird erst NACH dem Abschalten des Echos ausgegeben: wer sofort nach dem Erscheinen einfügt, sieht nichts.
# Quelle: Datei/Gerät als Argument ("-" = Standardeingabe); leer = /dev/tty, ohne Terminal die Standardeingabe.
read_pem_input() {
  local src="${1:-/dev/tty}" c line="" text="" tty=0 saved="" old_int old_term old_hup old_exit
  PEM_INPUT=""
  if [ "$src" = - ]; then exec 7<&0
  elif [ -r "$src" ]; then exec 7<"$src"
  else exec 7<&0; fi
  if [ -t 7 ]; then
    tty=1
    saved="$(stty -g <&7 2>/dev/null)" || saved=""
    old_int="$(trap -p INT)"; old_term="$(trap -p TERM)"; old_hup="$(trap -p HUP)"; old_exit="$(trap -p EXIT)"
    eval "set -- $old_exit" # $3 = bisheriger EXIT-Befehl, er läuft nach dem Zurückschreiben weiter
    # shellcheck disable=SC2064 # absichtlich jetzt ausgewertet: Zustand und alter Befehl stehen im Trap fest
    trap "stty '$saved' <&7 2>/dev/null; ${3-}" EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM HUP
    [ -z "$saved" ] || stty -echo -icanon min 1 time 0 <&7 2>/dev/null
  fi
  [ -z "${PEM_PROMPT:-}" ] || printf '%s\n' "$PEM_PROMPT" >&2
  while IFS= read -r -n 1 -d '' c <&7; do
    if [ "$c" = $'\n' ]; then
      line="${line%$'\r'}"
      if [ "$line" = END ]; then line=""; break; fi
      text+="$line"$'\n'
      case "$line" in -----END*-----) line=""; break ;; esac
      line=""
    elif [ "$tty" = 1 ] && [ "$c" = $'\004' ]; then break
    else
      line+="$c"
      if [ "$tty" = 1 ]; then case "$line" in "-----END "*"KEY-----") break ;; esac; fi
    fi
  done
  [ -z "$line" ] || text+="${line%$'\r'}"$'\n'
  if [ -t 7 ]; then
    # Was noch im Eingabepuffer steht (Umbrüche nach dem Schlüssel), nicht an das nächste Fenster weitergeben.
    while IFS= read -r -n 1 -d '' -t 1 c <&7; do :; done
    [ -z "$saved" ] || stty "$saved" <&7 2>/dev/null
    trap - INT TERM HUP EXIT
    [ -z "$old_exit" ] || eval "$old_exit"
    [ -z "$old_int" ] || eval "$old_int"; [ -z "$old_term" ] || eval "$old_term"; [ -z "$old_hup" ] || eval "$old_hup"
  fi
  exec 7<&-
  PEM_INPUT="${text%$'\n'}"; PEM_PROMPT=""
}
