# Turaco betreiben (Docker Swarm)

Diese Anleitung gilt für den Branch `deploy`. Die Images kommen fertig von `ghcr.io/magicalwig34653/turaco` (amd64 und arm64); der Server braucht nur Docker.

## Aufbau

| Dienst | Aufgabe | Replikate |
| --- | --- | --- |
| `web` | Weboberfläche (nginx), leitet `/api` und `/health` an `backend` weiter; veröffentlicht Port `WEB_PORT` (38090) | 2 |
| `backend` | API | 2 |
| `worker` | Hintergrundaufgaben, Verwaltungsprogramm `turaco-admin` | 1 |
| `migrate` | Datenbank-Migration, läuft nur beim Einrichten und Aktualisieren | 0 |

PostgreSQL 18 und der TLS-Proxy laufen außerhalb des Stacks. Der Stack hat ein eigenes Overlay-Netz (`STACK_SUBNET`, Standard 10.77.0.0/24).

## Vorbereitung

```sql
CREATE ROLE turaco LOGIN PASSWORD '...';
CREATE DATABASE turaco OWNER turaco;
```

## Einrichten: `deploy/swarm/setup.sh`

Im Menü Datenbank, Zugriff, Notfallkonto und bei Bedarf Verzeichnis und E-Mail ausfüllen, dann **Installieren**. Das Skript prüft die Datenbank-Anmeldung (schlägt sie fehl, bleiben die Eingaben im Menü stehen), schreibt `.env` (Modus 600, keine Geheimnisse darin), legt die Passwörter als Swarm-Secrets an, migriert, rollt aus und prüft, ob die Oberfläche antwortet.

Ohne Menü (Automatisierung): `deploy/swarm/setup.sh --non-interactive --answers-file DATEI`. Die Antwortdatei enthält `NAME=WERT` wie `.env.example`, dazu `DB_PASSWORD`, `ADMIN_LOGIN`, `ADMIN_PASSWORD`, bei Bedarf `DB_SSLMODE`. Sie wird nur gelesen, nie ausgeführt. Datei danach löschen.

## Verschlüsselung zur Datenbank: `DB_SSLMODE`

| Wert | Bedeutung |
| --- | --- |
| `prefer` (Standard) | verschlüsselt, wenn die Datenbank es anbietet, sonst **unverschlüsselt** |
| `require` | immer verschlüsselt, ohne Prüfung des Zertifikats |
| `verify-full` | verschlüsselt, Zertifikat und Servername werden geprüft; nur mit Zertifikat einer öffentlichen Zertifizierungsstelle (eine eigene CA-Datei wird noch nicht eingebunden) |
| `disable` | unverschlüsselt |

Für den Betrieb `verify-full` wählen, mit eigener CA mindestens `require`. Einstellen: im Menü von `setup.sh` unter Datenbank, später `deploy/swarm/settings.sh --set DB_SSLMODE=require` und `deploy/swarm/update.sh --force`.

## Erste Anmeldung

`setup.sh` legt ein **Notfallkonto** an, wenn im Menü unter „Notfallkonto“ ein Passwort (mindestens 16 Zeichen) eingetragen wird. Ohne Verzeichnisanbindung ist das die einzige Anmeldung: Bleibt das Feld leer, warnt das Skript, dass sich niemand anmelden kann. Nachholen: `deploy/swarm/setup.sh --reconfigure`. Auf der Anmeldeseite die Notfall-Anmeldung wählen. Die Sitzung endet nach spätestens einer Stunde, jede Nutzung wird protokolliert.

Von Hand (auf dem Knoten, auf dem der Worker läuft):

```sh
W=$(docker ps -q --filter label=com.docker.swarm.service.name=turaco_worker | head -n 1)
docker exec -it "$W" turaco-admin emergency create --login admin --display-name "Notfall-Administrator"
docker exec "$W" turaco-admin role grant --role platform-administrator --user <ID aus der Ausgabe>
docker exec "$W" turaco-admin emergency enable --login admin
deploy/swarm/settings.sh --set AUTH_EMERGENCY_LOGIN_ENABLED=true   # danach ausrollen
```

Mit Verzeichnisanbindung (LDAP/AD) wird nach dem ersten Abgleich der erste Administrator festgelegt: `turaco-admin admin setup-token` (Details: `docs/operations/installation.md` auf `main`). Danach die Notfall-Anmeldung wieder abschalten.

## Einstellungen: `deploy/swarm/settings.sh`

`settings.sh` ohne Optionen öffnet das Menü; `--list`, `--set KEY=WERT`, `--check` arbeiten ohne Menü. Gespeichert wird mit Sicherung der alten Datei. Ausgerollt wird erst mit „Anwenden“ im Menü oder `update.sh`. Passwörter ändern: `settings.sh --secret DB_PASSWORD` (liest von der Standardeingabe und legt ein neues Secret an).

## Update: `deploy/swarm/update.sh`

```sh
git pull --ff-only
deploy/swarm/update.sh --dry-run
deploy/swarm/update.sh
```

Das Skript sucht das neueste Image `sha-<Commit>`, zeigt die Änderungen, fragt nach, sperrt parallele Läufe, migriert und rollt erst bei Erfolg aus. Schlägt ein neuer Container fehl, rollt Swarm selbst zurück.

## Rückweg

1. Vor dem Update sichern: `scripts/backup-db.sh /sicherung/$(date +%F)`.
2. Alte Version wieder ausrollen: `deploy/swarm/update.sh --tag sha-<alt> --force`.
3. Wenn die neue Migration das Schema geändert hat und die alte Version damit nicht läuft: Sicherung in eine **neue, leere** Datenbank zurückspielen (`scripts/restore-db.sh /sicherung/… turaco_restore`), `settings.sh --set DB_NAME=turaco_restore`, dann `update.sh --tag sha-<alt> --force`. Migrationen laufen nur vorwärts.

## Sicherung

`scripts/backup-db.sh VERZEICHNIS` schreibt `turaco.dump` (pg_dump, Format custom). Das Passwort wird abgefragt oder aus `PGPASSWORD` gelesen.

## Noch nicht enthalten

Dateianhänge (braucht S3 oder Dateispeicher und ClamAV), Push-Benachrichtigungen und KI-Anbindung sind in diesem Stack ausgeschaltet. Es gibt nur den Weg über Docker Swarm: Ein Betrieb mit Docker Compose (ohne Swarm) ist noch nicht dabei.

## Fehlersuche

```sh
docker stack ps turaco --no-trunc
docker service logs --tail 100 turaco_backend
```
