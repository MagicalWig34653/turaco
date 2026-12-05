# Operational decisions log

Short log of operational and process decisions (date, decision, reason). Architecture decisions are
ADRs in [decisions/](decisions/README.md); this file never replaces or duplicates them.

| Date | Decision | Reason |
| --- | --- | --- |
| 2026-12-05 | The three Codex review security fixes (`aafdb9e` board placement authorization, `9d5991b` per-ticket external push serialization, `c88497f` session cookie absolute lifetime) stay as merged on `main` on 2026-11-17; no re-merge or rework. Their red/green proof was executed against PostgreSQL 18.6 by reverting only the production files of each fix and re-running its regression tests (recorded in `BERICHT-FIXES.md`). | The fixes were already on `main` with green CI; only the executed red proof was missing. |
