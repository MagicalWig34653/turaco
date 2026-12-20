import { expect, test as base, type Page } from '@playwright/test';

// No test may ever reach for the mail, phone or SMS app of the machine: every attempt is blocked and fails the test.
const SYSTEM_PROTOCOL = /^(mailto|tel|sms):/i;

export const test = base.extend<{ systemProtocolGuard: void }>({
  systemProtocolGuard: [
    async ({ context }, use) => {
      const attempts: string[] = [];
      await context.exposeBinding('__systemProtocol', (_source, url: string) => {
        attempts.push(url);
      });
      // Links and window.open: stop them in the page, before the browser hands them to the operating system.
      await context.addInitScript(() => {
        const report = (url: string) =>
          void (window as unknown as { __systemProtocol(u: string): void }).__systemProtocol(url);
        const blocked = /^(mailto|tel|sms):/i;
        document.addEventListener(
          'click',
          (event) => {
            const link = (event.target as Element | null)?.closest?.('a[href]');
            const href = link?.getAttribute('href') ?? '';
            if (blocked.test(href)) {
              event.preventDefault();
              report(href);
            }
          },
          true,
        );
        const open = window.open.bind(window);
        window.open = (url, ...rest) => {
          if (url && blocked.test(String(url))) {
            report(String(url));
            return null;
          }
          return open(url, ...rest);
        };
      });
      // Script navigations (location.href = 'mailto:…') are only visible to the DevTools protocol.
      context.on('page', (page) => void watch(page));
      const watch = async (page: Page) => {
        const session = await context.newCDPSession(page);
        session.on('Page.frameRequestedNavigation', (event) => {
          if (SYSTEM_PROTOCOL.test(event.url)) attempts.push(event.url);
        });
        await session.send('Page.enable');
      };
      await Promise.all(context.pages().map(watch));
      await use();
      expect(attempts, 'a test must not open mailto:, tel: or sms:').toEqual([]);
    },
    { auto: true },
  ],
});

export { expect };
