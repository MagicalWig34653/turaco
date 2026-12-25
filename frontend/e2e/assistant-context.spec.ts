import { expect, test } from './fixtures';
import { mockApi } from './support';

const ticketId = '0199aaaa-bbbb-7ccc-8ddd-eeeeffff0001';
const userId = '00000000-0000-7000-8000-000000000001';

test('"Ask Turaco" on a ticket shows the ticket number and names the ticket to the server', async ({
  page,
}) => {
  await mockApi(page, { modules: ['ai', 'servicedesk'], permissions: ['ai.use', 'tickets.view'] });
  const json = (body: unknown) => ({ contentType: 'application/json', body: JSON.stringify(body) });
  await page.route('**/api/v1/ai/status', (route) =>
    route.fulfill(
      json({
        enabled: true,
        permissions: { use: true, settingsView: false, settingsManage: false, usageView: false },
        provider: null,
        conversationTtlMinutes: 30,
        usage: null,
      }),
    ),
  );
  await page.route(`**/api/v1/tickets/${ticketId}`, (route) =>
    route.fulfill(
      json({
        id: ticketId,
        reference: 'T-000042',
        title: 'Printer on ward 3 jams',
        description: null,
        status: 'open',
        priority: 'normal',
        waitingReason: null,
        waitingUntil: null,
        statusReason: null,
        resolution: null,
        queueTeamId: null,
        assetId: null,
        majorIncidentId: null,
        deviceSnapshot: null,
        resolvedAt: null,
        closedAt: null,
        reporterId: userId,
        affectedUserId: userId,
        assigneeId: null,
        version: 1,
        createdAt: '2026-01-01T08:00:00Z',
        updatedAt: '2026-01-01T08:00:00Z',
        comments: [],
        allowedOperations: [],
        names: { [userId]: 'Ada Admin' },
      }),
    ),
  );
  let sent: unknown;
  await page.route('**/api/v1/ai/conversations/messages', (route) => {
    sent = route.request().postDataJSON();
    return route.fulfill(
      json({
        conversationId: 'opaque',
        answer: 'The printer jams.',
        stopReason: 'answer',
        toolsUsed: [
          {
            tool: 'tickets.summarize',
            target: { type: 'ticket', id: ticketId },
            itemCount: 1,
            outcome: 'ok',
          },
        ],
        scopeRequests: [],
        proposals: [],
        tokens: { in: 1, out: 1 },
        usage: null,
      }),
    );
  });

  await page.goto('/');
  await page.getByLabel('Username or email').fill('ada');
  await page.getByLabel('Password').fill('correct horse battery');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('button', { name: 'Sign in' })).toBeHidden();
  await page.goto(`/support/${ticketId}`);
  await page.getByRole('main').getByRole('button', { name: 'Ask Turaco' }).click();

  const panel = page.getByRole('dialog');
  await expect(
    panel.getByText('Context sent with your next message: Ticket T-000042'),
  ).toBeVisible();
  await panel.getByRole('button', { name: 'Send' }).click();
  await expect(panel.getByText('The printer jams.')).toBeVisible();
  await expect(panel.getByText('Ticket T-000042', { exact: true })).toBeVisible();
  await expect(panel).not.toContainText(ticketId);
  expect(sent).toMatchObject({ context: [{ type: 'ticket', id: ticketId }] });
  expect(JSON.stringify(sent)).not.toContain('T-000042');
});
