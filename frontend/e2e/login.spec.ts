import { expect, test } from './fixtures';
import { mockApi } from './support';

test.describe('sign-in', () => {
  test('shows the password form when anonymous', async ({ page }) => {
    await mockApi(page);
    await page.goto('/');
    await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();
    await expect(page.getByLabel('Username or email')).toBeVisible();
    await expect(page.getByLabel('Password')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Sign in' })).toBeDisabled();
  });

  test('rejects wrong credentials without revealing which one was wrong', async ({ page }) => {
    const state = await mockApi(page);
    await page.goto('/');
    await page.getByLabel('Username or email').fill('ada');
    await page.getByLabel('Password').fill('wrong');
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.getByText('The username or password is incorrect.')).toBeVisible();
    await expect(page.getByLabel('Password')).toHaveValue('');
    expect(state.signedIn).toBe(false);
  });

  test('signs in and out', async ({ page }) => {
    const state = await mockApi(page);
    await page.goto('/');
    await page.getByLabel('Username or email').fill('ada');
    await page.getByLabel('Password').fill('correct horse battery');
    await page.getByRole('button', { name: 'Sign in' }).click();

    // Sign out lives in the account menu of the shell header.
    await page.locator('details:has(.turaco-signout) > summary').click();
    const signOut = page.getByRole('button', { name: 'Sign out' });
    await expect(signOut).toBeVisible();
    expect(state.signedIn).toBe(true);

    await signOut.click();
    await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();
    expect(state.signedIn).toBe(false);
  });

  test('explains a throttled Microsoft sign-in on the sign-in page', async ({ page }) => {
    await mockApi(page, {
      methods: { password: false, kerberos: false, emergency: false, entra: true },
    });
    await page.goto('/login?error=entra_throttled');
    await expect(page.getByRole('alert')).toContainText('Too many sign-in attempts');
    await expect(page.getByRole('link', { name: 'Sign in with Microsoft Entra' })).toBeVisible();
  });

  test('offers only the emergency form when it is the sole method', async ({ page }) => {
    await mockApi(page, { methods: { password: false, kerberos: false, emergency: true } });
    await page.goto('/');
    await expect(page.getByRole('main').getByRole('heading', { level: 1 })).not.toHaveText(
      'Sign in',
    );
    await expect(page.getByRole('alert').or(page.getByRole('status')).first()).toBeVisible();
  });
});

test.describe('local accounts', () => {
  const localOnly = { password: false, kerberos: false, emergency: false, local: true };
  const account = { identifier: 'pat@example.test', password: 'correct horse battery staple 42' };

  test('use the normal sign-in form', async ({ page }) => {
    const state = await mockApi(page, { methods: localOnly, validLogin: account });
    await page.goto('/');
    await page.getByLabel('Email address').fill(account.identifier);
    await page.getByLabel('Password').fill(account.password);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.locator('details:has(.turaco-signout)')).toBeVisible();
    expect(state.requests).toContain('POST /auth/local-login');
    expect(state.requests).not.toContain('POST /auth/login');
  });

  test('come first when the emergency account is enabled too', async ({ page }) => {
    await mockApi(page, { methods: { ...localOnly, emergency: true } });
    await page.goto('/');
    await expect(page.getByRole('heading', { name: 'Sign in', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Use the emergency account' })).toBeVisible();
  });

  test('send one request only when directory sign-in is offered as well', async ({ page }) => {
    const state = await mockApi(page, { methods: { ...localOnly, password: true } });
    await page.goto('/');
    await page.getByLabel('Username or email').fill('pat@example.test');
    await page.getByLabel('Password').fill('wrong');
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.getByText('The username or password is incorrect.')).toBeVisible();
    expect(state.requests.filter((r) => r.startsWith('POST'))).toEqual(['POST /auth/login']);
  });

  test('name the email address when the server refuses the input', async ({ page }) => {
    await mockApi(page, { methods: localOnly });
    await page.route('**/api/v1/auth/local-login', (route) =>
      route.fulfill({
        status: 400,
        contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'auth.invalid_request', message: 'invalid' } }),
      }),
    );
    await page.goto('/');
    await page.getByLabel('Email address').fill(' ');
    await page.getByLabel('Password').fill('x');
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.getByText('Enter your email address and password.')).toBeVisible();
  });

  test('are mentioned in the hint when directory sign-in is offered as well', async ({ page }) => {
    await mockApi(page, { methods: { ...localOnly, password: true } });
    await page.goto('/');
    await expect(
      page.getByText('Without a directory account, use your email address.'),
    ).toBeVisible();
  });

  test('set a password from the invitation link and sign in', async ({ page }) => {
    const state = await mockApi(page, { methods: localOnly, validLogin: account });
    await page.goto(`/set-password#token=${'A'.repeat(43)}&purpose=invitation`);
    await page.getByLabel('New password', { exact: true }).fill(account.password);
    await page.getByLabel('Repeat the password').fill(account.password);
    await page.getByRole('button', { name: 'Set password' }).click();
    await page.getByRole('link', { name: 'Go to sign-in' }).click();
    await page.getByLabel('Email address').fill(account.identifier);
    await page.getByLabel('Password').fill(account.password);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page.locator('details:has(.turaco-signout)')).toBeVisible();
    expect(state.signedIn).toBe(true);
  });
});

test('shows a placeholder in the shape of the form while loading', async ({ page }) => {
  await mockApi(page);
  // Never answered: the screen stays in its loading state.
  await page.route('**/api/v1/auth/methods', () => undefined);
  await page.goto('/');
  await expect(page.getByTestId('login-skeleton')).toBeVisible();
  await expect(page.getByRole('status', { name: 'Loading…' })).toBeVisible();
  // The input and button placeholders are as wide as the form they stand for.
  const widths = await page
    .getByTestId('login-skeleton')
    .evaluate((el) =>
      [el, el.children[1], el.children[4]].map((e) => e!.getBoundingClientRect().width),
    );
  expect(widths[1]).toBe(widths[0]);
  expect(widths[2]).toBe(widths[0]);
});

test('an anonymous deep link ends on the sign-in page', async ({ page }) => {
  await mockApi(page);
  await page.goto('/admin/roles');
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible();
});

// A signed-in person who confirms with Microsoft must learn about a throttled confirmation, on their own page.
test('a throttled Microsoft confirmation keeps the page and explains itself', async ({ page }) => {
  const state = await mockApi(page);
  state.signedIn = true;
  await page.route('**/api/v1/notifications**', (route) =>
    route.fulfill({
      status: 403,
      json: { error: { code: 'auth.step_up_required', message: 'Confirm first.' } },
    }),
  );
  await page.route('**/api/v1/auth/entra/start**', (route) =>
    route.fulfill({ status: 302, headers: { location: '/login?error=entra_throttled' } }),
  );
  await page.goto('/notifications?filter=unread');
  await page.getByRole('button', { name: 'Confirm with Microsoft' }).first().click();
  await expect(page.getByText('Your confirmation did not go through')).toBeVisible();
  await expect(page).toHaveURL(/\/notifications\?filter=unread$/);
});
