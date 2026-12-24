# Untangling analysis, 2026-12-25

Read-only maintenance round on `main` at `6aa7a17`. No code was changed. Method: `deadcode -test ./...`,
a code walk through the main user flows, and a search for duplicated rules. The app was not run, so light and
dark appearance were not looked at. Cards live on the Turaco board; this file is the record.

## Cleanup solutions (carded)

| Solution | Findings it resolves | Benefit | Risk | Tests | Visible change |
| --- | --- | --- | --- | --- | --- |
| Serve plain ticket and task lists through the query engine, delete the legacy SQL | `servicedesk/application/service.go` (list) next to `application/query.go`; `tasks/application/service.go` next to `application/query.go`; each path carries its own visibility predicate | one visibility rule per record type | medium (response shape, cursor) | scope tests in `wiring` and `repository`, plus an old-equals-new comparison first | none intended |
| One helper each for UUID validation, page limits and `LIKE` escaping in `platform` | about 43 UUID checks (two accept lowercase only), 19 `Page.Normalize`, 13 `parsePage`, 16 escapes | about 700 lines less | small to medium | table tests, module transport tests | none |
| Delete dead code | unreachable functions reported by `deadcode -test`; `tasksApi.myWork`; test-only `Service.Query` and `Service.Create`; `strPtr2` | less to read | small | `make check` | none |

## Later (not carded)

- MCP grant revocation is written several times; route it through one transaction helper.
- About 80 free-text validations around `safetext`; service desk picks multiline by comparing a field label.
- About 29 identical `publish` / `recordAudit` wrappers.
- Queue-based ticket visibility SQL is repeated in five repository files.
- The session revocation hook registry has one consumer that each binary registers itself.

## User flow findings

Carded: local accounts cannot sign in through the UI; approvers of changes, initiatives and remote access
sessions get no link to the subject; typed text is lost when reporting a ticket or putting one on hold.

Not carded, next round:

- Task detail keeps the old version after a conflict, so Retry cannot recover (`TaskDetailScreen.tsx`).
- The assignee picker shows at most 10 matches without saying so.
- Returning an asset has no confirmation.
- Request details link to assets the viewer may not open.
- Due tasks on a ticket show a dash for team owners.
- A priority change does not reload the ticket history.
- A task's Location can be set through the API only.

## Stale documentation noticed

`docs/product/current-status.md` still says there is no Teams admin UI, although `TeamsScreen.tsx` exists. The
board cards for the Teams UI and for scoped role assignments need the same check.

## Graph summary

No module boundary change is proposed; the duplication is inside modules and between a module's two list paths.
