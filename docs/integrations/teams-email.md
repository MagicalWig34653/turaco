# Teams and Email Notifications

Domain modules never send SMTP/Teams messages directly. They emit events/notification intents consumed by the Notification service ([ADR-0024](../decisions/ADR-0024-outbox-dispatch-and-notifications.md)).

## Channels
- In-app (implemented, F2)
- HTML email (implemented, F2; below)
- Teams channel posts (implemented, F15 slice T-A; [below](#teams-channel-posts-t-a)). Personal cards through a Teams app and bot are planned, not implemented ([ADR-0036](../decisions/ADR-0036-microsoft-teams-integration.md), [F15 design](../product/f15-microsoft-integration-design.md#microsoft-teams))
- Webhook (not implemented)

Templates are tenant-brandable and localized. Delivery state/retries are separate from Ticket/Request state.

Teams is a user interaction/notification channel, never the authoritative source for Tickets, Tasks or Approvals.

## Categories

A notification category (`area.event`, for example `task.assigned`) is owned and registered by the module that creates it (`notifications.Registry`): name, owner, the English and German email texts and the link type with its in-app path. The platform has no knowledge of its producers; `turaco-api` and `turaco-worker` build the same registry from the modules' category lists. The frontend maps categories to localized texts and links in `app/notificationCategories.ts`.

## Email channel

Only `turaco-worker` sends email; `turaco-api` never talks to the relay. Email is disabled unless `SMTP_HOST` is set (see the generated [configuration reference](../reference/configuration.md): `SMTP_*`, `EMAIL_BASE_URL`, `EMAIL_DEFAULT_LOCALE`).

Flow:

1. A module event (for example `TaskAssigned`) is consumed by the outbox dispatcher, which creates the in-app notification in the claim transaction.
2. When the worker has email enabled and the recipient has not opted out of the category, the same transaction creates a `NotificationDelivery` (`channel=email`, unique per notification) and enqueues one `notifications.email.send` job.
3. The job claims the delivery, re-checks that the recipient is an active User with a primary email address and has not opted out, renders the message, sends it and marks the delivery `delivered`. A recipient who is no longer deliverable or who opted out meanwhile cancels the delivery (`cancelled`).
4. A transient failure (network, 4xx) returns the delivery to `pending` and the job is retried with back-off, at most 5 attempts; a permanent failure (5xx such as an unknown mailbox or bad credentials) or the last failed attempt ends it as `failed`. The in-app notification is unaffected by any email outcome.

Guarantees and limits:

- **At-least-once.** A crash after the relay accepted the message but before the status update sends it again on retry. Redelivery of the same event never creates a second delivery.
- **Transport security.** `SMTP_SECURITY=starttls` (default) refuses to continue when the relay does not offer STARTTLS and never sends credentials or messages before the upgrade; `tls` uses implicit TLS; `none` needs both `SMTP_ALLOW_PLAINTEXT=true` and `APP_ENV=development` (APP_ENV defaults to development, so the explicit opt-in is what protects a production deployment that forgot it). Certificates are always verified (`SMTP_CA_FILE` is added to the system pool). The relay password is read from `SMTP_PASSWORD_FILE` (a deployment secret) and never stored or logged.
- **Content.** Subject and bodies come from server-side templates in English and German (`EMAIL_DEFAULT_LOCALE`; recipients have no language setting yet). The only user-supplied text is a Task title, HTML-escaped; descriptions are never included. Control characters are removed from subjects (header injection), recipient addresses come only from Organization data and are validated.
- **Links** are built from `EMAIL_BASE_URL` and a known target type with a validated id.
- **Who is notified.** Task notifications carry the task title, so they are created only for active Users who hold `tasks.work`, `tasks.view` or `tasks.manage`: being a Team member without a task permission, or having created a task and later losing the permission, produces neither an in-app notification nor an email. An "assigned" notification for the same task is not repeated within one hour (assign/unassign cycles cannot flood an inbox). Titles, names and reasons may not contain control, bidirectional-override or invisible formatting characters (`platform/safetext`).
- **Retention.** Notifications keep the title they were created with until they are deleted (read ones after `NOTIFICATION_RETENTION_DAYS`, unread ones stay), so a User who later loses access to a task still sees the old title in their list (the link then gives 404). A retention job is a later obligation.
- **Preferences.** Users opt out per category (`/api/v1/notifications/preferences`); email is on by default.
- Not implemented: bounce handling, unsubscribe headers, digest emails, per-recipient language, tenant branding, delivery status UI or retention of old deliveries.

## Teams channel posts (T-A)

Optional module `teams` (default off). It posts announcements to Microsoft Teams channels through Power Automate Workflows webhooks ("Post to a channel when a webhook request is received"). Teams is a channel, never the record: the post names the category, the reference number and a link back to Turaco.

Setup:

1. In Teams create a workflow per channel with the webhook trigger and copy its URL. The URL is a bearer secret.
2. Write a secret file `{"infrastructure": "https://prod-12.westeurope.logic.azure.com:443/workflows/..."}` (key to URL; keys `[a-z0-9_-]`, hosts `*.logic.azure.com` or `*.api.powerplatform.com`) and set `TEAMS_CHANNEL_DESTINATIONS_FILE`, read-only in `turaco-worker` and `turaco-api` (the API reads only the keys). Outbound HTTPS is needed (`MICROSOFT_HTTP_PROXY`, `MICROSOFT_CA_FILE` apply).
3. Switch on the module Microsoft Teams (Administration > Modules; blocked until the file is set).
4. Add routes under Administration > Teams channels (`integrations.teams.manage`).

Flow: a Major Incident declared or updated (not an exercise) or a Change scheduled is an outbox event. A consumer of the producing module calls `PostToChannels` in the dispatcher's transaction, which creates one `NotificationDelivery` (`channel=teams_channel`, unique per destination and event id) and one `teams.channel_post` job per route, only while the module is on. The job claims the delivery, re-checks that the route still exists, renders the card (English or German by `EMAIL_DEFAULT_LOCALE`) and posts it. Statuses are the email ones plus `cancelled` reasons `route_removed` and `stale` (older than six hours); `last_error` holds a machine code (`rate_limited`, `http_503`, `http_404`, `network`), never provider text or a URL.

Rate limits: one destination receives at most 20 posts per minute; further posts wait (deferred 30 seconds, attempt refunded) until the window frees. An administrator can verify a destination with `POST /api/v1/integrations/teams/destinations/{key}/test-send` (button on `/admin/teams-channels`): one clearly marked reference-only test card, at most 5 per destination in 10 minutes, audited as `notifications.teams.test_sent`.

Content: category wording, reference number, link. Never titles, descriptions, names of people, devices or locations, because channel members need no Turaco access. The link needs a Turaco sign-in. Delivery is at-least-once. Health: check `teams` on `/admin/health` and `/admin/integrations` (module state, adapter mode, destinations, routes, failed and waiting deliveries). The adapter is verified against a fake HTTP transport only.

## Personal Teams cards (T-B)

Status: the delivery pipeline is implemented and tested against a Fake; the real adapter (Bot Connector) is **not built**, so personal cards are off in every installation (`teams.NotConfigured` is the only wired adapter, and the worker creates no delivery for it).

- **What is sent.** One card per notification of the categories `ticket.assigned`, `approval.requested` and `majorincident.update`: generic wording ("A ticket was assigned to you"), the reference number the recipient may know and a link back to Turaco. No title, description, name, device or location; the reference is taken from the part of the notification title before ` · ` and must look like a reference number, otherwise the delivery is cancelled with `no_reference`. The card has no buttons.
- **When a delivery exists.** In the same transaction as the in-app notification, when the Teams module is on, the adapter is configured, the category carries a card, the recipient has an enabled Entra identity link as an active internal User (`organization.external_identities`, provider `entra:<tenant>`; no matching by email or name) and has not opted out. The send job `teams.personal_send` (gated by the `teams` module switch like the channel post job) re-checks the opt-out and the identity, builds the card from the category registry and sends it through the `PersonalSender` port.
- **Statuses.** The same states and retries as email (`pending`, `sending`, `delivered`, `failed`, `cancelled`, five attempts). Cancel reasons: `recipient opted out`, `no_teams_identity`, `no_reference`, `recipient_unreachable` (app not installed or user unknown to Teams). A 429 honours `Retry-After`. Stored errors are machine codes.
- **Preferences.** `PUT /api/v1/notifications/preferences/{category}/teams` (own preference, only categories with a card); `GET /notifications/preferences` lists the `teams` channel for those categories; the notification settings show the extra toggle. The default is on.
- **Open for the real adapter:** registering the bot (Azure Bot resource) and the Teams app package, installing the app for recipients (Teams app setup policy or Graph `TeamsAppInstallation.ReadWriteForUser.All`), resolving the Teams user id of a recipient, token acquisition for the Bot Connector, `with_titles` content mode, and verification in a lab tenant. See the [design](../product/f15-microsoft-integration-design.md#teams).
- **Review outcome (2026-10-13):** nothing exploitable (the pipeline is dormant). Fixed: the identity lookup now also requires an employee account whose access has not expired; cards older than 24 hours are cancelled (`no_longer_current`), so a re-enabled module does not send old news; the delivery claim checks the channel, so an email job cannot claim a Teams delivery; stored errors are machine codes only. Binding for the real adapter: reject tenants other than the configured bot and Entra tenants (`ErrRecipientUnreachable`); carry the reference as a structured notification parameter instead of parsing it from the title (a future producer with a single-token title would otherwise leak it as the "reference"); consider skipping the card instead of failing the fan-out when the identity or module lookup errors.

