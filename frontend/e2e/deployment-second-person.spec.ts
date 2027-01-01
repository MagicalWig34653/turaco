import type { Page } from '@playwright/test';
import { expect, test } from './fixtures';
import { mockApi } from './support';

const ID = '00000000-0000-7000-8000-0000000000d1';
const SIGNED_IN = '00000000-0000-7000-8000-000000000001';

function pausedPlan(createdBy: string) {
  return {
    id: ID,
    reference: 'DEP-000001',
    name: 'PDF editor for every workplace',
    softwareVersionId: 'v1',
    productId: 'p1',
    productName: 'PDF editor',
    productVersion: '1.2.3',
    intent: 'install',
    supersede: false,
    status: 'paused',
    statusReason: 'manual_pause',
    ownerUserId: createdBy,
    createdBy,
    editors: [],
    highImpact: true,
    approvalId: null,
    submittedBy: null,
    scheduledBy: null,
    version: 4,
    createdAt: '2026-01-05T08:00:00Z',
    updatedAt: '2026-01-05T08:00:00Z',
    rings: [],
    transitions: [],
    approvals: [],
    changes: {},
    validation: { valid: true, highImpact: true, evaluated: false, issues: [], rings: [] },
  };
}

async function openPausedDeployment(page: Page, createdBy: string, rings: unknown[] = []) {
  await mockApi(page, {
    modules: ['endpoints'],
    permissions: ['deployments.view', 'deployments.execute', 'deployments.high_impact'],
  });
  const plan = pausedPlan(createdBy);
  await page.route(
    (url) => url.pathname.startsWith(`/api/v1/deployments/${ID}`),
    (route) => {
      const path = new URL(route.request().url()).pathname;
      if (path.endsWith(`/${ID}`)) return route.fulfill({ json: plan });
      if (path.endsWith('/progress')) return route.fulfill({ json: { deployment: plan, rings } });
      return route.fulfill({ json: { items: [] } });
    },
  );
  await page.goto('/');
  await page.getByLabel('Username or email').fill('ada');
  await page.getByLabel('Password').fill('correct horse battery');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('navigation', { name: 'Primary navigation' }).first()).toBeVisible();
  await page.goto(`/deployments/${ID}`);
}

test('whoever planned a high-impact deployment is told a second person has to resume it', async ({
  page,
}) => {
  await openPausedDeployment(page, SIGNED_IN);
  await expect(page.getByRole('button', { name: 'Resume', exact: true })).toBeDisabled();
  await expect(page.getByText('A second person has to resume it.')).toBeVisible();
  // A disabled primary button must not keep the green of an enabled one.
  const resume = page.getByRole('button', { name: 'Resume', exact: true });
  const muted = await resume.evaluate((el) => getComputedStyle(el).backgroundColor);
  await resume.evaluate((el) => el.removeAttribute('disabled'));
  await expect(resume).not.toHaveCSS('background-color', muted);
});

test('the reason is said once, above the actions, and in view on a phone', async ({ page }) => {
  await openPausedDeployment(page, SIGNED_IN);
  await page.setViewportSize({ width: 390, height: 844 });
  const reason = page.getByText('A second person has to resume it.');
  await expect(reason).toHaveCount(1);
  await expect(reason).toBeInViewport({ ratio: 1 });
  await expect(page.getByText('resume when ready')).toHaveCount(0);
  await expect(
    page.getByRole('button', { name: 'Resume', exact: true }),
  ).toHaveAccessibleDescription(/A second person has to resume it/);
});

test('a halted ring says next to its button why it cannot be resumed', async ({ page }) => {
  await openPausedDeployment(page, SIGNED_IN, [
    {
      ringId: 'r1',
      position: 1,
      name: 'Pilot',
      status: 'halted',
      statusReason: 'quality_issue',
      counts: {},
      soakRemainingSeconds: 0,
    },
  ]);
  const ring = page.getByRole('listitem').filter({ hasText: 'Pilot' });
  const button = ring.getByRole('button', { name: 'Resume ring' });
  await expect(button).toBeDisabled();
  await expect(ring.getByText('A second person has to resume it.')).toBeVisible();
  await expect(button).toHaveAccessibleDescription(/A second person has to resume it/);
});

test('a second person can resume it', async ({ page }) => {
  await openPausedDeployment(page, '00000000-0000-7000-8000-000000000002');
  await expect(page.getByRole('button', { name: 'Resume', exact: true })).toBeEnabled();
});
