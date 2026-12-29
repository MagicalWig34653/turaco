import type { Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { mockApi } from './support';

const TICKET_ID = '00000000-0000-7000-8000-0000000000a1';
const ARTICLE_ID = '00000000-0000-7000-8000-0000000000b1';

const ticket = {
  id: TICKET_ID,
  reference: 'TKT-000001',
  version: 3,
  title: 'Printer on floor two is offline',
  description: '',
  status: 'in_progress',
  priority: 'normal',
  reporterId: 'u-reporter',
  affectedUserId: null,
  assigneeId: null,
  assetId: null,
  affectedLocationId: null,
  createdAt: '2026-01-05T08:00:00Z',
  updatedAt: '2026-01-05T08:00:00Z',
  comments: [],
  allowedOperations: ['wait'],
  names: {},
};

async function signIn(page: Page) {
  await page.goto('/');
  await page.getByLabel('Username or email').fill('ada');
  await page.getByLabel('Password').fill('correct horse battery');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('navigation', { name: 'Primary navigation' }).first()).toBeVisible();
}

test('a half-written report survives a look at a suggested article', async ({ page }) => {
  await mockApi(page, { modules: ['assets', 'servicedesk', 'knowledge'] });
  await page.route(
    (url) => url.pathname.startsWith('/api/v1/knowledge-articles'),
    (route) =>
      new URL(route.request().url()).pathname === '/api/v1/knowledge-articles'
        ? route.fulfill({ json: { items: [{ id: ARTICLE_ID, title: 'Reconnect the printer' }] } })
        : route.fulfill({
            status: 404,
            json: { error: { code: 'platform.not_found', message: 'not found' } },
          }),
  );
  await signIn(page);
  await page.goto('/support/new');
  const title = page.getByRole('textbox', { name: 'What is the problem?' });
  const description = page.getByRole('textbox', { name: 'Details' });
  await title.fill('Printer is offline');
  await description.fill('It stopped this morning.');

  await page.getByRole('link', { name: 'Reconnect the printer' }).click();
  await expect(page).toHaveURL(new RegExp(`/knowledge/${ARTICLE_ID}$`));
  await page.goBack();

  await expect(title).toHaveValue('Printer is offline');
  await expect(description).toHaveValue('It stopped this morning.');
});

test('a waiting note that cannot be saved stays in the dialog and can be saved again', async ({
  page,
}) => {
  await mockApi(page, {
    modules: ['assets', 'servicedesk'],
    permissions: ['tickets.view', 'tickets.manage'],
  });
  let status = 'in_progress';
  let commentAttempts = 0;
  let holds = 0;
  await page.route(
    (url) => url.pathname.startsWith(`/api/v1/tickets/${TICKET_ID}`),
    async (route) => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      if (request.method() === 'POST' && path.endsWith('/wait')) {
        holds += 1;
        status = 'waiting';
        return route.fulfill({ json: {} });
      }
      if (request.method() === 'POST' && path.endsWith('/comments')) {
        commentAttempts += 1;
        if (commentAttempts === 1) {
          return route.fulfill({
            status: 500,
            json: { error: { code: 'platform.internal', message: 'boom' } },
          });
        }
        return route.fulfill({ json: {} });
      }
      if (path === `/api/v1/tickets/${TICKET_ID}`) {
        return route.fulfill({
          json: { ...ticket, status, allowedOperations: status === 'waiting' ? [] : ['wait'] },
        });
      }
      return route.fulfill({ json: { items: [] } });
    },
  );
  await signIn(page);
  await page.goto(`/support/${TICKET_ID}`);
  await page.getByRole('button', { name: 'Wait for response' }).first().click();
  const dialog = page.getByRole('dialog');
  const note = dialog.getByRole('textbox', { name: /^Note/ });
  await note.fill('The part arrives on Friday.');
  await dialog.getByRole('button', { name: 'Wait for response' }).click();

  await expect(dialog.getByRole('alert')).toContainText(
    'The status was changed, but the note was not saved.',
  );
  await expect(note).toHaveValue('The part arrives on Friday.');

  await dialog.getByRole('button', { name: 'Save note' }).click();
  await expect(dialog).toBeHidden();
  expect(commentAttempts).toBe(2);
  expect(holds).toBe(1);
});

/** A waiting ticket whose first `failures` comment calls fail; optionally the ticket cannot be re-read. */
async function failTheNote(
  page: Page,
  { failures, offline }: { failures: number; offline: boolean },
) {
  await mockApi(page, {
    modules: ['assets', 'servicedesk'],
    permissions: ['tickets.view', 'tickets.manage'],
  });
  let held = false;
  let attempts = 0;
  await page.route(
    (url) => url.pathname.startsWith(`/api/v1/tickets/${TICKET_ID}`),
    (route) => {
      const request = route.request();
      const path = new URL(request.url()).pathname;
      if (request.method() === 'POST' && path.endsWith('/wait')) {
        held = true;
        return route.fulfill({ json: {} });
      }
      if (request.method() === 'POST' && path.endsWith('/comments')) {
        attempts += 1;
        return attempts <= failures ? route.abort() : route.fulfill({ json: {} });
      }
      if (path === `/api/v1/tickets/${TICKET_ID}`) {
        if (held && offline) return route.abort();
        return route.fulfill({ json: ticket });
      }
      return route.fulfill({ json: { items: [] } });
    },
  );
  await signIn(page);
  await page.goto(`/support/${TICKET_ID}`);
  await page.getByRole('button', { name: 'Wait for response' }).first().click();
  const dialog = page.getByRole('dialog');
  const note = dialog.getByRole('textbox', { name: /^Note/ });
  await note.fill('The part arrives on Friday.');
  await dialog.getByRole('button', { name: 'Wait for response' }).click();
  return { dialog, note };
}

test('a waiting note stays when the ticket cannot be read again either', async ({ page }) => {
  const { dialog, note } = await failTheNote(page, { failures: 1, offline: true });

  await expect(dialog.getByRole('alert')).toContainText(
    'The status was changed, but the note was not saved.',
  );
  // Give a reload of the ticket, if there is one, the time to fail.
  await page.waitForTimeout(1000);
  await expect(note).toHaveValue('The part arrives on Friday.');
});

test('a second failure to save the note is visible and Escape does not drop the note', async ({
  page,
}) => {
  const { dialog, note } = await failTheNote(page, { failures: 2, offline: false });

  await dialog.getByRole('button', { name: 'Save note' }).click();
  await expect(dialog.getByRole('alert')).toContainText('Attempt 2 failed too.');

  await note.press('Escape');
  await note.press('Escape');
  await expect(dialog).toBeVisible();
  await expect(note).toHaveValue('The part arrives on Friday.');

  await dialog.getByRole('button', { name: 'Discard note' }).click();
  await expect(dialog).toBeHidden();
});
