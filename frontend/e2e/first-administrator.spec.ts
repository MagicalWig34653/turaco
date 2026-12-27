import { expect, test } from '@playwright/test';
import { mockApi } from './support';

test('a rejected setup token is reported at the token field', async ({ page }) => {
  await mockApi(page);
  await page.route('**/api/v1/setup/status', (route) =>
    route.fulfill({ json: { available: true } }),
  );
  await page.route('**/api/v1/setup/first-administrator', (route) =>
    route.fulfill({
      status: 403,
      json: { error: { code: 'setup.unavailable', message: 'unavailable' } },
    }),
  );
  await page.goto('/setup');
  const token = page.getByLabel('Setup token');
  await token.fill('wrong');
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByLabel('Directory user').fill('ada');
  await page.getByRole('button', { name: 'Create administrator' }).click();

  await expect(token).toHaveAttribute('aria-invalid', 'true');
  await expect(token).toHaveAccessibleDescription(/token was not accepted/);
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByLabel('Directory user')).toHaveValue('ada');
  await expect(page.getByText(/token was not accepted/)).toHaveCount(0);
});

test('a setup that closed in the meantime shows the closed page', async ({ page }) => {
  await mockApi(page);
  let available = true;
  await page.route('**/api/v1/setup/status', (route) => route.fulfill({ json: { available } }));
  await page.route('**/api/v1/setup/first-administrator', (route) => {
    available = false;
    return route.fulfill({
      status: 403,
      json: { error: { code: 'setup.unavailable', message: 'unavailable' } },
    });
  });
  await page.goto('/setup');
  await page.getByLabel('Setup token').fill('used');
  await page.getByRole('button', { name: 'Continue' }).click();
  await page.getByLabel('Directory user').fill('ada');
  await page.getByRole('button', { name: 'Create administrator' }).click();

  await expect(page.getByText('Setup is not available.')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Go to sign-in' })).toBeVisible();
});
