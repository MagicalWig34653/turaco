# Documentation Map

Documentation is part of the product contract. Do not duplicate authoritative facts across files.

## Product
- [Vision](product/vision.md)
- [Roadmap](product/roadmap.md)
- [Implementation Plan](product/implementation-plan.md)
- [Current Implementation Status](product/current-status.md)
- [Brand Direction](product/branding.md)
- [Name Clearance](product/name-clearance.md)
- [Open-Source Strategy](product/open-source-strategy.md)
- [Module switches design](product/module-switches-design.md)

### Feature designs

Target designs with implementation notes; [current status](product/current-status.md) is authoritative for what exists.

- [F2 Work Foundation](product/f2-work-foundation-design.md)
- [F3 Requests](product/f3-requests-design.md)
- [F4 Inventory](product/f4-inventory-design.md)
- [F5 Service Desk](product/f5-service-desk-design.md)
- [F6 Endpoint Intelligence](product/f6-endpoint-intelligence-design.md)
- [F7 Infrastructure and Change](product/f7-infrastructure-change-design.md)
- [F8 Security and IT Briefing](product/f8-security-briefing-design.md)
- [F9 Software Lifecycle](product/f9-software-lifecycle-design.md)
- [F10 Remote Access](product/f10-remote-access-design.md)
- [F11 Workforce Presence](product/f11-workforce-presence-design.md)
- [F12 Turaco AI](product/f12-turaco-ai-design.md)
- [F13 Workbench Views](product/f13-workbench-views-design.md)
- [F14 Administration](product/f14-administration-design.md)
- [F15 Microsoft integration (Entra sign-in and Teams channel posts implemented; the rest planned)](product/f15-microsoft-integration-design.md)
- [F16 Location-scoped access (Assets, Tickets and Tasks implemented)](product/f16-location-scoped-access-design.md)
- [F17 SLA deadlines and time tracking (implemented: SLA, time entries, timer and effort report)](product/f17-sla-time-tracking-design.md)

## Architecture
- [Constitution](architecture/constitution.md)
- [System Architecture](architecture/system-architecture.md)
- [Module Boundaries](architecture/module-boundaries.md)
- [API and Event Conventions](architecture/api-events-conventions.md)
- [OpenAPI description](../api/openapi/openapi.yaml)

## Domain
- [Glossary](domain/glossary.md)
- [Core Data Model](domain/core-data-model.md)
- [State Machines](domain/state-machines.md)

## Workflows
- [Workflow index](workflows/README.md)

## Development
- [Definition of Done](development/definition-of-done.md)
- [Claude Code](development/claude-code.md)
- [AI Orchestration](development/ai-orchestration.md)
- [Context Management](development/context-management.md)
- [Optional Codex Review](development/codex-review.md)
- [Local Development](development/local-development.md)
- [Integration sandboxes and demo access](development/integration-sandboxes.md)
- [Lab services: Mailpit, Samba AD, Keycloak](development/lab-services.md)
- [Hospital IT simulation and usability test personas](development/simulation-hospital.md)
- [Load testing](development/load-testing.md)
- [UI design system](development/ui-design-system.md)
- [Brand assets](development/brand-assets.md)
- [Public Website Development](development/website.md)
- [Claude Code Cloud Development](development/cloud-development.md)
- [Repository Bootstrap](development/repository-bootstrap.md)
- [Domain Module Template](development/module-template.md)
- [JetBrains and Air](development/jetbrains.md)

## Security
- [Security Architecture](security/security-architecture.md)
- [Identity and Access Design (F1 completion)](security/identity-access-design.md)
- [Encryption](security/encryption.md)
- [Agent Boundaries](security/agent-boundaries.md)
- [Software Supply Chain](security/supply-chain.md)
- [Remote Access threat models](security/remote-access-threat-models.md)

## Operations
- [Installation](operations/installation.md)
- [Getting started as an administrator](operations/administrator-getting-started.md)
- [Deployment](operations/deployment.md)
- [Location-scoped access](operations/location-scoped-access.md)
- [Backup and Restore](operations/backup-restore.md)
- [Release](operations/release.md)
- [Colima on Apple Silicon](operations/local-colima.md)

## Integrations
- [LDAP/AD](integrations/ldap-ad.md)
- [LDAP/AD Directory Sync Design](integrations/ldap-ad-sync-design.md)
- [Intune](integrations/intune.md)
- [IntuneGet (Software Management Provider)](integrations/intuneget.md)
- [Intune Assignment Intelligence](integrations/intune-assignment-intelligence.md)
- [Autotask](integrations/autotask.md)
- [Advisory feeds (NVD, CISA KEV)](integrations/advisory-feeds.md)
- [Teams and Email](integrations/teams-email.md)

## Decisions
- [ADR index](decisions/README.md)
- [Operational decisions log](entscheidungen.md)

## Generated reference
- [Permissions](reference/permissions.md)
- [Events](reference/events.md)
- [Configuration](reference/configuration.md)
- [AI tools](reference/ai-tools.md)
