import { expect, test } from './fixtures/test';
import { createPerson, failOnConsoleErrors, openAccountMenu, OWNER, signIn, signInAs } from './helpers';

test.describe('Settings', () => {
  test('a person changes their own password and stays signed in', async ({ page, browser }) => {
    const stamp = Date.now();
    const email = `self-${stamp}@codna.test`;
    await createPerson(page.request, { email, name: `Self ${stamp}`, password: 'first-password-here' });

    const ctx = await browser.newContext();
    const them = await ctx.newPage();
    const assertClean = failOnConsoleErrors(them);
    await signInAs(them, { email, password: 'first-password-here' });
    await (await openAccountMenu(them)).getByRole('menuitem', { name: 'Settings' }).click();
    await expect(them).toHaveURL(/\/settings$/);
    await expect(them.locator('#main').getByText(email)).toBeVisible();

    await them.getByLabel('Current password').fill('first-password-here');
    await them.getByLabel('New password', { exact: true }).fill('second-password-here');
    await them.getByLabel('New password, again').fill('second-password-here');
    await them.getByRole('button', { name: 'Change password' }).click();
    await expect(them.getByRole('status').filter({ hasText: /Password changed/ })).toBeVisible();
    // Still signed in: the session was re-issued, not dropped.
    await them.goto('/');
    await expect(them.getByRole('heading', { name: 'Recently updated' })).toBeVisible();
    assertClean();

    await (await openAccountMenu(them)).getByRole('menuitem', { name: 'Sign out' }).click();
    await expect(them).toHaveURL(/\/login$/);
    await signInAs(them, { email, password: 'second-password-here' });
    await ctx.close();
  });

  test('a person says what they are called', async ({ page, browser }) => {
    const stamp = Date.now();
    const email = `named-${stamp}@codna.test`;
    // Named the way a Dex login names someone: the part of the address before its @.
    await createPerson(page.request, { email, name: `named-${stamp}`, password: 'a-long-enough-password' });

    const ctx = await browser.newContext();
    const them = await ctx.newPage();
    const assertClean = failOnConsoleErrors(them);
    await signInAs(them, { email, password: 'a-long-enough-password' });
    await them.goto('/settings');
    const name = them.getByLabel('Name', { exact: true });
    await expect(name).toHaveValue(`named-${stamp}`);
    await expect(them.getByRole('button', { name: 'Save name' })).toBeDisabled();

    await name.fill(`Named Person ${stamp}`);
    await them.getByRole('button', { name: 'Save name' }).click();
    await expect(them.getByRole('status').filter({ hasText: 'Name saved.' })).toBeVisible();
    await them.reload();
    await expect(them.getByLabel('Name', { exact: true })).toHaveValue(`Named Person ${stamp}`);
    assertClean();
    await ctx.close();
  });

  test('settings export what this person can read, and say who runs the instance', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await (await openAccountMenu(page)).getByRole('menuitem', { name: 'Settings' }).click();
    await expect(page.getByText("Accounts and groups are run by your organization's managers.")).toBeVisible();
    // No role: there are none.
    await expect(page.locator('#main').getByText('Role', { exact: true })).toHaveCount(0);

    await expect(page.getByRole('heading', { name: 'Export what you can read' })).toBeVisible();
    const href = await page.getByRole('link', { name: 'Download export' }).getAttribute('href');
    expect(href).toMatch(/^\/api\/me\/export/);
    const res = await page.request.get(href!);
    expect(res.ok()).toBeTruthy();
    expect(res.headers()['content-type']).toContain('application/gzip');
    assertClean();
  });
});

test.describe('Settings, briefly', () => {
  test('say how one signs in, which groups one is in, and where the shortcuts are', async ({ page }) => {
    await signIn(page);
    await page.goto('/settings');
    await expect(page.locator('#main dl')).toContainText(/Sign-in\s*Password/);
    await expect(page.getByRole('heading', { name: 'Your groups' })).toBeVisible();
    await expect(page.locator('#main .chips').getByText('Everyone', { exact: true })).toBeVisible();
    await page.getByRole('button', { name: 'Show keyboard shortcuts' }).click();
    const sheet = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
    await expect(sheet).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(sheet).toBeHidden();
    await expect(page.getByRole('button', { name: 'Show keyboard shortcuts' })).toBeFocused();
  });
});

test.describe('Signing in where single sign-on is offered', () => {
  test('puts single sign-on first, and remembers a password person', async ({ page }) => {
    // The test server has no web client for SSO; /version is made to say it
    // has, which is all the sign-in page goes by.
    await page.route('**/version', async (route) => {
      const res = await route.fetch();
      await route.fulfill({ response: res, json: { ...(await res.json()), sso: true } });
    });
    await page.goto('/login');
    await expect(page.getByRole('link', { name: /^Continue with .*sign-in$/ })).toBeVisible();
    await expect(page.getByLabel('Email')).toBeHidden();
    await expect(page.getByText(/Forgot your password\?/)).toBeHidden();

    const divider = page.getByRole('button', { name: 'or use a password' });
    await expect(divider).toHaveAttribute('aria-expanded', 'false');
    await divider.click();
    await expect(divider).toHaveAttribute('aria-expanded', 'true');
    await expect(page.getByText(/Forgot your password\? Your organization's managers can set a new one\./)).toBeVisible();
    await page.getByLabel('Email').fill(OWNER.email);
    await page.getByLabel('Password').fill(OWNER.password);
    await page.getByRole('button', { name: 'Sign in' }).click();
    await expect(page).toHaveURL(/\/$/);

    // Next time on this browser, the password form is already open.
    await page.locator('aside button.account').click();
    await page.getByRole('menuitem', { name: 'Sign out' }).click();
    await expect(page).toHaveURL(/\/login$/);
    await expect(page.getByLabel('Email')).toBeVisible();
  });
});
