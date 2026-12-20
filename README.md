# Turaco: Deploy-Branch

Dieser Branch enthält nur, was für den Betrieb auf einem Docker-Swarm-Server nötig ist: Einrichtung, Update und Einstellungen (`setup.sh`, `update.sh`, `settings.sh`), die Stack-Dateien, Sicherung/Wiederherstellung und die Betriebsanleitung. Der Quellcode liegt auf dem Branch `main` (https://github.com/MagicalWig34653/turaco).

**Dieser Branch wird automatisch erzeugt** (Workflow `deploy-branch.yml` auf `main`). Bitte hier nichts direkt ändern.

## Voraussetzungen

- Docker (Swarm), `curl`, `whiptail` (`apt install whiptail`)
- PostgreSQL 18 außerhalb des Stacks: leere Datenbank und Benutzer angelegt
- TLS-Proxy vor dem veröffentlichten Port (Standard 38090), z. B. Zoraxy

## Installation

```sh
git clone --branch deploy --depth 1 https://github.com/MagicalWig34653/turaco.git
cd turaco
deploy/swarm/setup.sh            # Menü; zum Ansehen ohne Änderung: deploy/swarm/setup.sh --dry-run
```

## Update, Einstellungen, Sicherung

```sh
git pull --ff-only
deploy/swarm/update.sh --dry-run   # zeigt neues Image und Änderungen
deploy/swarm/update.sh             # fragt nach, migriert, rollt aus
deploy/swarm/settings.sh           # Einstellungen ändern und anwenden
scripts/backup-db.sh NEUES_VERZEICHNIS
```

Alles Weitere, auch der Rückweg, steht in [docs/BETRIEB.md](docs/BETRIEB.md).
