# F16 Location-Scoped Access — Feature Design

**Status:** Implemented for Assets, Tickets and Tasks (2026-10-13). Slices L-A (evaluator and model), L-B (assignment operations and guards), L-C (Location move guard), L-D (Tickets), L-E (Assets), L-G (Tasks) and L-F (access UI incl. effective-permissions view and "who has rights here") and the L-H seed (scoped site technicians) are implemented; the load-generator persona and the Playwright smoke test exist (a measured run is still open); the independent security reviews are done. `assets.*`, `tickets.*` and `tasks.*` are scopable; every other permission stays global. [Current status](current-status.md) is authoritative. Decision record: [ADR-0040](../decisions/ADR-0040-location-scoped-role-assignments.md).

**Product owner decision (fixed input):** rights are scoped to Sites through Role Assignments with a Location scope; a role applies only within a Location and its sub-Locations (the Location tree).

## Starting point (verified in the repository)

- `platform.role_assignments` (migration 000010, expiry 000067): `scope text NOT NULL DEFAULT 'global' CHECK (scope = 'global')`, partial unique index `(role_id, subject_type, subject_id, scope) WHERE revoked_at IS NULL`, subject `user` or `directory_group`. The evaluator (`authorization/roles/evaluator.go`, `grantsSQL`) and `Holders` filter `a.scope = 'global'`.
- `authorization.Principal` carries one flat `Permissions` set; `Has`/`HasAny`, `Require`/`RequireAny` gate routes. `Evaluator.RoleIDs` feeds role-subject Queue grants in Service Desk (`Memberships.RoleIDs`), and `Memberships.Permissions` checks that an assignee can still see a Ticket.
- Guards (`roles/guards.go`): grant ceiling, removal ceiling, role-holding rule, high-risk only by administrators, no self-assignment, dominance (R1), last administrator, local-account and external-ceiling exclusions in `reduce`.
- `organization.locations`: tree of kind `site` (root) and `area`, at most four levels, cycle and depth trigger, re-parenting through an Organization operation under an advisory lock; `organization.locations.manage` is `normal` risk.
- Objects with a Location: `servicedesk.tickets.affected_location_id` (snapshot of the affected person's primary Location, corrected by `POST /tickets/{id}/location`, partial index), `assets.assets.location_id` (no index), `infrastructure.buildings.site_location_id`, `inventory.warehouses.location_id`, presence entries, `organization.users.primary_location_id`. `platform.tasks` has no Location (context only).
- Query engine: modules pass a trusted `Visibility` fragment to `query.Run`; Saved Views, My Work, search (`platform/search` federation), AI tools and MCP all execute through module code as the caller.

## Decisions

### L1 Data model

Forward migration `000096_role_assignment_location_scope` (implemented in L-A):

- `ALTER TABLE platform.role_assignments` drop the `scope = 'global'` check; add `CHECK (scope IN ('global', 'location'))`.
- Add `scope_location_id uuid NULL` with `CHECK ((scope = 'location') = (scope_location_id IS NOT NULL))`. No foreign key into `organization` (cross-module, same rule as `queue_teams.team_id`); the role service validates the Location through `organization/public` (exists and active) inside the assignment transaction.
- Replace `role_assignments_active_unique` by a unique index on `(role_id, subject_type, subject_id, scope_location_id) NULLS NOT DISTINCT WHERE revoked_at IS NULL`. The same role may be assigned to one subject at several Locations and globally; effective rights are the union.
- Add `role_assignments_scope_location_idx ON (scope_location_id) WHERE revoked_at IS NULL AND scope_location_id IS NOT NULL` (holders at a Location, Location move check).
- Extend the trigger pattern of `role_assignments_admin_no_expiry`: the built-in administrator role is never location-scoped (defence in depth for the service check). Implemented as trigger `role_assignments_admin_global`, SQLSTATE `ACC02`.
- Existing rows remain `scope = 'global'`, `scope_location_id IS NULL`. No data rewrite.

`platform.role_assignments` remains the only grant table. No scope column is added to roles, Queue grants, View shares or pin rules.

### L2 Subtree semantics

- A scoped assignment at Location L applies to L and every descendant in the **current** tree. Areas created below L later are included; a sub-tree moved away from L stops being included on the next request.
- Expansion happens in the evaluator, per request (the evaluator has no cache today and keeps none): it collects the distinct `scope_location_id`s of the caller's active scoped assignments and calls `LocationTree.SubtreeIDs(ctx, rootIDs) ([]string, error)`, a new `organization/public` contract implemented with a recursive CTE in Organization's own repository (depth at most four). The result per permission is a sorted, de-duplicated id set.
- Inactive Locations stay in the tree and in the expanded set (deactivation does not orphan existing objects); the admin UI flags scoped assignments on inactive Locations. New objects cannot be placed on inactive Locations (existing Organization rule).
- Path or closure storage is not part of the contract. Organization may add an internal closure table later if the CTE becomes slow; consumers only see id sets.

### L3 Registry: scopable and global-only permissions

`permissions.Permission` gains `Scope string` (`global` default, `location`). The generated [permission reference](../reference/permissions.md) gets a Scope column. Registry tests: no `high`-risk permission is scopable; every scopable permission is listed in an adoption table with the module test that proves enforcement (L9).

| Wave | Scopable permissions | Object Location |
| --- | --- | --- |
| 1 (slice L-D) | `tickets.view`, `tickets.manage` | `tickets.affected_location_id` |
| 1 (slice L-E) | `assets.view`, `assets.manage` | `assets.location_id` |
| 2 (slice L-G) | `tasks.view`, `tasks.manage` | new `platform.tasks.location_id` (L8) |
| later, each by its own slice | candidates: `requests.view`, `requests.manage`, `endpoints.view`, `infrastructure.view`, `infrastructure.manage`, `inventory.view`, `inventory.manage`, `presence.view_availability` | to be defined per module (open question 9) |

Global-only by nature: every `platform.*`, `modules.manage`, `ai.*`, `integrations.*`, `organization.*`, `servicedesk.queues.manage`, `views.*`, `catalog.manage`, `products.*`, `knowledge.*`, `briefing.*`, every `*.approve`, every `high`-risk permission (including `remote_access.start_attended`), `tasks.work` (already personal: own and Team Tasks).

### L4 Evaluator semantics

- `grantsSQL` loads `scope` and `scope_location_id` for all active, unexpired assignments (global and location).
- `reduce` returns two structures from the same pass: the **global set** (permissions from global assignments, exactly today's behaviour) and the **scoped map** `permission -> root Location ids`, filled only for permissions whose registry scope is `location` and that the global set does not already contain. Global-only permissions reached only through a scoped assignment go into `inert` (reported by Explain, never effective). Local-account and external-ceiling exclusions run before both (a scope never widens anything).
- `authorization.Principal` gains `Scopes map[string]LocationScope`. `LocationScope{Global bool; Locations []string}` with `Allows(locationID string) bool` (empty id: true only when `Global`), `Any() bool` and `SQL(column string) (string, []any)` producing `TRUE`, `FALSE` or `<column> = ANY(?::uuid[])` for a module's trusted fragment. `Principal.ScopeOf(p)` returns `Global: true` when `Has(p)`, otherwise the expanded scoped set (possibly empty).
- `Has`, `HasAny`, `Require` and `RequireAny` are unchanged and mean "held globally". `RequireScoped(auth, perms...)` admits callers with `Has` or a non-empty `ScopeOf` for any of the permissions; it panics at construction when a permission is not registered or not scopable.
- **Deny by default:** no assignment, an expired one, a revoked one, an unknown Location, an object without Location for a scoped-only caller, and any module that has not adopted scope all mean no access.
- `Evaluator.RoleIDs` is replaced by `RoleGrants(ctx, userID) ([]RoleScope, error)` (`RoleID`, `Global bool`, `Locations []string` expanded) so modules with role-subject grants can scope them (L6). `Memberships.Permissions` becomes `AccessOf(ctx, userID)` returning the global set and the scoped map of any User, so assignee checks respect scope.
- `/me` returns `permissions` (global, unchanged) and `scopedPermissions: {permission: [locationId]}` (expanded set capped at the Location count); the frontend gates navigation on either.
- `Explain` reports per permission `scope: global` or `locations: [{rootLocationId, grantedBy: [assignmentId]}]`, plus `inert` per scoped assignment. The test "Explain equals Permissions" extends to the scoped map.

### L5 Guards with scope

"Actor covers (p, L)" means: the actor holds p globally, or p is scopable and L is in the actor's expanded set for p (L at or below one of the actor's scoped roots, hence the whole subtree of L is covered). "Actor covers (p, global)" means the actor holds p globally.

- **Grant ceiling (`AssignRole` at scope S):** the actor covers every permission of the role at S, scopable or not (global-only permissions must be held globally even though they are inert under S, so a later registry change cannot turn an inert grant into an uncovered one). 403 `access.grant_exceeds_holder`.
- **Role-holding rule:** the actor holds the role through a global assignment or an assignment at S or an ancestor of S.
- **Removal ceiling (`RevokeAssignment`, expiry change):** the actor covers every permission of the role at the assignment's scope.
- **Role permission edits** (`SetRolePermissions`, `CreateRole`, `DeleteRole`) affect every assignment of the role in every scope, so they keep comparing against the actor's **global** set (today's behaviour; unchanged code path).
- **Dominance (R1, account operations):** the actor dominates the target when for every target holding (p, global) the actor covers (p, global) and for every (p, locations) the target's expanded set is a subset of the actor's. Administrators dominate everyone, as today.
- **High-risk only by administrators**, **no self-assignment**, **last administrator** unchanged. New data rules, refused also for the CLI: the administrator role is global only (409 `access.admin_scope_global`); a scoped assignment to an external account is refused (409 `access.external_scope_unsupported`); the Location must exist and be active at assignment time (422 `access.scope_location_invalid`).
- **Separation of duties:** evaluated over the union of global and scoped permissions (conservative; open question 13).

### L6 Composition with Queue grants (Service Desk)

A caller's Ticket access is the union of these paths, resolved once per operation in the existing `access` object:

| Path | Applies to |
| --- | --- |
| Own-ticket rule (reporter, affected person) and Ticket participants | that Ticket, unchanged |
| User or Team Queue grant | whole Queue, unchanged |
| Role Queue grant through a **global** role assignment | whole Queue, unchanged |
| Role Queue grant through a **scoped** role assignment at L | Tickets of that Queue with `affected_location_id` in subtree(L) |
| `tickets.view`/`tickets.manage` global | every Queue, unchanged |
| `tickets.view`/`tickets.manage` scoped at L | Tickets of every Queue with `affected_location_id` in subtree(L) |

The row predicate becomes `queue_id = ANY(:wholeViewQueues) OR affected_location_id = ANY(:scopedViewLocs) OR (queue_id, scoped pair) ... OR own-ticket`. Scoped role Queue grants compile to at most 20 `(queue_id = ? AND affected_location_id = ANY(?))` disjuncts per caller; more answers `query.too_complex` and is logged (a real installation has a handful).

**Know vs work.**

- *Know* (row-specific disclosure of Queue, current number, assignee, routing Team, affected Location, patient impact) follows the row: a Ticket visible through any non-own path discloses its Queue. Queue metadata (names, prefixes, Queue picker, `queue` filter field) is known to a scoped `tickets.view` holder for every active Queue, like a global holder; counts per Queue are computed with the same row predicate, so they only ever count Tickets in scope. A filter on `affected_location` outside the caller's scope matches nothing and is indistinguishable from an empty Location (no oracle).
- *Work* (`canWork`): `work` or higher through a path that covers the Ticket's Queue **and** Location. Internal comments, lifecycle, assignment and priority follow `canWork`.
- *Assignee validity:* an assignee must be able to view the Ticket under their own scope (`AccessOf`), otherwise 422 `tickets.assignee_cannot_view`. When a Ticket's Location changes, an assignee who loses view is cleared (same rule as `MoveToQueue`) and told.
- *Location change* (`POST /tickets/{id}/location`): needs `canWork` on the Ticket, and a scoped-only caller may only set a Location inside their scope (403 `access.location_out_of_scope`); clearing the Location is refused for scoped-only callers.
- *Move between Queues:* unchanged rules, evaluated with the scoped paths (work in source, create in target).
- *Create:* intake is unchanged (`create` grants and public Queues); a scoped-only staff member creating a Ticket for someone else must set a Location in scope.

### L7 Assets

`assets.view` scoped: list, query, count, detail, search provider, relationship labels and Device links (Endpoints reading Asset names through `assets/public`) return only Assets with `location_id` in scope. `assets.manage` scoped: mutations need the Asset in scope; create and move need the target Location in scope; Assets without a Location are global-holder only. Assignment of an Asset to a User or Team does not change its Location. References from an in-scope object (Ticket affected Asset) to an out-of-scope Asset render as the neutral label `asset.other_location` without name, tag or serial. Index `assets.assets (location_id, id DESC) WHERE location_id IS NOT NULL` is added in the adoption slice.

### L8 Tasks (wave 2)

`platform.tasks` gains `location_id uuid NULL`. A module that creates a Task for a context (Ticket, Asset, Change, Request fulfillment) passes the context's Location at creation; the creator may set or change it through an explicit `SetTaskLocation` operation (audited, version-guarded). Context-free Tasks without Location are visible to scoped `tasks.view` holders only when assigned to them or their Teams (the existing `tasks.work` rule). Propagation of later context Location changes is not automatic in this design (open question 8).

### L9 Where scope is enforced

| Surface | Mechanism | Owner |
| --- | --- | --- |
| Route admission | `RequireScoped` (startup panic for non-scopable permissions) | platform |
| List, query, count, keyset cursors | module `Visibility` fragment built from `LocationScope.SQL` | module |
| Detail, mutations, abilities | module access object with `LocationScope.Allows` (404 for invisible, 403 for visible but not workable, as today) | module |
| Saved Views, System Views, Boards | execute through the module query endpoint as the viewer (ADR-0033) | inherits |
| My Work sources | module sources reuse the module predicate | inherits |
| Global search / Cmd+K | `platform/search` passes the Principal; providers use the module predicate | inherits |
| Turaco AI and MCP tools | call module services as the requesting User (ADR-0029) | inherits |
| Notifications | recipients chosen by relation (assignee, reporter, watcher) are unchanged; recipients chosen by permission (for example all workers of a Queue) are filtered per recipient with `AccessOf` before the intent is written; opening the link re-authorizes | module |
| Audit log | `platform.audit.view` and export stay global-only; object timelines built from audit follow object access | platform / module |
| Reports and counts | no separate report module; sidebar counts, Saved View counts and overviews use the module predicate (constitution rule 28) | module |
| Manager overview | `GET /tickets/overview` moves to `RequireScoped(tickets.view, tickets.manage)` and uses the L6 predicate; `GET /tasks/overview` follows in wave 2 | module |
| Relationships and audit resolvers | label resolvers call the module's scope-aware read; out-of-scope targets resolve to a neutral label | module |
| CSV exports of module lists | same predicate as the list | module |

The query engine is not given a Location concept: only the module knows the column and how scope combines with its other grants. Centralization lives in one helper type, one middleware, the evaluator and a shared test harness (`authorization/scopetest`) that every adopting module must run.

### L10 Location moves are access-relevant

Re-parenting a Location changes who can see what. Organization's `MoveLocation` operation:

- calls `roles` through a new narrow contract `ScopedAssignmentsAffectedBy` (active scoped assignments on the moved Location, its descendants, and the ancestors of its old and new position; as implemented, Organization passes the Location ids and ancestors common to both positions are left out, see [Slice L-C as implemented](#slice-l-c-as-implemented));
- when the count is non-zero, needs a platform administrator or the CLI (403 `organization.location_move_requires_administrator`); a dry-run response tells the UI whether an administrator is required and whether the caller may move (the count only to administrators, see [L-C follow-up fixes](#l-c-follow-up-fixes));
- audits `organization.location.moved` with old and new parent and `scopedAssignmentsAffected`, and notifies the other platform administrators (category `access`).

`organization.locations.manage` therefore cannot be used to pull another Site's area under one's own scoped Site. Creating a new area under a Location is not guarded (it is empty).

### L11 API

- `POST /role-assignments` body gains `scopeLocationId` (optional; absent means global). Assignment responses gain `scope` (`global` or `location`), `scopeLocationId`, `scopeLocationName` and `scopeLocationPath` (resolved names, `organization.view`).
- `GET /role-assignments` filter `scopeLocationId` (exact) and `scope`.
- `GET /users/{id}/effective-permissions` adds per permission `scope` and per scoped assignment `inertPermissions`.
- `GET /access/holders?permission=&locationId=` lists holders whose scope covers the Location (global holders plus scoped holders at the Location or an ancestor).
- `GET /me` adds `scopedPermissions`.
- OpenAPI and error codes are updated in the same slices.

### L12 Audit

- `authorization.role.assigned` and `authorization.role.assignment_revoked` metadata gain `scope` and `scopeLocationId`; expiry by `system:access-expiry` likewise.
- `organization.location.moved` gains `scopedAssignmentsAffected` (L10).
- A scope denial is not audited (consistent with other 403/404 answers), but the 404-for-invisible rule applies.
- `RoleChanged`/assignment events carry the scope so notifications to administrators can name the Location.

### L13 Performance

- Evaluator: one extra Organization query per request, only when the caller has scoped assignments; the subtree CTE is bounded by depth four. The expanded set is at most the number of Locations (hundreds in the largest known installation).
- Module predicates: `affected_location_id = ANY($1::uuid[])` uses `tickets_affected_location_idx`; Assets get `(location_id, id DESC)`. Composite `(queue_id, affected_location_id)` is added only if the load test shows a need.
- The load test (`docs/development/load-testing.md`) gets a scoped site lead persona with three Sites and 200 areas; acceptance: no p95 regression above 10 percent for Ticket query and My Work.

### L14 UI

- **Assignment dialog:** scope selector "All Locations" or "Location" with the Location tree picker (only Locations the actor covers for the role are selectable; the rest is shown disabled with the reason). When a scoped role contains global-only permissions, the dialog lists them as "has no effect at a Location" before saving. Default selection is none: the actor chooses explicitly.
- **Assignment lists** (role detail, User detail, Access page) show the scope as a Location path chip; a filter by Location.
- **Effective permissions view:** per permission "Everywhere" or the list of Location paths with the granting assignment; inert permissions shown separately; a "Location" filter answers "what may this person do at Site Nord".
- **Location detail:** "Who has rights here" (holders by Location) and a warning in the move dialog with the affected assignment count.
- **Frontend gates:** `hasPermission` keeps its global meaning; `hasPermissionAnywhere` is added for navigation of scope-adopting modules. All texts through i18n.

### L15 Test strategy

- **Evaluator unit and database tests:** global only (unchanged results for every existing fixture), scoped only, both, two scoped assignments of one role, Directory Group subject with scope, expired and revoked scoped assignments, inert global-only permissions, local-account and external exclusions with scope, Location moved between two calls, inactive Location, unknown Location id, randomized fixtures where Explain equals the evaluated set.
- **Guard matrix:** for each guard, actor global versus scoped at the same Location, at an ancestor, at a descendant, at a sibling, at another Site; global-only permission in the role; administrator role scoped (refused, also by the trigger); external subject scoped (refused); revocation by a narrower actor (refused); dominance with scoped targets.
- **Shared adversarial harness `authorization/scopetest`** run by every adopting module with fixtures Site A (with area A1), Site B, an unlocated object and a caller scoped at A: list, query, count, detail (404), by-reference lookup, search, My Work, overview counts, Saved View execution, AI tool, export, relationship labels, notification fan-out and every mutation must never touch B or the unlocated object; filters and sorts on Location, Queue and assignee must not reveal B (equal answers for "B with data" and "B empty"); keyset cursors from a global session replayed by the scoped caller do not leak; a cursor issued before a revocation returns nothing after it.
- **Composition:** role Queue grant through a scoped assignment; User Queue grant plus scoped `tickets.view` (union); assignee outside scope refused; Location change clears assignee; scoped worker setting a Location outside scope refused.
- **Fail-closed tests:** a module that has not adopted scope answers 403 for a caller with only scoped holdings; `RequireScoped` with a non-scopable permission panics; registry test for high-risk and adoption table.
- **Location move:** moving an area from Site B under Site A changes access on the next request; refused for a non-administrator when scoped assignments are affected; audit and notification written.
- **Migration test:** existing assignments keep identical effective permissions before and after.
- **Playwright smoke:** create a scoped assignment, sign in as the site lead, see only the Site's Tickets.

## Slice L-A as implemented

- **Registry and reference:** `permissions.Permission.Scope` (`global` when empty, `location`), `permissions.Scopable`, Scope column in the generated [permission reference](../reference/permissions.md). Every permission is `global`. The adoption table (`scopeAdoption` in `platform/authorization/scope_test.go`) is empty; the registry test fails for a scopable permission without an adoption entry or with high risk.
- **Location tree contract:** `roles.LocationTree.SubtreeIDs`, implemented by `organization/public.AuthorizationSubjects` over a recursive CTE in Organization's repository (depth bound eight, so corrupt cyclic data terminates and nodes beyond the bound are left out). `roles.GroupResolver` embeds `LocationTree`, so no evaluator can be built without it. Unknown and malformed ids contribute nothing; inactive Locations are included (L2).
- **Evaluator:** one query loads global and scoped assignments; `reduce` splits them as in L4. The tree is read only when the User has a scoped holding of a scopable permission, once per distinct set of scoped roots (one call for a User with one Site, however many roles or permissions). A tree error fails the request. Scoped assignments of an external account and of the built-in administrator role yield only inert entries. `Evaluator.Access` returns `authorization.Access{Permissions, Scopes}`; `Permissions`, `PermissionsIn`, `RoleIDs` and the guards' holdings read global assignments only, so Service Desk's role-subject Queue grants and every guard ignore scoped holdings until L-B and L-D adopt them. `RoleGrants` returns `[]RoleScope{RoleID, Global, Locations}`; `AccessOf` for Service Desk's `Memberships` is left to L-D.
- **Principal:** `Principal.Scopes`, `ScopeOf`, `HasAnywhere`; `LocationScope{Global, Locations}` with `Allows`, `Any` and `SQL(column)` producing `TRUE`, `FALSE` or `<column> = ANY(?::text[]::uuid[])` (the query engine's `?` convention; the column must be a plain or alias-qualified identifier, otherwise it panics). A `Global` flag inside `Scopes` is ignored: only `Permissions` grants globally.
- **Middleware:** `RequireScoped(auth, perms...)` panics at construction for an unregistered or non-scopable permission and admits a caller who holds one of them globally or at a non-empty Location set.
- **Session:** `SessionAuthenticator` uses `AccessLoader` (implemented by the evaluator) to fill `Principal.Scopes`; `GET /api/v1/auth/session` (the `/me` of this design) returns `scopedPermissions` (always an object). AI and MCP callers keep the global set only (fail closed until their tools adopt scope).
- **Explain:** `Explanation.Scoped` (`Name`, `Roots{RootLocationID, GrantedBy}`, expanded `Locations`), `Explanation.Inert` (`AssignmentID`, `Permissions`) and `RoleGrant.Scope`/`ScopeLocationID`. The effective-permissions HTTP response is unchanged until L-B.
- **Harness:** `platform/authorization/scopetest` (`Run`, `Subject`, optional `Mover`, `Surface`): list, count, detail, extra surfaces, oracle (more data at Site B or without Location changes nothing), mutations, Location moves; its own tests prove it catches each class of leak with an in-memory module.

## Slice L-B as implemented

No migration: the L-A schema (migration `000096`, trigger `role_assignments_admin_global`) suffices.

- **Location contract:** `roles.SubjectDirectory.LocationPaths(ids)` returns each known Location's path from its Site down to itself (`LocationRef{ID, Name, Active}`), implemented by `organization/public.AuthorizationSubjects` over an upward recursive CTE in Organization's repository (same depth bound as `SubtreeIDs`). It validates the scope Location, names it and yields the ancestors whose scoped assignments cover a Location.
- **`AssignRole`:** `AssignInput.ScopeLocationID` (empty is global). Data rules for every actor including the CLI: the built-in administrator role is never scoped (409 `access.admin_scope_global`; the trigger's `ACC02` maps to the same error), an external account receives no scoped assignment (409 `access.external_scope_unsupported`), the Location must exist and be active (422 `access.scope_location_invalid`; a malformed id is 400). Assignments on a Location deactivated later stay effective (L2).
- **Guards (L5):** the guards' `holdings` carry the global set, the expanded scoped set per permission and the expanded scope per role held only at Locations. Grant ceiling and removal ceiling compare at the assignment's scope (`covers(p, L)`: global, or scopable and L in the expanded set; global-only permissions globally); the role-holding rule accepts the role held globally or at L or an ancestor; role permission edits keep comparing against the global set, but a role held at any Location counts as held for the self-edit refusal. Dominance (R1) compares the target's global holdings globally and each scoped holding Location by Location.
- **Separation of duties:** assignment checks and the effective-permissions warnings use the union of global and scoped holdings (open question 13 default).
- **Expired replacement:** an expired, not yet revoked assignment at the same scope (`scope_location_id IS NOT DISTINCT FROM`) is revoked before the insert; the audit metadata names the scope.
- **Audit (L12):** `authorization.role.assigned` and `authorization.role.assignment_revoked` before/after states carry `scope` and, for a scoped assignment, `scopeLocationId`; `authorization.role.assignment_expired` (job and replacement) carries both in its metadata. There are no role-assignment domain events, so none carry the scope.
- **API (L11):** `POST /role-assignments` accepts `scopeLocationId`; assignment responses carry `scope`, `scopeLocationId` and, for callers with `organization.view`, `scopeLocationName`, `scopeLocationPath` and `scopeLocationActive`; `GET /role-assignments` filters by `scope` and exact `scopeLocationId`; `GET /users/{id}/effective-permissions` adds `scope` per permission, `scopedPermissions` (roots with granting assignments and the expanded set) and per role entry `scope`, `scopeLocationId` and `inertPermissions`; `GET /access/holders?locationId=` lists global holders plus scoped assignments at the Location or an ancestor (scoped assignments count only for a scopable permission); `GET /roles/{id}/members` returns `scope` and `scopeLocationIds` per member. OpenAPI is updated.
- **Review outcome items:** 1 dominance target side, 2 separation of duties, 3 `MembersOf` returns the scope and the setup-checklist roles count reads global assignments only, 4 expired scoped replacement, 5 more than `MaxScopedRoots` (1000) roots per permission or role are capped in id order and logged instead of failing the session, 6 the subtree walk logs when it reaches its depth bound, 7 `scopetest` gained the mixed callers (global view with manage at Site A; view at Site A with manage at Site B), an optional `Creator` (create at Site B and without Location refused), an inactive area and a moved area in the fixture (`Subject.Expand` and `Subject.MoveLocation`), `Surface.Count` checks, and `TestScopeAdoptionEntriesNameHarnessTests` (each `scopeAdoption` entry is `<file>:<TestName>` and that test calls `scopetest.Run`). `Principal.Scopes` stays exported; `make archcheck` refuses reading or setting it outside `platform/authorization`, the evaluator, authentication and `scopetest`.
- **Not in L-B:** a `turaco-admin` flag for scoped assignments (the CLI uses the same service and data rules when it gains one), the UI (L-F) and any scopable permission (L-D, L-E).

## Slice L-C as implemented

No migration. L-C contains the Location move guard (L10) and the six gates of the [L-B security review](#l-b-security-review-outcome-2026-10-12).

- **Contracts.** `roles.Guards` gains two reads in `roles/location_moves.go`: `ScopedAssignmentsAffectedBy(ctx, tx, locationIDs)` (active, unexpired scoped assignments at any of the ids) and `AdministratorUserIDs(ctx, tx)` (active, non-external holders of the built-in administrator role through a global assignment, directly or through a Directory Group; at most 500). Organization's `AccessGuards` port gains `ScopedAssignmentsAffectedBy`. Organization computes the affected Locations itself; the role service never reads the tree for this. `roles.SubjectDirectory` gains `LockLocationPath(ctx, tx, id)`, implemented by `organization/public.AuthorizationSubjects`: the shared form of Organization's Location tree advisory lock (moves, creations and (de)activations take it exclusively), `FOR SHARE` on the Location row, and the path read in the same transaction.
- **Move guard.** `MoveLocation` takes the tree lock, validates as before, then counts the active scoped assignments at the moved Location and its descendants and at the ancestors of the old or the new parent that are not ancestors of both. An assignment at a common ancestor covers the subtree before and after the move, so a move inside one scoped Site stays open to `organization.locations.manage`; the design text listed all ancestors. A non-zero count needs a platform administrator (checked with `Guards.IsAdministrator` inside the transaction) or a system actor such as the CLI, otherwise 403 `organization.location_move_requires_administrator`. A repository without guards refuses every move (`ErrNoGuards`, fail closed).
- **Dry run.** `POST /locations/{id}/move` accepts `dryRun: true` and answers `LocationMovePreview` (`scopedAssignmentsAffected`, `administratorRequired`, `allowed`) after every check of the move, without changing or auditing anything. As amended by the [follow-up fixes](#l-c-follow-up-fixes), the count is shown to platform administrators and the CLI only, and the dry run takes shared locks only; it names no assignment.
- **Audit and notification.** `organization.location.moved` metadata carries `scopedAssignmentsAffected` (also `0`). A guarded move publishes `ScopedLocationMoved` (payload `locationId`, `fromParentId`, `toParentId`, `scopedAssignmentsAffected`) next to `LocationChanged`; the outbox consumer `organization.notify-scoped-location-moved` in `turaco-worker` notifies every other active administrator (category `organization.scoped_location_moved`, link to the Location administration, dedupe per event and recipient). The actor is never notified.
- **Gate 1 (move race).** L-C is in place; `scopePrerequisites` in `platform/authorization/scope_test.go` names `TestLocationMoveGuard`, and the adoption check fails while it is missing. `AssignRole` and `RevokeAssignment` of a scoped assignment call `LockLocationPath` before any guard expands a scoped holding, so the Location coverage they decide on cannot change before they commit, a concurrent move waits for them and then counts them, and a concurrent deactivation waits as well.
- **Gate 2 (root cap).** A scoped assignment that would give the subject more than `MaxScopedRoots` (1000) distinct scope Locations is refused with 409 `access.scoped_roots_exceeded`: for a User over every active scoped assignment that reaches the User (directly and through Directory Groups), for a Directory Group over the group's own assignments. `Explain` lists only the roots that survive the evaluator's cut.
- **Gate 3 (dominance).** The guards' holdings carry the target's inert permissions; `dominates` requires the actor to hold each of them globally, as `checkGrant` does when handing them out. An inert holding of the actor does not count.
- **Gate 4 (Location oracle).** `AssignRole` runs the role-holding rule and the grant ceiling before it validates the scope Location (exists, active), using the path read under the lock; an actor who may not assign there gets 403, never 422.
- **Gate 5 (audit).** The `replaced_after_expiry` record carries `triggeredBy` (the actor reference of the operation that replaced it). Records of scoped assignments (`assigned`, `assignment_revoked`, `replaced_after_expiry`) carry `scopeLocationName` and `scopeLocationPath` (names from the Site down) as of the operation. The expiry job's own records keep the Location id only (the job has no Organization contract); the creation record holds the snapshot.
- **Gate 6 (scoped map unexported).** `Principal`'s scoped map is unexported: `WithScopes` stores a copy, `ScopeOf` reads one permission, `ScopedPermissions` names the non-empty holdings (the session response uses it). Positional literals, aliases and direct field access cannot reach the field, and reflection cannot set it (unexported fields are not settable); reflection can still read it, which is why the map is not a secret and no decision may rely on its hiddenness (authorization is decided by the evaluator and the backend, never by obscurity). archcheck restricts `WithScopes` and `Access.Scopes` to `platform/authorization`, the evaluator, authentication and `scopetest`.
- **Not in L-C:** the Location detail UI with the move warning and "who has rights here" (L-F), a `turaco-admin` move command, and any scopable permission (L-D, L-E).
- **Residual:** the root cap counts a Directory Group's own assignments only, not the union each member reaches through other groups; the evaluator's logged cut remains the backstop for that case.

## L-C follow-up fixes

Four low findings of the L-C review, fixed without a migration.

1. **Import lock order.** A Location import (preview and apply) took Location row locks (`updateLocationTx`) before a later row could take the tree lock (`createLocationTx`), the inverse of the move, which takes the tree lock and then the row. A concurrent move or (de)activation could deadlock with it. The import apply and its dry-run transaction now take the exclusive Location tree lock first, so the lock order is always tree, then Location row. Test: `TestLocationImportTakesTreeLockBeforeRowLocks` (deadlocks with the old order).
2. **Root cap race.** `requireScopedRootsBelowCap` counted the subject's roots without serialization, so two concurrent assignments of different roles (no role lock in common) could both pass at 999 roots. The check now takes a transaction advisory lock per subject (`roles.scoped_roots:<subject type>:<subject id>`) before it counts; the count is read afterwards under read committed. A User who reaches roots through Directory Groups is serialized per User, not against assignments written to the group itself (the group's own assignments take the group key); that case stays covered by the evaluator's logged cut (see Residual above). Test: `TestScopedRootCapCheckIsSerializedPerSubject`.
3. **Dry run exposure and blocking.** The move dry run returns `administratorRequired` and `allowed` to every caller with `organization.locations.manage` but `scopedAssignmentsAffected` only to a platform administrator or the CLI (the field is omitted otherwise), so a Location manager cannot probe how many scoped assignments exist where. The dry run takes the tree lock in shared mode and reads the Location without a row lock; the shared mode is the one scoped assignments and revocations hold, so a dry run never blocks them (before it took the exclusive lock and `FOR UPDATE`, so repeated dry runs could stall access administration). A concurrent real move still excludes it. Tests: `TestLocationMoveGuard`, `TestLocationMovePreviewDoesNotBlockScopedAssignments`.
4. **Move size limit.** A move that touches more than 10000 Locations (`application.MaxMoveAffectedLocations`, equal to the limit of `ScopedAssignmentsAffectedBy`) is refused before the guard is called with 409 `organization.location_move_too_large`, for the move and the dry run, instead of a 500. Test: `TestLocationMoveTooLarge`.

## Adopted defaults for the open questions

Until the product owner decides otherwise, the defaults stated in the open questions below apply and later slices implement them: 1 inert permissions allowed with a warning; 2 unlocated objects invisible to scoped-only holders; 3 scoped `tickets.view` holders know all active Queues; 4 no hand-over operation; 5 no delegated access administration; 6 remote access stays global-only; 7 no site-scoped audit reading; 8 Task Location is a snapshot; 9 wave-2 Location sources are decided per adoption slice; 10 Ticket Location only from `affected_location_id`; 11 `organization.users.manage` stays global-only; 12 Location moves affecting scoped assignments need a platform administrator; 13 separation-of-duties warnings over the union; 14 assignments on deactivated Locations stay effective and are flagged (L-A includes inactive Locations in the expanded set).

## Reused concepts

Role Assignment, Role, Role Template, the evaluator and its guards, Location tree and `organization/public`, Queue grants, query engine `Visibility`, Saved Views, My Work, `platform/search`, notifications, audit, `Explain`.

## New concepts

Location scope of a Role Assignment, permission registry scope (`global`/`location`), inert permission (a global-only permission reached only through a scoped assignment). Glossary entries are added with slice L-A.

## Slices

Each slice is one implementer; the order is a dependency chain with at most three in parallel.

| Slice | Content | Files (ownership) | Depends on |
| --- | --- | --- | --- |
| **L-A Evaluator and model** (implemented) | Migration (L1), `Permission.Scope` registry field (all `global`), docgen Scope column, `LocationTree.SubtreeIDs` in `organization/public`, evaluator load and reduce (L4), `Principal.Scopes`, `LocationScope`, `RequireScoped`, `RoleGrants`, `/me` `scopedPermissions`, Explain, `authorization/scopetest` harness, glossary. No scopable permission yet, so no behaviour change. | `platform/authorization/**`, `platform/permissions`, `organization/public` (new contract), migration | — |
| **L-B Assignment operations and guards** (implemented) | `AssignRole` with scope, guards (L5), data rules and trigger, audit (L12), holders by Location, list filters, effective-permissions API, OpenAPI, error codes | `platform/authorization/roles/**` (service, guards, access, transport), `docs/reference` | L-A |
| **L-C Location move guard** (implemented, with the L-B review gates) | `ScopedAssignmentsAffectedBy` contract, `MoveLocation` guard, dry run, audit, administrator notification | `modules/organization/**`, one read in `roles` | L-A (parallel to L-B; the `roles` read file is owned by L-C) |
| **L-D Service Desk adoption** | `tickets.view`/`tickets.manage` scopable; L6 composition in `access`, predicates, detail and mutations, assignee and Location rules, overview, search provider, My Work source, notification fan-out, harness run | `modules/servicedesk/**`, registry line | L-B |
| **L-E Assets adoption** | `assets.view`/`assets.manage` scopable; L7, index migration, `assets/public` reads, neutral labels, harness run | `modules/assets/**`, registry line, migration | L-B (parallel to L-D) |
| **L-F Access UI** | Assignment dialog scope picker, lists, effective-permissions view, Location detail holders and move warning, `hasPermissionAnywhere`, i18n, Playwright smoke | `frontend/src/modules/access/**`, `frontend/src/modules/organization/**` (Location detail), `frontend/src/modules/auth` (permission gates) | L-B, L-C (parallel to L-D and L-E) |
| **L-G Tasks adoption** | `platform.tasks.location_id`, creation from context in the creating modules, `SetTaskLocation`, `tasks.view`/`tasks.manage` scopable, tasks overview, harness run | `platform/workitems`, tasks module, call sites | L-D |
| **L-H Simulation, load test and docs** | Hospital seed assigns `it-site-lead` scoped per Site, load-test persona, operator guide, current-status | `backend/cmd/turaco-admin` seed, `docs/**` | L-D, L-E |

L-A and L-B need an Opus security review before merge; L-D and L-E need the adversarial harness green and a security review.

## Open questions

1. **Inert permissions:** a scoped assignment of a role that contains global-only permissions is allowed with a warning (default) — or refused so that roles intended for Sites are kept pure?
2. **Unlocated objects:** invisible to scoped-only holders (default) — or a shared "no Location" pool visible to every scoped holder of the permission?
3. **Queue knowledge of scoped holders:** all active Queues (default) — or only Queues where they hold a grant or in which in-scope Tickets exist?
4. **Cross-Site handover:** a scoped-only worker cannot set a Ticket's Location outside their scope (default). Is a "hand over to Site" operation (Location change plus unassign, without keeping access) wanted?
5. **Delegated access administration:** should a site lead assign roles within their Site? That needs a new non-high-risk permission (for example `platform.roles.assign_scoped`) that is itself scopable; out of this design.
6. **Scoped remote support:** `remote_access.start_attended` is high-risk and therefore global-only. Site-bound remote support would need a separate decision.
7. **Site-scoped audit reading** for site leads: audit events carry no Location; not in this design.
8. **Task Location propagation:** should a Task follow later Location changes of its context record (event-driven) or stay a snapshot (default)?
9. **Wave 2 Location sources:** Requests (requested-for User's primary Location snapshot?), Devices (linked Asset's Location?), Infrastructure (Building Site), Inventory (Warehouse Location), Presence (User primary Location).
10. **Ticket Location source:** only `affected_location_id` (default), or also the affected Asset's Location when the person has none?
11. **Organization data:** scoping `organization.users.manage` to Users whose primary Location is in scope (site-local account administration) is not in this design.
12. **Location moves:** require a platform administrator when scoped assignments are affected (default), or block such moves entirely and require revoke and re-assign?
13. **Separation of duties per scope:** warnings computed over the union (default) or only where scopes overlap?
14. **Inactive Locations:** scoped assignments on a deactivated Location stay effective and are flagged (default), or are revoked by an audited job?

## L-A security review outcome (2026-10-12)

The independent review found nothing exploitable today (no permission is scopable and the only assignment INSERT writes `global`). The following latent findings **must be fixed before any permission becomes scopable or any scoped assignment can be created**; they are binding acceptance criteria for L-B. All seven are addressed in L-B (see [Slice L-B as implemented](#slice-l-b-as-implemented)); L-B awaits its own security review.

1. **Dominance guard (R1) target side.** `roles/guards.go` compares the target's global holdings only; a target holding rights only at a Site would pass `RequireDominance`. The target's holdings must include scoped entries (permission plus roots), or the guard rejects targets with any scoped grant. A test must fail while the adoption table is non-empty and this is missing.
2. **Separation of duties.** `roles/assignments.go` builds the before/after sets from global permissions only; use the union of global and scoped holdings.
3. **`MembersOf` and the health roles count** list scoped holders without scope; filter to `scope='global'` or return the scope.
4. **Expired scoped replacement.** The expired-replacement UPDATE handles global assignments only; an expired scoped assignment would block re-creation.
5. **Scoped-root cap.** More than 1000 scoped roots makes `Access` fail the whole session; cap per permission and log instead.
6. **Depth bound.** Log when the subtree depth bound is reached (the tree is at most 4 levels deep, so valid data is never cut).
7. **`scopetest` gaps.** Add a mixed-scope caller (global View plus scoped Manage; View at A plus Manage at B), a create-into-Site-B and create-without-Location case, a fixture with an inactive and a moved Location, count checks on extra surfaces, and a check that every `scopeAdoption` entry names a real `scopetest.Run` test. Consider unexporting `Principal.Scopes` or adding an archcheck rule so modules must use `ScopeOf`.

## L-B security review outcome (2026-10-12)

Nothing is exploitable today (no permission is scopable). These latent findings are binding gates before any permission becomes scopable (L-C, L-D, L-E). All six are addressed with slice L-C (see [Slice L-C as implemented](#slice-l-c-as-implemented)); L-C awaits its own security review.

1. **L-C is a hard prerequisite.** Location moves are unguarded (`organization/repository/org_tree.go` re-parents without a scope check) and the assign path reads the Location and the actor's subtree outside the assignment transaction. L-C must land first; `scopeAdoption` must refuse entries while L-C is missing, and the assign path must take `FOR SHARE` on the Location (through the organization/public contract) inside the assignment transaction or re-validate after the insert.
2. **Scoped-root cap steering.** Roots are cut in Location id order (uuidv7, so the oldest Locations survive). Refuse at assign time any assignment that would push a subject past the cap (409), and make `Explain` list only roots that survive the cut.
3. **Dominance and inert permissions.** `dominates` must apply the same rule as `checkGrant` to inert permissions of the target's scoped assignments (an actor lacking a global-only permission X must not take over a target holding X in a scoped role).
4. **Location existence oracle.** Run the actor guards before the scope Location validation in `AssignRole`, so a `roles.manage` holder without `organization.view` cannot probe Location ids through 422 vs 403.
5. **Audit.** The `replaced_after_expiry` revocation records the triggering user in its metadata; snapshot the Location name and path in scoped assignment audit records so later moves stay explainable.
6. **archcheck hardening.** Unexport `Principal.Scopes` behind a constructor or accessor to remove alias, positional-literal and reflection bypasses of the syntactic rule.

## Slice L-E as implemented (2026-10-12)

`assets.view` and `assets.manage` are the first scopable permissions (registry `Scope: location`, adoption entry `wiring/assets_scope_test.go:TestAssetsLocationScope`, which runs the `scopetest` harness against the real service, a real Location tree and the global search provider). No migration was needed: `assets.assets` already has an index on `location_id` (`000069`).

- **Principal.** The Assets `Principal` keeps `View` and `Manage` as "held globally" and gains `ViewScope` and `ManageScope` (`ScopeOf` of the two permissions). `canView` is true for a global holder or anyone with a non-empty scope; `sees(location)` is global, or the Location is in the view or manage scope (manage implies view); an asset without Location is visible to global holders only.
- **Reads.** `List` adds `location_id = ANY(visible)` (`Filter.RestrictLocations`); `Query` passes the same predicate as the engine's visibility fragment, so the capped count agrees with the list; `Lookup` restricts the match in SQL, so an out-of-scope code answers exactly like an unknown one and the ambiguity check cannot reveal assets elsewhere; `Get` treats an out-of-scope asset like a missing one unless it is currently assigned to the caller (holder view, as before); the global search provider builds the same Principal. `my-assets` and `my-assets/shared` are unchanged.
- **Writes.** `Create` needs the manage scope to cover the asset's Location (no Location: global holders only). `Update`, `SetProvisioning` and `Transition` lock the asset first and decide in the same transaction: not visible, 404; visible but not manageable, 403. A move needs the manage scope at the target, clearing the Location is global-only. An assignment (user, Team or Location assignee) does not change the asset's Location.
- **Routes.** The read and write routes use `RequireScoped` (they panic at startup if the permission were not scopable).
- **Left for later and fail closed.** Other modules read Assets through `assets/public` after checking `assets.view` globally (`Principal.Has`), so a scoped holder gets no Asset names from Changes, Services, Endpoints or relationship labels until those readers adopt scope; the neutral label `asset.other_location` of design L7 is not built because no reader shows out-of-scope Assets yet. The web UI still hides Asset screens from callers who hold the permission only at a Location (L-F adds `hasPermissionAnywhere`). Ticket attach of a device keeps its own rule (assigned to the affected User or Location).
- **Security review of L-E (2026-10-12):** nothing exploitable. Accepted residuals, recorded here: (1) the uniqueness of asset tag and of product plus serial stays tenant-wide, so a scoped manager who creates or patches an asset gets `assets.conflict` exactly when the value exists anywhere, including Locations they cannot see; (2) a missing id and an out-of-scope id differ in timing (the write paths lock the row before deciding); (3) a scoped manager may assign an in-scope asset to a User or Location anywhere, because an assignment does not change the asset's Location and widens no visibility of other assets; (4) the Principal's scope is read once per request, so a Location re-parent is seen on the next request. `Principal.global()` also honours a `Global` scope entry so a caller built with scopes only behaves consistently.

## Slice L-D as implemented (2026-10-12)

`tickets.view` and `tickets.manage` are scopable (registry `Scope: location`, adoption entry `wiring/servicedesk_scope_test.go:TestServiceDeskLocationScope`, which runs the `scopetest` harness over the ticket query, its capped count, the legacy list, detail, a mutation and a Location change). A Ticket's scope Location is its **affected Location**. No migration.

- **Access object.** `access` gains `locView` and `locWork` (from `Principal.ViewScope`/`ManageScope`, set only for the permission the caller does not hold globally, never for external accounts). Ticket-level decisions use `viewT`, `workT`, `disclosedT` and `effT(p, ticket)`: the Queue-based paths plus "the Ticket's affected Location is in the scope" (an unlocated Ticket never matches a scope). Every single-Ticket path (detail, comments, lifecycle, assignment, priority, location, device, duplicates, related Tickets, change links, callbacks, participants, attachments, history, Time Tracking access, SLA visibility) goes through them.
- **Lists.** The ticket query engine (`QueryScoped`, used by the list, Saved Views, System Views and counts) ORs `t.affected_location_id = ANY(scope)` into the visibility predicate and into the routing and reference narrowing; the legacy list does the same (`Filter.LocationIDs`, `NarrowLocationIDs`). The sidebar count cache key includes the scoped Locations, so callers with the same Queues but different scopes never share a cached count. A scoped-only caller counts as a Ticket viewer (`anyViewT`).
- **Location changes.** A caller who works a Ticket only through a scoped `tickets.manage` may set its Location only inside the scope and cannot clear it (403 `access.location_out_of_scope`). A Location change clears an assignee who can no longer view the Ticket at its new Location (recorded in the history as `assigneeCleared`).
- **Assignees and mentions** must be able to view the Ticket at its Location: `assigneeMaySee` also consults the assignee's scoped holdings (optional `ScopedMemberships.TicketScopes`, implemented in the composition root over the evaluator).
- **Global search and attachments** build the Principal with the scopes; **System Views** and the legacy surfaces below do not.
- **Not scope-aware (fail closed, a scoped-only caller sees nothing there):** role Queue grants held through a scoped role assignment (inert: `RoleIDs` is global-only), Problems and Major Incident ticket lists and links (`ViewScope`/`CanViewTicket`/`VisibleTickets` stay Queue-based), the manager overview, the SLA report, My Work ticket sources, System Views for the sidebar, AI and MCP ticket tools, notification fan-out by permission and the Queue picker (Queue metadata is Queue-grant based). The web UI hides Ticket screens from callers who hold the permission only at a Location (L-F).
- **Creation.** Intake is unchanged; a scoped-only staff member cannot choose staff-only fields at creation (no Queue work), and the affected Location of a new Ticket is still the affected person's primary Location.

## Slice L-G as implemented (2026-10-13)

`tasks.view` and `tasks.manage` are scopable (adoption entry `wiring/tasks_scope_test.go:TestTasksLocationScope`). Migration `000103` adds `platform.tasks.location_id` (nullable, partial index).

- **Model.** `Task.LocationID`; `CreateInput.LocationID` (a Location-scoped manager must name a Location inside the scope; without a Location only the global holding creates); explicit `SetLocation` (`POST /tasks/{id}/location`, version guarded, audited `tasks.task.location_changed`): the caller must manage both the current and the new Location, a scoped manager cannot clear the Location (403 `access.location_out_of_scope`).
- **Access.** `canSee`: global `tasks.view`/`tasks.manage`, a scoped view or manage covering the task's Location, or `tasks.work` on an assigned task. `canWork`/manager-only operations (assign, unassign, edit, cancel, reopen, location) use `manages(task)`: global manage or a scoped manage covering the Location. A task without Location is for global holders and its assignees only.
- **Lists.** The task query engine (list, Saved Views, boards cards) ORs `location_id = ANY(scope)` into the "mine" visibility; the plain list and My Work run through the same engine and visibility predicate. Routes admit holders at a Location (`globalOrScoped`).
- **Context creators.** Ticket callback Tasks and SLA escalation Tasks are placed at the Ticket's affected Location at creation (`tasks/public` `CreateInput.LocationID`). Other creators (requests, Changes, recurrence) place no Location and later Location changes of the context record do not move a task (open question 8), so such tasks stay global-holder only.
- **Not scope-aware (fail closed):** the tasks overview, My Work (assigned tasks only, unchanged), board administration routes, Recurring Task Definitions, notification fan-out by permission.

## Security review of L-D and L-G (2026-10-13)

Independent read-only review of Tickets and Tasks. Tickets: no exploitable finding (no 404/403 existence oracle, SQL precedence and argument order correct, no cache key shared between callers: the sidebar count cache key includes the user id; the Location digest in `SidebarScope.Key` is an additional guard, and System Views are not built for scoped-only callers because the views package passes no scopes). Tasks: one exploitable over-grant, **fixed**: a holder with only a scoped `tasks.view` or `tasks.manage` and no `tasks.work` saw, through the list, query and board cards, every Task assigned to them or their Teams although detail answered 404; assigned Tasks now count only with `tasks.work` in the visibility predicate, the legacy list (`Mine.NoOwn`) and board membership (regression test `TestTasksScopedHolderWithoutWorkSeesNoAssignedTasks`). Also fixed: `principalOf` loads scoped holdings when either permission is not held globally (Time Tracking access of a global viewer with a scoped manage). Recorded as intended: a Ticket worked only through a scoped `tickets.manage` may be moved to a Queue the caller may create tickets in, as the design's move rule says (work in the source, create in the target); the assignee is cleared when they lose sight of it.

