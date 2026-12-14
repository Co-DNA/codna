import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, openAccountMenu, signIn } from './helpers';

test.describe('the desktop app page', () => {
  test.beforeEach(({ page }) => failOnConsoleErrors(page));

  test('is in the account menu, offers every system and the address to sign in with', async ({ page, baseURL }) => {
    await signIn(page);
    await openAccountMenu(page);
    await page.getByRole('menuitem', { name: 'Desktop app' }).click();
    await expect(page).toHaveURL(/\/desktop$/);
    await expect(page.getByRole('heading', { name: 'Desktop app', level: 1 })).toBeVisible();
    for (const name of [/macOS/, /Windows/, /Linux \(\.deb\)/, /Linux \(\.tar\.gz\)/]) {
      await expect(page.getByRole('link', { name })).toHaveAttribute('href', /^https:\/\/codna\.me\/desktop\//);
    }
    await expect(page.getByText(new URL(baseURL!).origin, { exact: true })).toBeVisible();
  });
});
