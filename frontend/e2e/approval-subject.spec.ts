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

const session = {
  id: subjectId,
  reference: 'RA-2026-0001',
  deviceId: '00000000-0000-7000-8000-0000000000d1',
  ticketId: '00000000-0000-7000-8000-0000000000e1',
  provider: 'rustdesk',
  mode: 'attended',
  status: 'requested',
  initiatedBy: '00000000-0000-7000-8000-000000000002',
  approvalId,
  consent: 'pending',
  expiresAt: '2030-01-01T00:00:00Z',
  version: 1,
  createdAt: '2026-01-01T00:00:00Z',
};

async function signIn(page: Page) {
  await page.goto('/');
  await page.getByLabel('Username or email').fill('ada');
  await page.getByLabel('Password').fill('correct horse battery');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('navigation').first()).toBeVisible();
}

async function openApproval(
  page: Page,
  type: string,
  api: string,
  subjectStatus: number,
  body: object = {},
  subjectLabel = 'Sample subject',
) {
  await mockApi(page);
  await page.route(
    (url) => url.pathname === `/api/v1/approvals/${approvalId}`,
    (route) =>
      route.fulfill({
        json: {
          id: approvalId,
          subjectType: type,
          subjectId,
          subjectLabel,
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
        json: subjectStatus === 200 ? body : { error: { code: 'x.not_found', message: 'x' } },
      }),
  );
  await signIn(page);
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

const deploymentId = '00000000-0000-7000-8000-0000000000c1';
const ringApi = `/deployment-ring-runs/${subjectId}`;

test.describe('Ring approval subject', () => {
  test('links to the deployment the ring belongs to', async ({ page }) => {
    await openApproval(page, 'deployment_ring', ringApi, 200, { deploymentId });
    await expect(page.getByRole('link', { name: 'Open deployment plan' })).toHaveAttribute(
      'href',
      `/deployments/${deploymentId}`,
    );
  });

  test('explains a deployment the approver may not read', async ({ page }) => {
    await openApproval(page, 'deployment_ring', ringApi, 404);
    await expect(page.getByRole('main')).toContainText('You cannot open the deployment');
    await expect(page.getByRole('link', { name: 'Open deployment plan' })).toHaveCount(0);
  });

  test('names the ring in the reader’s language', async ({ page }) => {
    await openApproval(page, 'deployment_ring', ringApi, 404, {}, 'DEP-2026-0001 ring 2');
    await expect(page.getByRole('heading', { name: 'DEP-2026-0001, ring 2' })).toBeVisible();
  });
});

test.describe('Remote session page', () => {
  for (const [permission, link, href] of [
    ['remote_access.admin', 'Back to approvals', '/approvals'],
    ['remote_access.view', 'Back to sessions', '/remote-access/sessions'],
  ]) {
    test(`offers a way back that ${permission} may open`, async ({ page }) => {
      await mockApi(page, { permissions: [permission], modules: ['remoteaccess'] });
      await page.route(
        (url) => url.pathname === `/api/v1/remote-access/sessions/${subjectId}`,
        (route) => route.fulfill({ json: { session, transitions: [] } }),
      );
      await signIn(page);
      await page.goto(`/remote-access/sessions/${subjectId}`);
      await expect(page.getByRole('main').getByRole('link', { name: link })).toHaveAttribute(
        'href',
        href,
      );
    });
  }
});
