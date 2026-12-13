# Operational decisions log

Short log of operational and process decisions (date, decision, reason). Architecture decisions are
ADRs in [decisions/](decisions/README.md); this file never replaces or duplicates them.

| Date | Decision | Reason |
| --- | --- | --- |
| 2026-12-05 | The three Codex review security fixes (`aafdb9e` board placement authorization, `9d5991b` per-ticket external push serialization, `c88497f` session cookie absolute lifetime) stay as merged on `main` on 2026-11-17; no re-merge or rework. Their red/green proof was executed against PostgreSQL 18.6 by reverting only the production files of each fix and re-running its regression tests (recorded in `BERICHT-FIXES.md`). | The fixes were already on `main` with green CI; only the executed red proof was missing. |
| 2026-12-13 | Dependabot PR #92 (Go modules) was merged. #90 (Pages actions) waits for Lino's approval, because merging it changes `.github/workflows/pages.yml` and therefore publishes the public website. #44 (TypeScript 7) stays deferred. | Pushes that deploy to a live system need approval; TypeScript 7.0.2 breaks the typecheck and `typescript-eslint` only allows TypeScript < 6.1. |
