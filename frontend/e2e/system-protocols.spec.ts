import { test } from './fixtures';
import { mockApi } from './support';

// The fixture must fail any test that reaches for the mail, phone or SMS app of the machine.
for (const url of ['mailto:someone@example.org', 'tel:+4900000000', 'sms:+4900000000']) {
  test(`fails when a test opens ${url.split(':')[0]}:`, async ({ page }) => {
    test.fail();
    await mockApi(page);
    await page.goto('/');
    await page.evaluate((href) => {
      const link = document.createElement('a');
      link.href = href;
      link.textContent = 'open';
      document.body.append(link);
      link.click();
    }, url);
  });
}
