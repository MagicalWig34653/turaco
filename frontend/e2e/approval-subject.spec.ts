import type { Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { mockApi } from './support';

const approvalId = '00000000-0000-7000-8000-0000000000a1';
const subjectId = '00000000-0000-7000-8000-0000000000b1';

const subjects = [
  {
    type: 'change',
    api: `/changes/${subjectId}`,
    href: `/changes/${subjectId}`,
    link: 'Open the change',
    hint: 'You cannot open this change.',
  },
  {
    type: 'initiative',
    api: `/initiatives/${subjectId}`,
    href: `/initiatives/${subjectId}`,
    link: 'Open the initiative',
    hint: 'You cannot open this initiative.',
  },
  {
    type: 'remote_access_session',
    api: `/remote-access/sessions/${subjectId}`,
    href: `/remote-access/sessions/${subjectId}`,
    link: 'Open the remote session',
    hint: 'You cannot open this remote session.',
  },
];

async function openApproval(page: Page, type: string, api: string, subjectStatus: number) {
  await mockApi(page);
  await page.route(
    (url) => url.pathname === `/api/v1/approvals/${approvalId}`,
    (route) =>
      route.fulfill({
        json: {
          id: approvalId,
          subjectType: type,
          subjectId,
          subjectLabel: 'Sample subject',
          stepIndex: 0,
          status: 'pending',
          approverUserId: '00000000-0000-7000-8000-000000000001',
          approverTeamId: null,
          decidedByUserId: null,
          decidedAt: null,
          decisionComment: null,
          version: 1,
          createdAt: '2026-01-01T00:00:00Z',
        },
      }),
  );
  await page.route(
    (url) => url.pathname === `/api/v1${api}`,
    (route) =>
      route.fulfill({
        status: subjectStatus,
        json: subjectStatus === 200 ? {} : { error: { code: 'x.not_found', message: 'x' } },
      }),
  );
  await page.goto('/');
  await page.getByLabel('Username or email').fill('ada');
  await page.getByLabel('Password').fill('correct horse battery');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('navigation').first()).toBeVisible();
  await page.goto(`/approvals/${approvalId}`);
  await expect(page.getByRole('button', { name: 'Approve' })).toBeVisible();
}

test.describe('Approval subject', () => {
  for (const subject of subjects) {
    test(`a ${subject.type} approval links to its subject`, async ({ page }) => {
      await openApproval(page, subject.type, subject.api, 200);
      await expect(page.getByRole('link', { name: subject.link })).toHaveAttribute(
        'href',
        subject.href,
      );
    });

    for (const status of [403, 404]) {
      test(`a ${subject.type} approval explains a ${status} subject`, async ({ page }) => {
        await openApproval(page, subject.type, subject.api, status);
        await expect(page.getByRole('main')).toContainText(subject.hint);
        await expect(page.getByRole('link', { name: subject.link })).toHaveCount(0);
      });
    }
  }

  // The decision is applied in the background: the Initiative stays readable for a moment afterwards.
  test('the initiative link gives way to the explanation after the decision', async ({ page }) => {
    await openApproval(page, 'initiative', `/initiatives/${subjectId}`, 200);
    await expect(page.getByRole('link', { name: 'Open the initiative' })).toBeVisible();
    let reads = 0;
    await page.route(
      (url) => url.pathname === `/api/v1/initiatives/${subjectId}`,
      (route) => {
        reads += 1;
        return route.fulfill(
          reads === 1
            ? { json: {} }
            : { status: 404, json: { error: { code: 'x.not_found', message: 'x' } } },
        );
      },
    );
    await page.getByRole('button', { name: 'Approve' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Approve' }).click();
    await expect(page.getByRole('main')).toContainText('You cannot open this initiative.');
  });

  test('a failing check is reported as an error, not as missing access', async ({ page }) => {
    await openApproval(page, 'change', `/changes/${subjectId}`, 500);
    await expect(page.getByRole('main').getByRole('alert')).toBeVisible();
    await expect(page.getByRole('main')).not.toContainText('You cannot open this change.');
  });
});
