import { useModules } from '../../platform/modules/ModulesProvider';
import { TicketTimePanel } from '../timetracking/TicketTimePanel';
import { AskTuraco } from '../ai/AiProvider';
import { useId, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import type { ApiError } from '../../platform/api/client';
import { asApiError, useAsync } from '../../platform/api/useAsync';
import { formatDateTime } from '../../platform/format/format';
import { useI18n } from '../../platform/i18n/I18nProvider';
import { translate, type MessageKey } from '../../platform/i18n/i18n';
import { Link } from '../../platform/router/Router';
import { useSession } from '../../platform/session/SessionProvider';
import { Alert, Badge } from '../../platform/ui/Alert';
import { errorMessageKey } from '../../platform/api/errorMessages';
import { ApiErrorAlert } from '../../platform/ui/ApiErrorAlert';
import { Button } from '../../platform/ui/Button';
import { DateTimeField } from '../../platform/ui/DateTimeField';
import { Checkbox, Select, TextArea } from '../../platform/ui/Field';
import { AttachmentsPanel } from '../../platform/attachments/AttachmentsPanel';
import { PageHeader } from '../../platform/ui/PageHeader';
import { Avatar, Card, Skeleton, StatusBadge, Tabs } from '../../platform/ui/Workspace';
import { useContextMenu } from '../../platform/ui/ContextMenu';
import { TableDate } from '../../platform/ui/TableDate';
import {
  appendWorkaround,
  clearSubmittedDraft,
  effectiveCommentKind,
  primaryTicketOperation,
  resolveAbilities,
} from './workspaceModel';
import { ReasonDialog } from '../../platform/ui/ReasonDialog';
import { Dialog } from '../../platform/ui/Dialog';
import { AssigneePicker, type Assignee } from '../tasks/AssigneePicker';
import { RemoteSupportGate, TicketRemoteSupport } from '../remoteaccess/RemoteSupportCard';
import { problemsApi } from '../problems/api';
import { incidentsApi } from '../incidents/api';
import { IncidentBadge } from '../incidents/IncidentsScreen';
import { notifySidebarChanged } from '../../platform/ui/views/api';
import { ticketQueuesApi, ticketsApi } from './api';
import { aliasList, canOfferMove, ticketQueueName } from './queueModel';
import { reportedImpactKey } from './impactModel';
import { organizationApi } from '../organization/api';
import { TicketMoveDialog } from './TicketMoveDialog';
import { TicketCallbackDialog } from './TicketCallbackDialog';
import { TicketDeviceDialog } from './TicketDeviceDialog';
import { TicketLocationDialog } from './TicketLocationDialog';
import { TicketRelatedCard } from './TicketRelatedCard';
import { TicketChangesCard } from './TicketChangesCard';
import { TicketParticipantsCard } from './TicketParticipantsCard';
import { dataProtectionDueValue, shouldSuggestDataProtectionTask } from './securityPromptModel';
import { MentionPicker } from './MentionPicker';
import {
  historyLocationIds,
  locationFromProfile,
  mentionIds,
  type Mentioned,
} from './ticketExtrasModel';
import { DuplicateDialog, LinkToDialog } from './LinkDialogs';
import {
  describeHistory,
  historyReason,
  isAssignmentEntry,
  mergeTimeline,
  viaKey,
} from './historyModel';
import { TicketStatusBadge } from './TicketsScreen';
import { priorities, waitingReasons, type TicketDetail, type TicketOperation } from './types';

const needsText: readonly string[] = ['wait', 'resolve', 'reopen', 'cancel'];

function AssignDialog({
  ticket,
  onClose,
  onDone,
}: {
  ticket: TicketDetail;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const { session } = useSession();
  const [mode, setMode] = useState<'user' | 'team'>('user');
  const [assignee, setAssignee] = useState<Assignee | null>(null);
  const [queue, setQueue] = useState<Assignee | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<ApiError | undefined>(undefined);
  const target = mode === 'user' ? assignee : queue;
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (!target) return;
    setBusy(true);
    setError(undefined);
    try {
      await ticketsApi.assign(
        ticket.id,
        ticket.version,
        mode === 'user' ? { assigneeId: target.id } : { queueTeamId: target.id },
      );
      onDone();
    } catch (cause) {
      setError(asApiError(cause));
      setBusy(false);
    }
  };
  return (
    <Dialog title={t('tickets.action.assign')} onClose={onClose}>
      <form className="form" onSubmit={(event) => void submit(event)}>
        {error ? <ApiErrorAlert error={error} /> : null}
        <fieldset className="assign-mode">
          <legend>{t('tickets.assign.mode')}</legend>
          <label>
            <input
              type="radio"
              name="assign-mode"
              checked={mode === 'user'}
              onChange={() => setMode('user')}
            />{' '}
            {t('tickets.assign.mode.user')}
          </label>
          <label>
            <input
              type="radio"
              name="assign-mode"
              checked={mode === 'team'}
              onChange={() => setMode('team')}
            />{' '}
            {t('tickets.assign.mode.team')}
          </label>
        </fieldset>
        {mode === 'user' ? (
          <>
            {session?.userId ? (
              <Button
                onClick={() =>
                  setAssignee({ id: session.userId, label: session.displayName ?? session.userId })
                }
              >
                {t('tickets.assign.toMe')}
              </Button>
            ) : null}
            {ticket.assigneeId && ticket.assigneeId !== session?.userId ? (
              <Alert kind="warning">{t('tickets.assign.heldByOther')}</Alert>
            ) : null}
            <AssigneePicker presenceHints type="user" value={assignee} onChange={setAssignee} />
          </>
        ) : (
          <AssigneePicker
            type="team"
            label={t('tickets.assign.queue')}
            hint={t('tickets.assign.queue.hint')}
            value={queue}
            onChange={setQueue}
          />
        )}
        <div className="dialog-actions">
          <Button onClick={onClose}>{t('action.cancel')}</Button>
          <Button type="submit" variant="primary" busy={busy} disabled={!target}>
            {t(mode === 'user' ? 'tickets.action.assign' : 'tickets.assign.moveToQueue')}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

/** The Major Incident this ticket is linked to, so staff see the wider outage context. */
function LinkedIncident({ id }: { id: string }) {
  const { t } = useI18n();
  const loaded = useAsync((signal) => incidentsApi.get(id, signal), [id]);
  return (
    <Card title={t('tickets.section.majorIncident')}>
      <h2>{t('tickets.section.majorIncident')}</h2>
      {loaded.error ? (
        <p className="incident-muted">{t('tickets.majorIncident.unavailable')}</p>
      ) : !loaded.data ? (
        <Skeleton lines={2} />
      ) : (
        <>
          <p>
            <span className="incident-reference">{loaded.data.reference}</span>{' '}
            <IncidentBadge status={loaded.data.status} />
          </p>
          <p>
            <Link to={`/incidents/${encodeURIComponent(loaded.data.id)}`}>{loaded.data.title}</Link>
          </p>
          <p className="incident-muted">
            {t('incidents.linked', { count: loaded.data.linkedTickets })}
          </p>
        </>
      )}
    </Card>
  );
}

function WaitDialog({
  ticket,
  onClose,
  onDone,
}: {
  ticket: TicketDetail;
  onClose: () => void;
  onDone: () => void;
}) {
  const { t } = useI18n();
  const [reason, setReason] = useState<string>('customer');
  const [note, setNote] = useState('');
  const [expected, setExpected] = useState('');
  const [visible, setVisible] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<ApiError | undefined>(undefined);
  const [failures, setFailures] = useState(0);
  // The ticket is on hold but the note is unsaved. It is not re-read until the dialog closes: a failing
  // read would replace the page and take the note with it.
  const noteFailed = failures > 0;
  const submit = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setError(undefined);
    // The note is a second call: once the hold has succeeded, a retry saves the note only.
    let held = noteFailed;
    try {
      if (!held) {
        await ticketsApi.operate(
          ticket.id,
          'wait',
          ticket.version,
          reason,
          expected ? new Date(expected).toISOString() : undefined,
        );
        held = true;
      }
      if (note.trim()) await ticketsApi.comment(ticket.id, note.trim(), !visible);
      onDone();
    } catch (cause) {
      setError(asApiError(cause));
      if (held) setFailures((n) => n + 1);
      setBusy(false);
    }
  };
  const unsaved = noteFailed && note.trim() !== '';
  return (
    <Dialog
      title={t('tickets.action.wait')}
      onClose={noteFailed ? onDone : onClose}
      keepOpen={unsaved}
    >
      <form className="form" onSubmit={(event) => void submit(event)}>
        {error && !noteFailed ? <ApiErrorAlert error={error} /> : null}
        {noteFailed ? (
          <Alert kind="error">
            <p>{t('tickets.wait.note.failed')}</p>
            {error ? <p>{t(errorMessageKey(error))}</p> : null}
            {failures > 1 ? (
              <p>{t('tickets.wait.note.failedAgain', { attempt: failures })}</p>
            ) : null}
          </Alert>
        ) : (
          <>
            <Select
              label={t('tickets.field.waitingReason')}
              value={reason}
              onChange={(event) => setReason(event.target.value)}
              options={waitingReasons.map((value) => ({
                value,
                label: t(`tickets.waiting.${value}`),
              }))}
            />
            <DateTimeField
              label={t('tickets.wait.expectedAt')}
              value={expected}
              onChange={setExpected}
              hint={t('tickets.wait.expectedAt.hint')}
            />
          </>
        )}
        <TextArea
          label={t(noteFailed ? 'tickets.wait.note.label' : 'tickets.wait.note')}
          {...(noteFailed ? {} : { hint: t('tickets.wait.note.hint') })}
          value={note}
          rows={3}
          maxLength={5000}
          onChange={(event) => setNote(event.target.value)}
        />
        {note.trim() ? (
          <Checkbox
            label={t('tickets.wait.note.visible')}
            checked={visible}
            onChange={(event) => setVisible(event.target.checked)}
          />
        ) : null}
        <div className="dialog-actions">
          <Button onClick={noteFailed ? onDone : onClose}>
            {t(
              unsaved ? 'tickets.wait.note.discard' : noteFailed ? 'action.close' : 'action.cancel',
            )}
          </Button>
          <Button type="submit" variant="primary" busy={busy} disabled={noteFailed && !note.trim()}>
            {t(noteFailed ? 'tickets.wait.note.save' : 'tickets.action.wait')}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}

export function TicketDetailScreen({ id }: { id: string }) {
  return <TicketWorkspace key={id} id={id} />;
}

function TicketWorkspace({ id }: { id: string }) {
  const { enabled } = useModules();
  const { t, locale } = useI18n();
  const { can, session } = useSession();
  const loaded = useAsync((signal) => ticketsApi.get(id, signal), [id]);
  const follow = useAsync(
    async (signal) =>
      loaded.data &&
      !!session?.userId &&
      (session.userId === loaded.data.reporterId || session.userId === loaded.data.affectedUserId)
        ? ticketsApi.following(id, signal)
        : null,
    [id, loaded.data?.id, session?.userId],
  );
  const securityTasks = useAsync(
    async (signal) =>
      loaded.data?.queue?.key === 'security' && loaded.data.abilities?.scheduleCallback
        ? ticketsApi.callbackTasks(id, signal)
        : null,
    [id, loaded.data?.queue?.key, loaded.data?.abilities?.scheduleCallback],
  );
  const staffReader = can('tickets.view') || can('tickets.manage');
  const problemReader = staffReader || can('problems.manage');
  const known = useAsync(
    async (signal) => (problemReader ? (await problemsApi.knownErrors(id, signal)).items : []),
    [id, problemReader],
  );
  const linkedProblems = useAsync(
    async (signal) => (problemReader ? (await problemsApi.ofTicket(id, signal)).items : []),
    [id, problemReader],
  );
  const sync = useAsync(
    async (signal) => (staffReader ? await ticketsApi.externalSync(id, signal) : null),
    [id, staffReader],
  );
  // Assignment and status changes with actor and reason; a failure only hides them.
  const history = useAsync(
    async (signal) => (staffReader ? await ticketsApi.history(id, signal) : null),
    [id, staffReader],
  );
  // The caller's level in the Ticket's Queue decides whether "Move to queue" is offered (the server still authorizes).
  const queues = useAsync(
    async (signal) => (staffReader ? (await ticketQueuesApi.list(false, signal)).items : []),
    [staffReader],
  );
  const locationId = loaded.data?.affectedLocationId ?? null;
  const location = useAsync(
    async (signal) => {
      if (!staffReader || !locationId) return null;
      try {
        return (await organizationApi.location(locationId, signal)).name;
      } catch {
        return null; // The name is a convenience; the ticket stays usable without it.
      }
    },
    [locationId, staffReader],
  );
  const historyLocations = historyLocationIds(history.data?.items);
  const historyLocationNames = useAsync(
    async (signal) => {
      const names: Record<string, string> = {};
      await Promise.all(
        historyLocations.map(async (locationId) => {
          try {
            names[locationId] = (await organizationApi.location(locationId, signal)).name;
          } catch {
            // The name is a convenience; the entry falls back to a neutral label.
          }
        }),
      );
      return names;
    },
    [historyLocations.join(',')],
  );
  const [retrying, setRetrying] = useState(false);
  const [mentions, setMentions] = useState<Mentioned[]>([]);
  const [dialog, setDialog] = useState<{
    kind:
      | 'text'
      | 'wait'
      | 'assign'
      | 'move'
      | 'location'
      | 'device'
      | 'callback'
      | 'securityTask'
      | 'linkProblem'
      | 'linkIncident'
      | 'duplicate';
    op?: TicketOperation;
  } | null>(null);
  const [taskRefresh, setTaskRefresh] = useState(0);
  const [busyOp, setBusyOp] = useState<string | null>(null);
  const [followBusy, setFollowBusy] = useState(false);
  const [actionError, setActionError] = useState<ApiError | undefined>(undefined);
  const [slaReason, setSlaReason] = useState('misclassified');
  const [slaExempting, setSlaExempting] = useState(false);
  const [drafts, setDrafts] = useState({ reply: '', internal: '' });
  const [view, setView] = useState('conversation');
  const [workaroundInserted, setWorkaroundInserted] = useState(false);
  const paneId = useId();
  const composer = useRef<HTMLFormElement>(null);
  const commentPending = useRef(false);
  const menu = useContextMenu();
  const [internalChoice, setInternalChoice] = useState(false);
  const [commenting, setCommenting] = useState(false);
  const [commentError, setCommentError] = useState<ApiError | undefined>(undefined);

  if (loaded.error) return <ApiErrorAlert error={loaded.error} onRetry={loaded.reload} />;
  const ticket = loaded.data;
  if (!ticket) {
    return (
      <div className="incident-loading">
        <Skeleton lines={2} />
        <div className="incident-grid">
          <Card>
            <Skeleton lines={8} />
          </Card>
          <Card>
            <Skeleton lines={6} />
          </Card>
        </div>
      </div>
    );
  }
  const manage = can('tickets.manage');
  const staff = manage || can('tickets.view');
  // A requester does not see who works the ticket when it sits in a desk they may not know: say that it is being
  // handled instead of "nobody yet" once work has started.
  const handledByTeam =
    !ticket.assigneeId && ['open', 'in_progress', 'waiting'].includes(ticket.status);
  const name = (key: string | null) =>
    key ? (ticket.names[key] ?? t('ticketWorkspace.unknownPerson')) : t('tickets.fact.unassigned');
  const assigneeText = handledByTeam ? t('tickets.fact.handledByTeam') : name(ticket.assigneeId);
  const done = () => {
    setDialog(null);
    setActionError(undefined);
    loaded.reload();
    history.reload();
    setTaskRefresh((n) => n + 1);
    securityTasks.reload();
  };
  const queueName = ticketQueueName(ticket);
  const aliases = aliasList(ticket);
  const impactKey = reportedImpactKey(ticket.impact, ticket.patientImpact);
  const queueLevel = queues.data?.find((queue) => queue.id === ticket.queueId)?.level;
  const isOwner =
    session?.userId === ticket.reporterId || session?.userId === ticket.affectedUserId;
  const securityTaskTitle = t('tickets.securityTaskTitle');
  const showSecurityPrompt = shouldSuggestDataProtectionTask(ticket, securityTasks.data?.items, [
    translate('en', 'tickets.securityTaskTitle'),
    translate('de', 'tickets.securityTaskTitle'),
  ]);
  const securityDue = dataProtectionDueValue(ticket.createdAt);
  const abilities = resolveAbilities(ticket.abilities, {
    manage,
    isOwner,
    open: ticket.status !== 'closed' && ticket.status !== 'cancelled',
    canMove:
      staffReader &&
      canOfferMove(ticket) &&
      (manage || queueLevel === 'work' || queueLevel === 'manage'),
  });
  const canSetDevice = abilities.setDevice && (can('assets.view') || can('assets.manage'));
  // A server that returns abilities already accounts for the Ticket state and Queue level.
  const canMove = abilities.move && canOfferMove(ticket);
  const mode = effectiveCommentKind(abilities, internalChoice);
  const internal = mode === 'internal';
  const comment = drafts[mode];
  const run = async (op: TicketOperation) => {
    setBusyOp(op);
    setActionError(undefined);
    try {
      await ticketsApi.operate(ticket.id, op, ticket.version);
      done();
    } catch (cause) {
      setActionError(asApiError(cause));
    } finally {
      setBusyOp(null);
    }
  };
  const start = (op: TicketOperation) => {
    if (op === 'wait') setDialog({ kind: 'wait' });
    else if (needsText.includes(op)) setDialog({ kind: 'text', op });
    else void run(op);
  };
  const submitComment = async (event: FormEvent) => {
    event.preventDefault();
    if (commentPending.current || !comment.trim()) return;
    commentPending.current = true;
    const submitted = comment;
    const submittedMode = mode;
    setCommenting(true);
    setCommentError(undefined);
    try {
      await ticketsApi.comment(ticket.id, comment.trim(), internal, mentionIds(mentions, internal));
      setDrafts((current) => clearSubmittedDraft(current, submittedMode, submitted));
      if (internal) setMentions([]);
      setWorkaroundInserted(false);
      loaded.reload();
    } catch (cause) {
      setCommentError(asApiError(cause));
    } finally {
      commentPending.current = false;
      setCommenting(false);
    }
  };
  const canComment = abilities.composer;
  const ops = abilities.transition ? (ticket.allowedOperations as TicketOperation[]) : [];
  const textKey = (op: TicketOperation) => `tickets.action.${op}` as MessageKey;
  const primaryOp = primaryTicketOperation(ops);
  // Waiting is an everyday action of the person working the ticket: a button of its own, not hidden under More.
  const showWaitButton = ops.includes('wait') && primaryOp !== 'wait';
  const focusComposer = () => {
    setView('conversation');
    window.requestAnimationFrame(() => composer.current?.querySelector('textarea')?.focus());
  };
  return (
    <div className="incident-workspace">
      <Link className="incident-back" to={staffReader ? '/service-desk' : '/support'}>
        ← {t('tickets.back')}
      </Link>
      <div className="incident-heading-meta">
        <span className="incident-reference">{ticket.reference}</span>
        {aliases.length > 0 ? (
          <span className="ticket-aliases" title={t('tickets.aliases.hint')}>
            {t('tickets.aliases.previously')}{' '}
            {aliases.map((alias, index) => (
              <span key={alias}>
                {index > 0 ? ', ' : ''}
                <span className="incident-reference">{alias}</span>
              </span>
            ))}
          </span>
        ) : null}
        <TicketStatusBadge status={ticket.status} />
        <StatusBadge
          tone={
            ticket.priority === 'urgent'
              ? 'danger'
              : ticket.priority === 'high'
                ? 'warning'
                : 'neutral'
          }
        >
          {t(`tickets.priority.${ticket.priority}`)}
        </StatusBadge>
        {ticket.patientImpact ? (
          <StatusBadge tone="warning">{t('tickets.patientImpact')}</StatusBadge>
        ) : null}
      </div>
      <PageHeader
        title={ticket.title}
        actions={<AskTuraco context={{ type: 'ticket', id, label: ticket.reference }} />}
      />
      <div className="incident-identities">
        <span>
          <Avatar name={name(ticket.reporterId)} />
          <span>
            <small>{t('tickets.fact.reporter')}</small>
            <strong>{name(ticket.reporterId)}</strong>
          </span>
        </span>
        <span>
          <Avatar name={ticket.assigneeId ? name(ticket.assigneeId) : null} />
          <span>
            <small>{t('tickets.fact.assignee')}</small>
            <strong>{assigneeText}</strong>
          </span>
        </span>
        <span className="incident-age">
          <span>
            <small>{t('tickets.fact.created')}</small>
            <TableDate value={ticket.createdAt} />
          </span>
        </span>
      </div>
      {enabled('timetracking') && (can('timetracking.log') || can('timetracking.manage')) ? (
        <TicketTimePanel ticketId={ticket.id} />
      ) : null}
      {enabled('sla') && staffReader && !isOwner && ticket.sla ? (
        <Card title={t('sla.clock.title')}>
          <h2>{t('sla.clock.title')}</h2>
          {ticket.sla.clocks.length === 0 ? <p>{t('sla.clock.notMeasured')}</p> : null}
          {ticket.sla.clocks.map((clock) => (
            <div key={clock.kind} className="ticket-sla-clock">
              <strong>{t(`sla.kind.${clock.kind}`)}</strong>{' '}
              <Badge>{t(`sla.clock.status.${clock.status}`)}</Badge>{' '}
              {clock.outcome ? <Badge>{t(`sla.clock.outcome.${clock.outcome}`)}</Badge> : null}
              {clock.status === 'running' &&
              clock.dueAt &&
              Date.parse(clock.dueAt) < Date.now() &&
              !clock.breachedAt ? (
                <Badge>{t('sla.clock.overdue')}</Badge>
              ) : null}
              <p>
                {clock.policyName} · {clock.targetMinutes} {t('sla.clock.minutes')} ·{' '}
                {t(`sla.clock.basis.${clock.timeBasis}`)}
              </p>
              {clock.calendarName ? <p>{clock.calendarName}</p> : null}
              {clock.dueAt ? (
                <p>
                  {t('sla.clock.due')}: {formatDateTime(locale, clock.dueAt)}
                </p>
              ) : null}
              {clock.status === 'running' || clock.status === 'paused' ? (
                <p>
                  {t('sla.clock.remaining')}: {Math.max(0, Math.ceil(clock.remainingSeconds / 60))}{' '}
                  {t('sla.clock.minutes')}
                </p>
              ) : null}
              {clock.pausedAt ? (
                <p>
                  {t('sla.clock.paused')}: {formatDateTime(locale, clock.pausedAt)}
                  {clock.pauseReason
                    ? ` · ${t(`sla.reason.${clock.pauseReason}` as MessageKey)}`
                    : ''}
                </p>
              ) : null}
              {clock.completedAt ? (
                <p>
                  {t('sla.clock.completed')}: {formatDateTime(locale, clock.completedAt)}
                </p>
              ) : null}
              {clock.warnedAt ? (
                <p>
                  {t('sla.clock.warned')}: {formatDateTime(locale, clock.warnedAt)}
                </p>
              ) : null}
              {clock.breachedAt ? (
                <p>
                  {t('sla.clock.breached')}: {formatDateTime(locale, clock.breachedAt)}
                </p>
              ) : null}
            </div>
          ))}
          {ticket.abilities?.exemptSla ? (
            <div className="form">
              <Select
                label={t('sla.clock.exemptReason')}
                value={slaReason}
                onChange={(event) => setSlaReason(event.target.value)}
                options={(
                  ['misclassified', 'duplicate_of_major_incident', 'test_ticket', 'other'] as const
                ).map((value) => ({ value, label: t(`sla.clock.exempt.${value}`) }))}
              />
              <Button
                busy={slaExempting}
                onClick={() => {
                  setSlaExempting(true);
                  void ticketsApi
                    .exemptSla(ticket.id, ticket.version, slaReason)
                    .then(done, (cause: unknown) => setActionError(asApiError(cause)))
                    .finally(() => setSlaExempting(false));
                }}
              >
                {t('sla.clock.exemptAction')}
              </Button>
            </div>
          ) : null}
        </Card>
      ) : null}
      {menu.menu}
      {actionError ? <ApiErrorAlert error={actionError} onRetry={loaded.reload} /> : null}
      <div className="incident-mobile-tabs">
        <Tabs
          idPrefix={paneId}
          active={view}
          onChange={setView}
          items={[
            { id: 'conversation', label: t('tickets.section.conversation') },
            { id: 'context', label: t('tickets.context') },
          ]}
        />
      </div>
      <div className={`incident-grid incident-view-${view}`}>
        <div
          className="incident-conversation"
          role="tabpanel"
          aria-labelledby={`${paneId}-tab-conversation`}
          id={`${paneId}-panel-conversation`}
        >
          <Card className="incident-thread" title={t('tickets.section.conversation')}>
            <header className="incident-section-head">
              <h2>{t('tickets.section.conversation')}</h2>
              <span className="incident-count">{ticket.comments.length}</span>
            </header>
            <ol className="incident-timeline">
              <li className="incident-event">
                <Avatar name={name(ticket.reporterId)} />
                <div className="incident-event-body">
                  <header>
                    <strong>{name(ticket.reporterId)}</strong>
                    <TableDate value={ticket.createdAt} />
                  </header>
                  <span className="incident-event-label">{t('tickets.field.description')}</span>
                  <p className="preline">
                    {ticket.description || t('ticketWorkspace.noDescription')}
                  </p>
                </div>
              </li>
              {mergeTimeline(ticket.comments, history.data?.items).map((item) => {
                if (item.type === 'history') {
                  const entry = item.entry;
                  const historyName = (key: string | null | undefined) =>
                    key
                      ? (historyLocationNames.data?.[key] ??
                        (historyLocations.includes(key)
                          ? t('ticketLocation.unknown')
                          : undefined) ??
                        history.data?.names?.[key] ??
                        ticket.names[key] ??
                        t('ticketWorkspace.unknownPerson'))
                      : '';
                  const text = describeHistory(
                    entry,
                    historyName,
                    (kind, value) =>
                      t(
                        (kind === 'status'
                          ? `tickets.status.${value}`
                          : `tickets.priority.${value}`) as MessageKey,
                      ),
                    (iso) => formatDateTime(locale, iso),
                  );
                  const via = viaKey(entry.via);
                  const reason = historyReason(entry);
                  return (
                    <li
                      key={`h-${entry.id}-${entry.kind}`}
                      className={`incident-event ticket-history ${isAssignmentEntry(entry) ? 'ticket-history-assignment' : ''}`}
                    >
                      <Avatar name={entry.actorId ? historyName(entry.actorId) : null} />
                      <div className="incident-event-body">
                        <header>
                          <strong>
                            {entry.actorId ? historyName(entry.actorId) : t('ticketHistory.system')}
                          </strong>
                          <TableDate value={entry.at} />
                        </header>
                        <p>{t(text.key, text.params)}</p>
                        {via ? <small className="incident-muted">{t(via)}</small> : null}
                        {reason ? (
                          <p className="preline ticket-history-reason">
                            <span className="incident-event-label">
                              {t(
                                reason.kind === 'waiting'
                                  ? 'ticketHistory.waitingFor'
                                  : 'ticketHistory.reason',
                              )}
                            </span>{' '}
                            {reason.kind === 'text' ? reason.text : t(reason.key)}
                          </p>
                        ) : null}
                        {entry.expectedAt ? (
                          <p>
                            {t('tickets.wait.expectedAt')}:{' '}
                            {formatDateTime(locale, entry.expectedAt)}
                          </p>
                        ) : null}
                      </div>
                    </li>
                  );
                }
                const c = item.comment;
                return (
                  <li
                    key={c.id}
                    className={`incident-event ${c.internal ? 'incident-event-internal' : ''}`}
                  >
                    <Avatar name={name(c.authorId)} />
                    <div className="incident-event-body">
                      <header>
                        <strong>{name(c.authorId)}</strong>
                        <TableDate value={c.createdAt} />
                      </header>
                      <span className="incident-event-label">
                        {c.internal ? (
                          <StatusBadge tone="warning">{t('tickets.comment.internal')}</StatusBadge>
                        ) : (
                          t('ticketWorkspace.reply')
                        )}
                      </span>
                      <p className="preline">{c.body}</p>
                      {c.mentionedUserIds && c.mentionedUserIds.length > 0 ? (
                        <p className="field-hint ticket-mentions">
                          {t('ticketMention.mentioned', {
                            names: c.mentionedUserIds
                              .map(
                                (userId) =>
                                  `@${ticket.names[userId] ?? t('ticketWorkspace.unknownPerson')}`,
                              )
                              .join(', '),
                          })}
                        </p>
                      ) : null}
                    </div>
                  </li>
                );
              })}
            </ol>
            {ticket.resolution ? (
              <section className="incident-resolution">
                <StatusBadge tone="success">{t('tickets.fact.resolution')}</StatusBadge>
                <p className="preline">{ticket.resolution}</p>
                {can('knowledge.manage') ? (
                  <Link
                    to={`/knowledge/new?title=${encodeURIComponent(ticket.title)}&body=${encodeURIComponent(ticket.resolution)}`}
                  >
                    {t('tickets.action.makeArticle')} →
                  </Link>
                ) : null}
              </section>
            ) : null}
            {canComment ? (
              <form
                ref={composer}
                className={`form incident-composer ${internal ? 'incident-composer-internal' : ''}`}
                onSubmit={(event) => void submitComment(event)}
              >
                {abilities.canChooseKind ? (
                  <div
                    className="incident-composer-mode"
                    role="group"
                    aria-label={t('tickets.comment.label')}
                  >
                    <Button
                      disabled={commenting}
                      aria-pressed={!internal}
                      onClick={() => setInternalChoice(false)}
                    >
                      {t('ticketWorkspace.reply')}
                    </Button>
                    <Button
                      disabled={commenting}
                      aria-pressed={internal}
                      onClick={() => setInternalChoice(true)}
                    >
                      {t('ticketWorkspace.internalNote')}
                    </Button>
                  </div>
                ) : null}
                {commentError ? <ApiErrorAlert error={commentError} /> : null}
                {workaroundInserted && comment.trim() ? (
                  <Alert kind="info">
                    {t(
                      internal
                        ? 'ticketWorkspace.workaroundInsertedInternal'
                        : 'ticketWorkspace.workaroundInsertedPublic',
                    )}
                  </Alert>
                ) : null}
                {internal && staffReader ? (
                  <MentionPicker value={mentions} onChange={setMentions} disabled={commenting} />
                ) : null}
                <TextArea
                  label={t(internal ? 'ticketWorkspace.internalNote' : 'tickets.comment.label')}
                  hint={t(
                    internal ? 'tickets.comment.internalOnly.hint' : 'ticketWorkspace.replyHint',
                  )}
                  value={comment}
                  rows={5}
                  maxLength={5000}
                  onChange={(event) => setDrafts({ ...drafts, [mode]: event.target.value })}
                />
                <div className="incident-composer-footer">
                  <span>{t('ticketWorkspace.draftHint')}</span>
                  <Button
                    type="submit"
                    variant="primary"
                    busy={commenting}
                    disabled={!comment.trim()}
                  >
                    {t(internal ? 'ticketWorkspace.saveNote' : 'ticketWorkspace.sendReply')}
                  </Button>
                </div>
              </form>
            ) : null}
          </Card>
        </div>
        <aside
          className="incident-context"
          role="tabpanel"
          aria-labelledby={`${paneId}-tab-context`}
          id={`${paneId}-panel-context`}
          aria-label={t('tickets.context')}
        >
          <Card className="incident-actions" title={t('ticketWorkspace.actions')}>
            <h2>{t('ticketWorkspace.actions')}</h2>
            <div className="incident-actionbar" aria-label={t('ticketWorkspace.actions')}>
              <div className="incident-actionbar-primary">
                {primaryOp ? (
                  <Button
                    variant="primary"
                    busy={busyOp === primaryOp}
                    disabled={busyOp !== null}
                    onClick={() => start(primaryOp)}
                  >
                    {t(textKey(primaryOp))}
                  </Button>
                ) : null}
                {showWaitButton ? (
                  <Button disabled={busyOp !== null} onClick={() => start('wait')}>
                    {t(textKey('wait'))}
                  </Button>
                ) : null}
                {abilities.assign ? (
                  <Button disabled={busyOp !== null} onClick={() => setDialog({ kind: 'assign' })}>
                    {t('tickets.action.assign')}
                  </Button>
                ) : null}
                {abilities.scheduleCallback ? (
                  <Button
                    disabled={busyOp !== null}
                    onClick={() => setDialog({ kind: 'callback' })}
                  >
                    {t('ticketCallback.action')}
                  </Button>
                ) : null}
                {isOwner && follow.data ? (
                  <Button
                    busy={followBusy}
                    disabled={followBusy}
                    onClick={() => {
                      const following = follow.data?.following ?? false;
                      setFollowBusy(true);
                      setActionError(undefined);
                      void ticketsApi
                        .follow(ticket.id, !following)
                        .then(() => follow.reload())
                        .catch((cause) => setActionError(asApiError(cause)))
                        .finally(() => setFollowBusy(false));
                    }}
                  >
                    {t(follow.data.following ? 'tickets.unfollow' : 'tickets.follow')}
                  </Button>
                ) : null}
                {canMove ? (
                  <Button disabled={busyOp !== null} onClick={() => setDialog({ kind: 'move' })}>
                    {t('tickets.action.moveQueue')}
                  </Button>
                ) : null}
                {canComment ? (
                  <Button onClick={focusComposer}>{t('ticketWorkspace.reply')}</Button>
                ) : null}
              </div>
              {ops.some((op) => op !== primaryOp && !(showWaitButton && op === 'wait')) ? (
                <Button
                  disabled={busyOp !== null}
                  aria-haspopup="menu"
                  onClick={(event) =>
                    menu.openAtElement(
                      ops
                        .filter((op) => op !== primaryOp && !(showWaitButton && op === 'wait'))
                        .map((op) => ({
                          id: op,
                          label: t(textKey(op)),
                          danger: op === 'cancel',
                          onSelect: () => start(op),
                        })),
                      event.currentTarget,
                      t('ticketWorkspace.actions'),
                    )
                  }
                >
                  {t('ticketWorkspace.more')} <span aria-hidden="true">⋯</span>
                </Button>
              ) : null}
            </div>
          </Card>
          <Card title={t('ticketWorkspace.handling')}>
            <h2>{t('ticketWorkspace.handling')}</h2>
            <dl className="incident-facts">
              <dt>{t('tickets.col.status')}</dt>
              <dd key={ticket.status}>
                <TicketStatusBadge status={ticket.status} />
                {ticket.waitingReason ? (
                  <p>
                    {t(`tickets.waiting.${ticket.waitingReason}`)}
                    {ticket.waitingUntil
                      ? ` · ${t('tickets.wait.expectedAt')}: ${formatDateTime(locale, ticket.waitingUntil)}`
                      : ''}
                  </p>
                ) : null}
                {ticket.statusReason ? <p>{ticket.statusReason}</p> : null}
              </dd>
              <dt>{t('tickets.fact.assignee')}</dt>
              <dd>{assigneeText}</dd>
              {queueName ? (
                <>
                  <dt>{t('tickets.fact.queue')}</dt>
                  <dd>
                    {queueName}
                    {ticket.queue ? (
                      <small className="ticket-queue-prefix"> ({ticket.queue.prefix})</small>
                    ) : null}
                  </dd>
                </>
              ) : null}
              {staff && ticket.queueTeamId ? (
                <>
                  <dt>{t('tickets.fact.routingTeam')}</dt>
                  <dd>{name(ticket.queueTeamId)}</dd>
                </>
              ) : null}
              {aliases.length > 0 ? (
                <>
                  <dt>{t('tickets.aliases.title')}</dt>
                  <dd>
                    <ul className="ticket-alias-list">
                      {aliases.map((alias) => (
                        <li key={alias} className="incident-reference">
                          {alias}
                        </li>
                      ))}
                    </ul>
                    <small>{t('tickets.aliases.hint')}</small>
                  </dd>
                </>
              ) : null}
            </dl>
            {abilities.setPriority ? (
              <Select
                label={t('tickets.col.priority')}
                value={ticket.priority}
                onChange={(event) =>
                  void ticketsApi
                    .setPriority(ticket.id, ticket.version, event.target.value)
                    .then(loaded.reload, (cause: unknown) => setActionError(asApiError(cause)))
                }
                options={priorities.map((value) => ({
                  value,
                  label: t(`tickets.priority.${value}`),
                }))}
              />
            ) : null}
          </Card>
          <Card title={t('ticketWorkspace.requester')}>
            <h2>{t('ticketWorkspace.requester')}</h2>
            <div className="incident-person">
              <Avatar name={name(ticket.affectedUserId)} />
              <div>
                <strong>{name(ticket.affectedUserId)}</strong>
                <small>{t('tickets.fact.affected')}</small>
              </div>
            </div>
            {impactKey ? (
              <p>
                <span className="incident-event-label">{t('tickets.fact.reportedImpact')}</span>{' '}
                <strong>{t(impactKey)}</strong>
              </p>
            ) : null}
            {/* A requester whose location name cannot be loaded would see "unknown person": show nothing then. */}
            {(ticket.affectedLocationId && (location.data || staffReader)) ||
            abilities.setLocation ? (
              <p>
                <span className="incident-event-label">{t('ticketLocation.label')}</span>{' '}
                <strong>
                  {ticket.affectedLocationId
                    ? (location.data ?? t('tickets.personUnknown'))
                    : t('ticketLocation.none')}
                </strong>
                {ticket.affectedLocationId && locationFromProfile(history.data?.items) ? (
                  <small className="ticket-location-source">
                    {' '}
                    ({t('ticketLocation.fromProfile')})
                  </small>
                ) : null}{' '}
                {abilities.setLocation ? (
                  <Button onClick={() => setDialog({ kind: 'location' })}>
                    {t('ticketLocation.edit')}
                  </Button>
                ) : null}
              </p>
            ) : null}
            {ticket.deviceSnapshot || canSetDevice ? (
              <div className="incident-device">
                <span className="incident-event-label">{t('tickets.field.device')}</span>
                <strong>
                  {ticket.deviceSnapshot
                    ? String(ticket.deviceSnapshot.product ?? '')
                    : t('ticketDevice.none')}
                </strong>
                <span>{String(ticket.deviceSnapshot?.reference ?? '')}</span>
                {ticket.deviceSnapshot?.serialNumber ? (
                  <span>{String(ticket.deviceSnapshot.serialNumber)}</span>
                ) : null}
                {canSetDevice ? (
                  <Button onClick={() => setDialog({ kind: 'device' })}>
                    {t('ticketDevice.edit')}
                  </Button>
                ) : null}
              </div>
            ) : null}
          </Card>
          {staff || queueLevel === 'view' || queueLevel === 'work' || queueLevel === 'manage' ? (
            <TicketDueTasks ticketId={ticket.id} refresh={taskRefresh} />
          ) : null}
          {showSecurityPrompt ? (
            <Card title={t('tickets.securityTask')}>
              <p>{t('tickets.securityPrompt')}</p>
              <Button onClick={() => setDialog({ kind: 'securityTask' })}>
                {t('tickets.securityTask')}
              </Button>
            </Card>
          ) : null}
          {ticket.majorIncidentId ? <LinkedIncident id={ticket.majorIncidentId} /> : null}
          {abilities.markDuplicate || can('problems.manage') || can('majorincidents.manage') ? (
            <Card title={t('ticketLink.title')}>
              <h2>{t('ticketLink.title')}</h2>
              <div className="link-panel-actions">
                {can('problems.manage') ? (
                  <Button onClick={() => setDialog({ kind: 'linkProblem' })}>
                    {t('ticketLink.toProblem')}
                  </Button>
                ) : null}
                {can('majorincidents.manage') && !ticket.majorIncidentId ? (
                  <Button onClick={() => setDialog({ kind: 'linkIncident' })}>
                    {t('ticketLink.toIncident')}
                  </Button>
                ) : null}
                {abilities.markDuplicate ? (
                  <Button onClick={() => setDialog({ kind: 'duplicate' })}>
                    {t('ticketLink.duplicate')}
                  </Button>
                ) : null}
              </div>
            </Card>
          ) : null}
          {staffReader ? (
            <TicketChangesCard
              ticketId={ticket.id}
              canEdit={abilities.internalComment}
              onChanged={history.reload}
            />
          ) : null}
          {staffReader ? (
            <TicketRelatedCard
              ticketId={ticket.id}
              canEdit={abilities.internalComment}
              onChanged={history.reload}
            />
          ) : null}
          {ticket.abilities?.internalComment ? (
            <TicketParticipantsCard ticketId={ticket.id} />
          ) : null}
          {can('remote_access.view') ? (
            <RemoteSupportGate>
              <TicketRemoteSupport ticketId={ticket.id} deviceSnapshot={ticket.deviceSnapshot} />
            </RemoteSupportGate>
          ) : null}
          {problemReader ? (
            <Card title={t('tickets.section.problems')}>
              <h2>{t('tickets.section.problems')}</h2>
              {linkedProblems.error ? (
                <ApiErrorAlert error={linkedProblems.error} onRetry={linkedProblems.reload} />
              ) : !linkedProblems.data ? (
                <Skeleton lines={2} />
              ) : linkedProblems.data.length ? (
                <ul className="incident-known">
                  {linkedProblems.data.map((problem) => (
                    <li key={problem.id}>
                      <span className="incident-reference">{problem.reference}</span>{' '}
                      <Link to={`/problems/${encodeURIComponent(problem.id)}`}>
                        {problem.title}
                      </Link>{' '}
                      <Badge>{t(`problems.status.${problem.status}`)}</Badge>
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="incident-muted">{t('ticketWorkspace.noProblems')}</p>
              )}
            </Card>
          ) : null}
          {problemReader ? (
            <Card title={t('tickets.section.knownErrors')}>
              <h2>{t('tickets.section.knownErrors')}</h2>
              {known.error ? (
                <ApiErrorAlert error={known.error} onRetry={known.reload} />
              ) : !known.data ? (
                <Skeleton lines={2} />
              ) : known.data.length ? (
                <ul className="incident-known">
                  {known.data.map((k) => (
                    <li key={k.id}>
                      <span className="incident-reference">{k.reference}</span>
                      <Link to={`/problems/${encodeURIComponent(k.id)}`}>{k.title}</Link>
                      <p className="preline">{k.workaround}</p>
                      {canComment && k.workaround ? (
                        <Button
                          disabled={commenting}
                          onClick={() => {
                            setDrafts((current) => ({
                              ...current,
                              [mode]: appendWorkaround(
                                current[mode],
                                k.workaround ?? '',
                                t('ticketWorkspace.workaroundSource', { reference: k.reference }),
                              ),
                            }));
                            setWorkaroundInserted(true);
                            focusComposer();
                          }}
                        >
                          {t('ticketWorkspace.insertWorkaround')} ↗
                        </Button>
                      ) : null}
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="incident-muted">{t('ticketWorkspace.noKnownErrors')}</p>
              )}
            </Card>
          ) : null}
          {enabled('knowledge') && can('runbooks.execute') ? (
            <Card className="incident-runbook" title={t('ticketWorkspace.runbook')}>
              <h2>{t('ticketWorkspace.runbook')}</h2>
              <p>{t('ticketWorkspace.runbookHint')}</p>
              <Link to={`/runbooks?ticket=${encodeURIComponent(ticket.id)}`}>
                {t('tickets.action.runbook')} →
              </Link>
            </Card>
          ) : null}
          {sync.error ? (
            <Card>
              <ApiErrorAlert error={sync.error} onRetry={sync.reload} />
            </Card>
          ) : sync.data?.enabled ? (
            <Card title={t('tickets.section.externalSync')}>
              <h2>{t('tickets.section.externalSync')}</h2>
              <Badge>
                {sync.data.syncState
                  ? t(`tickets.sync.${sync.data.syncState}` as MessageKey)
                  : t('tickets.sync.none')}
              </Badge>
              {sync.data.externalId ? (
                <p className="incident-reference">{sync.data.externalId}</p>
              ) : null}
              {sync.data.lastSyncedAt ? (
                <p>
                  <TableDate value={sync.data.lastSyncedAt} />
                </p>
              ) : null}
              {sync.data.lastError ? <p className="preline">{sync.data.lastError}</p> : null}
              {manage ? (
                <Button
                  busy={retrying}
                  onClick={async () => {
                    setRetrying(true);
                    try {
                      await ticketsApi.retryExternalSync(id);
                      sync.reload();
                    } catch (e) {
                      setActionError(asApiError(e));
                    } finally {
                      setRetrying(false);
                    }
                  }}
                >
                  {t('tickets.sync.retry')}
                </Button>
              ) : null}
            </Card>
          ) : null}
          <AttachmentsPanel
            ownerType="ticket"
            ownerId={ticket.id}
            canUpload={canComment}
            canDelete={staffReader}
            staff={staffReader}
          />
          <Card title={t('ticketWorkspace.activity')}>
            <h2>{t('ticketWorkspace.activity')}</h2>
            <ol className="incident-history">
              <li>
                <span>{t('ticketWorkspace.updated')}</span>
                <TableDate value={ticket.updatedAt} />
              </li>
              {ticket.closedAt ? (
                <li>
                  <span>{t('tickets.status.closed')}</span>
                  <TableDate value={ticket.closedAt} />
                </li>
              ) : null}
              {ticket.resolvedAt ? (
                <li>
                  <span>{t('tickets.status.resolved')}</span>
                  <TableDate value={ticket.resolvedAt} />
                </li>
              ) : null}
              <li>
                <span>{t('tickets.fact.created')}</span>
                <time dateTime={ticket.createdAt}>{formatDateTime(locale, ticket.createdAt)}</time>
              </li>
            </ol>
          </Card>
        </aside>
      </div>
      {dialog?.kind === 'assign' ? (
        <AssignDialog ticket={ticket} onClose={() => setDialog(null)} onDone={done} />
      ) : null}
      {dialog?.kind === 'move' ? (
        <TicketMoveDialog
          ticket={ticket}
          onClose={() => setDialog(null)}
          onDone={() => {
            notifySidebarChanged();
            done();
          }}
        />
      ) : null}
      {dialog?.kind === 'callback' ? (
        <TicketCallbackDialog ticket={ticket} onClose={() => setDialog(null)} onDone={done} />
      ) : null}
      {dialog?.kind === 'securityTask' ? (
        <TicketCallbackDialog
          ticket={ticket}
          initialTitle={securityTaskTitle}
          initialDue={securityDue}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      ) : null}
      {dialog?.kind === 'location' ? (
        <TicketLocationDialog
          ticket={ticket}
          currentName={ticket.affectedLocationId ? (location.data ?? null) : null}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      ) : null}
      {dialog?.kind === 'device' ? (
        <TicketDeviceDialog ticket={ticket} onClose={() => setDialog(null)} onDone={done} />
      ) : null}
      {dialog?.kind === 'linkProblem' || dialog?.kind === 'linkIncident' ? (
        <LinkToDialog
          kind={dialog.kind === 'linkProblem' ? 'problem' : 'incident'}
          ticketId={ticket.id}
          onClose={() => setDialog(null)}
          onDone={done}
        />
      ) : null}
      {dialog?.kind === 'duplicate' ? (
        <DuplicateDialog ticket={ticket} onClose={() => setDialog(null)} onDone={done} />
      ) : null}
      {dialog?.kind === 'wait' ? (
        <WaitDialog ticket={ticket} onClose={() => setDialog(null)} onDone={done} />
      ) : null}
      {dialog?.kind === 'text' && dialog.op ? (
        <ReasonDialog
          title={t(textKey(dialog.op))}
          label={t(dialog.op === 'resolve' ? 'tickets.field.resolution' : 'tickets.field.reason')}
          confirmLabel={t(textKey(dialog.op))}
          danger={dialog.op === 'cancel'}
          onClose={() => setDialog(null)}
          onSubmit={async (text) => {
            await ticketsApi.operate(ticket.id, dialog.op as TicketOperation, ticket.version, text);
            done();
          }}
        />
      ) : null}
    </div>
  );
}

function TicketDueTasks({ ticketId, refresh }: { ticketId: string; refresh: number }) {
  const { t, locale } = useI18n();
  const tasks = useAsync(
    (signal) => ticketsApi.callbackTasks(ticketId, signal),
    [ticketId, refresh],
  );
  if (!tasks.data?.items.length && !tasks.error) return null;
  return (
    <Card title={t('ticketCallback.tasks')}>
      <h2>{t('ticketCallback.tasks')}</h2>
      {tasks.error && <ApiErrorAlert error={tasks.error} onRetry={tasks.reload} />}
      <ul>
        {tasks.data?.items.map((task) => (
          <li key={task.id}>
            <strong>{task.title}</strong> · {task.dueAt ? formatDateTime(locale, task.dueAt) : '—'}{' '}
            · {task.assigneeName ?? task.assignedUserId ?? '—'}
          </li>
        ))}
      </ul>
    </Card>
  );
}
