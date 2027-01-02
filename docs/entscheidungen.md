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
| 2026-12-24 | Removing an Entra identity link (administration or CLI) goes through the shared session revocation: it ends the User's Entra sessions only, but all of the User's MCP grants. | A grant does not record the sign-in method it was approved with; consenting again is cheap, keeping a grant of a removed identity is not acceptable. |
| 2026-12-25 | `DB_SSLMODE` stays as a documented exception (rule `DB-TLS`) to the server template, which expects a database without TLS and has no such option. Behaviour is unchanged. | Decided by Lino (question CD69D3F7): the setting stays; it was added on purpose (entry of 2026-12-20). |
| 2026-12-25 | A half-written ticket report is kept in browser memory only, per signed-in user, until it is sent. It does not survive a page reload and is not written to browser storage. | It only has to survive a look at an article or a similar ticket; report text can be sensitive and must not stay on a shared computer. |
| 2026-12-25 | Dead-code cleanup also removes what became or already was unreachable beyond the card's list (`ai.WithAllowedClasses` and its context key, the load-test `OpInStage`, three unused test helpers). `NotConfigured`/`Fake` interface methods stay. | The card's check is `deadcode -test ./...` reporting only the interface methods; a context value without a reader is dead as well. |
| 2026-12-25 | The approval detail asks the backend whether the caller may read the subject (Change, Initiative, remote session) instead of checking permissions in the frontend; without access it shows an explanation. No read right is widened, also not for approvers of an already decided Initiative. | Approvers may read through the approval itself, which permissions cannot show; widening rights was out of scope. |
| 2026-12-25 | The remote session detail page has no route permission in the frontend any more (like the Change, Initiative and Deployment detail pages); the list and the navigation entry keep theirs. The backend alone decides who reads a session. | Approvers of a remote session hold `remote_access.admin`, which the route list did not include, so the link would have ended on the refusal page although the backend lets them read it. |
| 2026-12-25 | A ring Approval's page resolves its Deployment through `GET /deployment-ring-runs/{id}`. | The Approval's subject is the ring run, not the Deployment. The lookup follows the Deployment's read rule, so approvers gain no right; without it they read why they cannot open it. |
| 2026-12-25 | The request limit of the assistant (MCP) endpoints keeps its own counter under the existing `ip:` key namespace of `platform.auth_throttle` (suffix `\|mcp`); the table constraint is not widened by a migration. The limit itself is unchanged. | The former `mcp:` prefix was refused by the table, so no token could be issued. No schema change is needed, and sign-in attempts stay counted separately. |
| 2026-12-25 | The assistant names the records of the UI context to the model (type and id, in the system prompt of that turn, not stored in the transcript). The Ticket number is a UI label only and is never sent to the server. | Card A9E9D656: without the id the model cannot call a tool for the open Ticket; the scope rules (A11) stay unchanged and a client-supplied label must not reach the prompt. |
| 2026-12-25 | The plain ticket, task and My Work lists run through the query engine with a module-defined keyset (`query.Options.Keyset`): own order and cursor format, pages up to 200, no engine rate limit, for requesters and staff alike. The list SQL of both modules is removed (card 31E30850). | The two paths had to carry every visibility rule twice; API clients and the web client's report form (own open tickets, duplicate hints) read the plain lists, so their answers and cursors must not change; the ticket queue and task screens already used the engine. |
| 2026-12-25 | One sign-in form for directory and local accounts. With both enabled the form posts only to `POST /auth/login`; the server verifies an email address that is no directory account as a local account in the same request. Without a directory the form posts to `POST /auth/local-login` and asks for the email address. | Card B8D46C76: trying both endpoints from the browser would count one failed attempt twice and reach the lock early; email addresses are unique, so the server can tell the two apart (ADR-0034). |
| 2026-12-27 | The attempt limit of the first-administrator setup page keeps its own counter under the `ip:` key namespace of `platform.auth_throttle` (suffix `\|setup`), like the MCP limit of 2026-12-25; no migration. The limit is unchanged. | Card 3963A112: the former `setup:` prefix was refused by the table, so every setup attempt answered with an internal error. |
| 2026-12-27 | Retention of processed outbox events and read notifications is on by default (90 days, `OUTBOX_RETENTION_DAYS`, `NOTIFICATION_RETENTION_DAYS`; 0 keeps everything, otherwise 30 to 3650). Only `processed` events and read notifications are deleted; `pending`, `processing` and `failed` events, unread notifications and notifications with an open delivery stay. | Card 87AC43DB: without a default the tables grow without bound. The floor of 30 days protects reminders that use the stored notification as dedupe key (windows of up to 15 days). |
| 2026-12-29 | Pull request 121 is merged although a push to `main` that touches `docs/**` republishes the public website (GitHub Pages) and every push to `main` publishes the `:latest` images. No server is deployed. The approval covers this merge only. | Decided by Lino (card 98C4AAAC): publishing is not a server deploy, but a session asks before a merge that publishes. |

## 2026-12-26: Shared helpers for UUID checks, page limits and LIKE escaping

- Decision: one function each in `backend/internal/platform`: `uuidcheck.Valid`, `paging.Page.Normalize`, `database.EscapeLike`; HTTP list parameters go through `httpx.ParsePage`. Modules keep their own error codes and their `Page` name as an alias.
- Reason: dozens of identical copies (card 02CC469B).
- Kept differences, on purpose. Behavior is unchanged; anything not listed uses the shared rule.

UUID rules that differ from `uuidcheck.Valid` (all under `backend/internal`):

| Where | Rule |
|---|---|
| `uuidcheck.ValidLower`: sponsor list caller id (`organization/application/external_parties.go`), keyset cursor id (`platform/query/keyset.go`) | upper case is rejected |
| `uuidcheck.ValidLower` after lower-casing: CSV import, sponsor and person ids in `organization`, Entra ids (also `integrations/entra`), query engine filter values | either case is accepted, the stored or compared value is lower case |
| `uuid.Parse` in `platform/attachments/service.go` (owner and attachment id) | also accepts no hyphens, `urn:uuid:` and braces |
| `parseID` in `organization/repository` (length 36, then `pgtype.UUID.Scan`) | does not check which characters separate the groups |
| `parseUUID` in `integrations/ldap` | trims spaces first and returns lower case |
| Length of 36 only: location id (`tasks`), runbook step team (`knowledge`), outbox event id (`servicedesk`), subject, context and origin ids (`approvals`, `procurement`, `inventory`) | characters are not checked here |
| Search inside text (`platform/ai`), ring group name prefix (`integrations/intune`) | not a whole-value check |

Page size rules that differ from `paging.Page.Normalize` (default 50, maximum 200):

| Where | Rule |
|---|---|
| Audit list | a negative limit is rejected, not defaulted |
| Audit count | the caller must give a positive limit |
| Initiative items (`planning`) | default 100, maximum 200 |
| Task board cards | default 50, capped by the board's own `MaxCardsPerColumn` |
| Query engine and saved view lists | maximum 100 |
| Work item feed | maximum 100, a larger limit is rejected |
| Search | per source: default 5, maximum 10 |
| Relationships | default 100, maximum 500 |
| Lookups, batch jobs and provider calls | own constants next to the query |

## 2026-12-27: Ein Worker-Job räumt Sessions und Login-Sperrzähler auf

- Job `platform.authentication.purge` (stündlich) löscht widerrufene Sessions und solche nach Ende der Höchstlaufzeit, außerdem Sperrzähler nach 24 Stunden Ruhe. Laufende Sperren bleiben.
- Nur im Leerlauf abgelaufene Sessions bleiben bis zum Ende der Höchstlaufzeit. Grund: Sie sind schon unbrauchbar, und die Karte verlangt den Index auf `absolute_expires_at`.
- Das Nebenbei-Aufräumen beim Login ist entfernt. Grund: Es soll nur einen Weg geben. Läuft der Worker nicht, wachsen beide Tabellen.
| 2027-01-01 | Pull request 122 is merged only for its two database tests (AI start with module switches, setup page with the real grant operation) and one status sentence; `setup/handler.go` and the setup decision stay as merged by pull requests 128 and 129. | Card 3963A112, accepted by Lino: the fix itself was already on main, the tests were not. |

## 2027-01-01: Eine heikle Verteilung setzt nach einer Pause eine zweite Person fort

- Wer eine Verteilung mit hoher Auswirkung geplant hat (Besitzer, Ersteller, Bearbeiter, Einreicher, Terminierer), darf sie weder starten noch befördern noch fortsetzen, auch nicht nach der eigenen Pause (`ResumeDeployment`). Pausieren und Anhalten bleiben erlaubt.
- Grund: Lino, Karte 87647C58, 31.12.2026: „Ja, zweite Person nötig“.
- Das Zusammenführen von PR 134 ist freigegeben, obwohl dabei die `:latest`-Images und die öffentliche Website neu veröffentlicht werden (Lino, Frage E60C760F: „Ja, zusammenführen“). Kein Server-Deploy; die Freigabe gilt nur für diesen Merge.

## 2027-01-02: Die zuständige Person erfährt jede öffentliche Antwort anderer

- Öffentliche Antworten (meldende, betroffene oder externe Person, Kollege) erzeugen für die zuständige Person genau eine Meldung, nie für den Verfasser. Das Abbestellen als meldende Person gilt nicht für das eigene zugewiesene Ticket.
- Fristwarnungen prüfen die Sicht auf das Ticket (Warteschlange oder Standort), nicht nur auf die Warteschlange. Ohne jede Sicht bleibt die Meldung weiter aus, weil sie Nummer und Titel nennt.
- Grund: Karte A5721D11, Zuständige verpassten Meldungen zu ihrem Ticket.
