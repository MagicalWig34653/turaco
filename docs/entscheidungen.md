# Operational decisions log

Short log of operational and process decisions (date, decision, reason). Architecture decisions are
ADRs in [decisions/](decisions/README.md); this file never replaces or duplicates them.

| Date | Decision | Reason |
| --- | --- | --- |
| 2026-12-05 | The three Codex review security fixes (`aafdb9e` board placement authorization, `9d5991b` per-ticket external push serialization, `c88497f` session cookie absolute lifetime) stay as merged on `main` on 2026-11-17; no re-merge or rework. Their red/green proof was executed against PostgreSQL 18.6 by reverting only the production files of each fix and re-running its regression tests (recorded in `BERICHT-FIXES.md`). | The fixes were already on `main` with green CI; only the executed red proof was missing. |
| 2026-12-20 | The Swarm operations files are a copy of Todolino's deploy branch with Turaco names (except `setup.sh`, rewritten as a menu); the `deploy` branch is generated from `main` and deploys nothing by itself. | Lino's correction of 2026-12-08: copy Todolino, adapt only names, image, port and own variables. |
| 2026-12-20 | The database stays PostgreSQL 18 (external); only its password and the SMTP/LDAP passwords are Swarm secrets; the app builds its URL from `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD_FILE`. | Turaco is built on PostgreSQL (constitution); a full URL in a secret hides non-secret values from `settings.sh`. |
| 2026-12-20 | No bootstrap token: the first sign-in of a new installation is a break-glass account that `setup.sh` creates. | The first administrator otherwise needs a directory, which a new server may not have yet. |
| 2026-12-20 | Publishing uses the three existing image packages; images are tested on both architectures and pushed as tested, then joined into one manifest. | No new packages without Lino's approval; what was tested is what is published. |
| 2026-12-20 | `setup.sh` warns, but does not refuse, when an installation would have no way to sign in (no emergency account, no directory). | The operator decides (product principle: notice instead of hard block); `setup.sh --reconfigure` is the way back in. |
| 2026-12-20 | `DB_SSLMODE` is an operator setting (`disable`, `prefer`, `require`, `verify-full`); the default stays `prefer`. | Keeps running installations unchanged; `verify-full` works with certificates of public authorities only, a private CA file is not mounted yet. |
| 2026-12-24 | TypeScript 7 (Dependabot #107, earlier #44) stays deferred; the frontend keeps TypeScript 5.9. The pull request stays open. | typescript-eslint 8.77.0 allows only TypeScript `<6.1.0` and the CI quality job fails; revisit when typescript-eslint supports TypeScript 7. |
| 2026-12-24 | For the directory status rule a Microsoft Entra sign-in link (`entra:<tenant>`) is not a directory identity. Every sync run re-evaluates all of its Users for deactivation instead of a one-time data migration. A User whose only identity is Entra can still be reactivated. | ADR-0035 point 7: the directory decides; unchanged entries are otherwise never re-evaluated. |
