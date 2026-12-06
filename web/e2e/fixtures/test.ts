import { expect, test as base, type BrowserContext } from '@playwright/test';

/** Playwright's test, failing any test whose pages broke the UI's
 *  Content-Security-Policy (web/csp.go, SECURITY.md). Every spec imports it
 *  from here instead of from @playwright/test.
 *
 *  A refused script or style is not an exception: a diagram stays code, a
 *  theme does not apply, and the page still "loads". So each page reports the
 *  browser's securitypolicyviolation events back to the test, in every context
 *  the test opens -- its own and any a spec makes for a second person. */
export const test = base.extend<{ contentSecurityPolicy: void }>({
  contentSecurityPolicy: [
    async ({ context, browser }, use) => {
      const violations: string[] = [];
      const watch = async (c: BrowserContext) => {
        await c.exposeBinding('__codnaCspViolation', (_source, text: string) => {
          violations.push(text);
        });
        await c.addInitScript(() => {
          document.addEventListener('securitypolicyviolation', (e) => {
            const report = (window as unknown as { __codnaCspViolation(text: string): void }).__codnaCspViolation;
            report(`${e.effectiveDirective} refused ${e.blockedURI || 'inline'} at ${e.sourceFile || location.pathname}:${e.lineNumber}`);
          });
        });
      };
      await watch(context);
      // newPage makes its context through newContext, so this covers both.
      const newContext = browser.newContext;
      browser.newContext = async (options) => {
        const c = await newContext.call(browser, options);
        await watch(c);
        return c;
      };
      try {
        await use();
      } finally {
        browser.newContext = newContext;
      }
      expect(violations, `Content-Security-Policy violations:\n${violations.join('\n')}`).toHaveLength(0);
    },
    { auto: true },
  ],
});

export { expect };
