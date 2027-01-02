# F5 Service Desk and Knowledge — Feature Design

**Status:** Draft 2026-10-03. Decisions S1–S3 were not answered; the proposals below were adopted as defaults (the user asked to continue autonomously) and can be revised. Describes the target design; [current status](current-status.md) is authoritative for what is implemented. Related: [employee incident workflow](../workflows/employee-incident.md), [Autotask integration](../integrations/autotask.md), [state machines](../domain/state-machines.md), [F4 design](f4-inventory-design.md).

## Open decisions

- **S1 Autotask scope.** The plan ends F5 with an Autotask adapter. A native REST/webhook client needs a tenant, credentials and a sandbox to be verified; none exist here. Proposal: F5 builds the *internal* side (external-reference mapping table, an outbound port with a fake adapter, idempotent inbound update handling and observable sync state) and leaves the HTTP client behind the port as an explicit, documented stub until credentials are available.
- **S2 Device recognition.** Transparent device detection and the Device Context Snapshot need device observations (Intune, agent), which arrive in F6. Proposal: F5 lets the employee choose among the Assets assigned to them ("my equipment", F4) or "no specific device", stores that as a relationship, and snapshots the Asset's own fields (product, serial, tag, status) at creation. Probabilistic detection is F6.
- **S3 Ticket and Incident as one record.** The data model describes Ticket plus Incident. Proposal: one `tickets.tickets` table with a `kind` (`incident`, later `service_question`), because the lifecycle is shared and a second table would only duplicate it. Major Incidents and Problems are separate records that tickets link to.

## Scope (after the decisions)

1. **Tickets (incidents):** employee creation with almost no fields (what is wrong, optional device, optional free text), staff creation on behalf of someone, queues = Teams (replaced by Ticket Queues in F13 Q-C, see the [F13 design](f13-workbench-views-design.md)), priority derived from simple routing rules, assignment, public and internal comments, waiting reasons, resolve/close/reopen with reasons, notifications through the existing service, My Work integration.
2. **Known issues:** Major Incidents (lifecycle `identified → … → closed`), employee-facing banner and duplicate suppression with subscription instead of a new ticket.
3. **Knowledge:** Articles (`draft → published → retired`), visibility internal/employee, search, contextual suggestions while writing a ticket, draft suggestion from a resolved ticket.
4. **Problems and Known Errors:** Problem lifecycle with Known Error data (cause, workaround), linking tickets.
5. **Runbooks:** definitions with ordered steps that are instantiated as Tasks (reusing F2/F3 task creation) and tracked.
6. **Autotask:** per S1.

Each slice follows the F3/F4 pattern: design section, migration, application with explicit operations, audit, events, API, UI, tests, docs.

## Reused concepts

User, Team, Task/My Work, Notification, Approval (for runbook steps later), Asset (device choice), Audit, outbox events, permissions, i18n, the module and public-contract rules.

## New concepts

Ticket, Comment, Queue (a Team used for routing, no new table), Major Incident, Problem/Known Error, Knowledge Article, Runbook (definition and execution), External Reference.

## Modules and permissions

`servicedesk` (tickets, major incidents, problems), `knowledge` (articles, runbooks), `integrations/autotask` (adapter; platform must not import it). Permissions: `tickets.view`, `tickets.work`, `tickets.manage`, `majorincidents.manage`, `knowledge.view`, `knowledge.manage`, `runbooks.execute`. Employees need no role to create tickets or read their own (ownership rule, as for requests and equipment).

## Security notes

Ticket text is user-authored and untrusted (safetext, escaped rendering, no HTML). Internal comments are never returned to the reporter. Reporter and affected User are distinct fields. Autotask data keeps source and freshness and is never merged silently into platform-owned fields.

## ADR

None expected; the Autotask adapter follows the existing integration rules.

## Review outcomes and known limitations (part 1, 2026-10-03)

Fixed after the security review: a device can only be attached when the affected User holds it (staff included), so ticket handling cannot read arbitrary assets; a conversation is capped at 300 comments and the newest 500 comments or incident updates are returned; the queue and assignee are redacted in every employee response and cannot be probed through filters; linking a ticket to a Major Incident refuses closed tickets and tickets that belong to another incident and is audited on the ticket; following an incident takes no row lock; a published article's audience can only change through retire and publish; `tickets.manage` is now an elevated permission and also implies reading all tickets.

Accepted limitations:

- A ticket can be assigned to any active User; a User without ticket permissions would be notified but cannot open it. Assign only to people who work tickets.
- `majorincidents.manage` can link any open ticket to an incident without holding ticket permissions.
- Incident updates are fanned out to subscribers in chunks of 500 (each chunk continues in a follow-up event); subscribing is not audited (a personal preference).
- Roles that already granted `tickets.view` now read all tickets and internal comments; review role assignments when upgrading.
- There is no rate limit or idempotency key on ticket creation.

Database review fixes: a ticket links to one incident only (a repeated link is a no-op, moving it is refused); assigning the same values again changes nothing; visibility is checked before the version; canonical ids in audit and events; a "resolved" notification is dropped when the ticket was reopened meanwhile; suggestions match any word (`match=any`, ranked) while normal search needs all words; status and timestamp invariants are database constraints (migration 000034). Search returns one ranked page without a cursor.

## Part 2 status (2026-10-03)

Implemented: Problems and Known Errors, Runbooks with tracked executions, and the internal side of the Autotask integration (decision S1). Decision S3 holds: tickets and incidents are one `incident` kind. Not implemented: routing rules (staff set queue and priority by hand), the Autotask REST client and webhook, probabilistic device detection (F6).

### Review outcomes (part 2)

Fixed: a push that overlapped a change is detected in one statement and repeated through its own job; inbound events are claimed before they are applied; reopen, close and cancel are pushed; malformed ids on the sync state return 404; a duplicate external id fails permanently. Accepted: `problems.manage` also reads problems and linked ticket summaries; `knowledge.view` reads runbook executions; `runbooks.execute` effectively lets the executor create tasks for the teams named in a runbook (tasks are created by a system actor, correlated by `runbook:<execution>`); an execution whose tasks were all cancelled is reported as completed and does not return to running when a task is reopened; starting a runbook does not lock it against a concurrent deactivation; the inbound resolution text is English.

## Simulation round 3: history, duplicates, on-behalf and patient impact (2026-10-09)

- **Ticket history.** `GET /tickets/{id}/history` (people with view access in the Queue; others 404) derives the entries from the Ticket's audit events (no second record): `created`, `assigned`, `unassigned`, `reassigned`, `team_routed`, `status_changed`, `priority_changed`, `queue_moved` (which also clears the assignee when the assignee cannot see the target Queue) and `marked_duplicate`. Each entry has the actor, the time, the causing operation (`via`: for example `assigned`, `start`, `queue_moved`) and a reason (`POST .../assign` takes an optional `reason`; lifecycle reasons and move reason codes were already audited). Starting a ticket without an assignee assigns the actor (`via: start`); there is no automatic assignment by routing yet. Comments stay in their own list.
- **Duplicates.** `POST /tickets/{id}/duplicate` (`expectedVersion`, `duplicateOfTicketId`/`duplicateOfId` or `duplicateOfReference`, optional `reason`/`note`/`reasonCode`) is an explicit lifecycle operation: the duplicate moves from new/open/in progress/waiting to `cancelled` with statusReason `duplicate` and `duplicate_of_ticket_id`. Guards: work access in the duplicate's Queue, view access to the target (unknown and invisible are the same 404), the target is another ticket that is not cancelled and not itself a duplicate, and the marked ticket has no duplicates of its own (no chains; 409 `servicedesk.invalid_duplicate_target`). Audited as `servicedesk.ticket.marked_duplicate`, event `TicketStatusChanged`. The link is hidden from callers who cannot view the Ticket's Queue.
- **On behalf.** `affectedUserId` on `POST /tickets` was staff-only. Any active internal employee may now name another active internal employee (reporter stays the caller, affected is the colleague who then sees the ticket); external accounts neither raise tickets for others nor can be named; the audit event of creation carries `onBehalf`. The device must be one the affected person holds. People are found with `GET /people/lookup`.
- **Patient impact.** `impact` (`patient_care`, `blocked`, `impaired`, `request`; stored as `reported_impact` and returned as `impact`) and `patientImpact` on `POST /tickets` (report a problem); `patient_care` and `patientImpact: true` are the same signal, the other impacts never change the priority: an employee's ticket gets priority `high` instead of `normal` (a Queue default above high is kept, `urgent` and every other explicit priority stay staff decisions: an employee sending `priority` gets 403 as before). The flag is stored (`patient_impact`), shown to staff, filterable and in the creation audit metadata; staff who set a priority explicitly keep it.
- **Location.** `affected_location_id` snapshots the affected person's primary Location at creation (existing tickets were backfilled once) and drives the `location` ticket filter.

## Simulation round 4: abilities and shaped counts (2026-10-09)

- **Ticket abilities.** `GET /tickets/{id}` returns `abilities` (`comment`, `internalComment`, `assign`, `setPriority`, `transition`, `move`, `markDuplicate`), computed by `application.AbilitiesOf` from the same facts the operations enforce: the effective authority over the Ticket's Queue (global `tickets.view`/`tickets.manage` or a Queue grant, so a team that works its own Queue comments and assigns without any global ticket permission), the reporter/affected relation and the status (no comment, assignment or duplicate mark on a closed, cancelled or resolved Ticket). `allowedOperations` stays the list of lifecycle operations. The abilities drive the UI; every operation still authorizes by itself, and a test compares each ability with what the operation really answers.
- **No hidden counts.** `linkedTickets` of Major Incidents (list, detail) and Problems (list, detail) counts exactly the linked Tickets the reader may view (their Queue access, or reporter/affected), by the rule of `VisibleTickets`, computed in SQL by `TicketAccess.ViewScope` (all Queues, the viewable Queue ids and the user). A vendor-restricted reader therefore sees `0` where the list is empty. The briefing feed counts only for staff and stays unchanged.
- **Ticket problem links.** Staff with problem read permission and view access to the Ticket's Queue can read up to 20 linked Problems through `GET /tickets/{id}/problems`, regardless of status. The existing known-errors read uses the same Ticket visibility check. Requesters cannot read either list.
- **Affected Locations in public reads.** Major Incident list rows include named affected Organization Locations and `affectedLocationCount` for every signed-in reader. The list loads location ids once for the page and resolves names through the Organization contract. The banner, Overview placement and list show the names, an unavailable-name marker for unresolved Locations, or state that none were named. Declaration accepts up to 20 active `locationIds`, validated and committed in the incident transaction; later changes remain a separate versioned, audited management operation.

## Simulation round 4, second triage: location, mentions, Change links (2026-10-10)

- **Scheduled callback.** `POST /tickets/{id}/callback` creates a Task of the Tasks module whose context is the Ticket (`context_type` `ticket`, created through `tasks/public` in the same transaction as the audit event `servicedesk.ticket.callback_scheduled`); the Service Desk stores nothing of its own and the Ticket version does not change. The history entry (`callback_scheduled`) is derived from the audit event. The assignee defaults to the caller and must be an active User. An optional safe title (1–200 characters) defaults to `Callback <reference>` when empty. Staff can see live follow-up Tasks, their due dates and assignees on the Ticket detail; the shared Task also appears in My Work.
- **Affected location.** `affected_location_id` stays a snapshot of the affected person's primary Location at creation until staff correct it with the explicit operation `POST /tickets/{id}/location` (version-guarded, `abilities.setLocation`, audit action `servicedesk.ticket.location_changed`, history kind `location_changed`). The Location must be active (Organization work directory). The disclosure rule is unchanged: callers who may not know the Queue do not receive the location.
- **Mentions.** Only internal comments carry `mentionedUserIds` (stored in `ticket_comments.mentioned_user_ids`, migration 000073). The service keeps active people other than the author who may view the ticket's Queue (the same check as for assignees); the `TicketCommentAdded` payload carries the checked list and the consumer creates `ticket.mention` notifications (ticket reference and title only). Public comments cannot mention; public comment notifications are unchanged.
- **Change links.** The Service Desk owns the relationship triple `ticket RELATES_TO change` in the platform relationship graph and reads Change summaries through the Changes public reader (`changes/public`). Linking needs work access in the ticket's Queue and the right to read the Change; at most 25 per ticket. No new table, no change to the Change.
- **History ids.** One audit event can yield several history entries; the first keeps the event id, later ones get `<event id>:<n>`.
- **Resume.** `resume` assigns the actor when the ticket has no assignee, like `start`.

## Device correction and related tickets (2026-10-11)

`SetDevice` mirrors `SetLocation`: explicit, version-guarded, `abilities.setDevice`, audit `servicedesk.ticket.device_changed` (asset ids and references in the metadata) and a `device_changed` history entry. Create still requires a device the affected person holds; staff correct it afterwards with `assets.view`, because ticket handling must not become a way to read arbitrary assets for people without that permission. Related tickets reuse the `ticket RELATES_TO` relationship (target type `ticket`), stored once and read in both directions; duplicates are listed from `duplicate_of_ticket_id` and are not relationships.

## Waiting expected date (2026-10-11, migration 000085)

The explicit `POST /tickets/{id}/wait` accepts optional `expectedAt` (future RFC 3339 instant) alongside the closed waiting reason. The Ticket stores it as nullable `waiting_until`; a database CHECK permits it only in `waiting`, and every exit clears it. The Wait audit metadata and the staff history entry include the date. Ticket detail and the list status cell show it with the waiting reason. The date is an estimate, not a Task, due date, reminder or SLA; it creates no event or notification. Past dates receive 400.

## Requester follow and security due-task prompt (2026-10-11, migration 000089)

The reporter and affected User can read and change their own Ticket notification preference through `GET`, `POST` and `DELETE /tickets/{id}/follow`; other callers, including staff who are not requesters, receive 404. The absence of a preference means following, preserving notifications on existing Tickets. Unfollowing suppresses `ticket.comment` for public replies and `ticket.resolved` for that requester; internal notes and assignment events never enter the requester notification flow. The preference does not silence replies on a Ticket assigned to that person. The operation is idempotent, uses the existing notification categories, and audits a changed preference as `servicedesk.ticket.follow_changed`. It does not change the Ticket version. The Service Desk owns the small preference table; there is no new notification category or delivery system.

There is no Ticket security classification or affected-data field. The staff detail uses the existing Ticket Queue with key `security` as the current security-ticket signal. When a staff member may schedule a callback Task, it proposes the existing `POST /tickets/{id}/callback` operation with a data-protection assessment title and a suggested due time 72 hours after ticket creation. If that time has passed, staff must choose a future due time. The prompt never creates a Task itself and asks staff to assess whether personal data is affected. A dedicated classification and affected-data model would require a separate design; the Queue is an operational routing signal, not a legal finding.

## Queue routing rules (2026-10-12)

Product decision: declarative rules decide only the Queue of a new Ticket; no automatic assignment of people (round-robin or load based assignment is a later, separate decision).

- **Model** (`servicedesk.queue_routing_rules`, migration `000102`): an ordered list (`position`), each rule with a target Queue, a name, conditions and an `enabled` flag, versioned. Conditions are combined with AND: **keywords** (at most ten; the rule holds when any one appears in the title or description, compared with the same folding as the substring search: case and German umlauts ignored), **reported impact** (`patient_care|blocked|impaired|request`) and the **patient-impact flag**. At least one condition is required. The Ticket has no category or Asset-type intake field yet, so none exists as a condition; requester Team and Location are left out until a concrete need appears.
- **Evaluation** happens in `Create` only when nobody chose a Queue (neither `queueId` nor `queueKey`): the first enabled matching rule whose Queue is active and in routing mode `automatic` or `both` wins; a rule whose Queue no longer qualifies is skipped (intake never fails because of a rule); without a match the intake Queue applies. The create grant is not required for a routed Queue (that is what automatic routing is for); an explicit choice is never overridden. The created audit event carries `routedByRule`.
- **Operations** (all `servicedesk.queues.manage`, versioned, audited as `servicedesk.routing_rule.created|updated|deleted|reordered`): create (appends), update, delete (positions close up), reorder (the ids must list every rule exactly once) and a **test** that reports the rule and Queue a sample Ticket would get without creating anything. At most 100 rules; all changes serialize on one advisory lock.
- **UI**: administration page `/service-desk/routing-rules` (list with order, edit dialog, test box).
- **Not built**: conditions on category, Asset type, requester Team or Location; automatic assignment of people; routing of Tickets that other modules create with an explicit Queue key (they keep their key).

