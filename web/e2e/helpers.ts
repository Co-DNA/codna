import { expect, type APIRequestContext, type Page } from '@playwright/test';

/** The first person, made by `codna bootstrap`: a person like any other, who
 *  owns the seeded corpus. Nobody here is an admin; there are none. */
export const OWNER = {
  email: process.env.CODNA_BOOTSTRAP_EMAIL ?? process.env.CODNA_ADMIN_EMAIL ?? 'admin@codna.local',
  password: process.env.CODNA_BOOTSTRAP_PASSWORD ?? process.env.CODNA_ADMIN_PASSWORD ?? 'a-very-long-admin-password',
};

/** A second person, made before the run (see the Makefile's e2e target). */
export const DANA = { email: 'dana@codna.local', password: 'a-long-enough-password' };

export async function signIn(page: Page) {
  await signInAs(page, OWNER);
}

/** Brings the sign-in page's password form into view. Where the instance
 *  offers single sign-on, it waits behind the divider "or use a password";
 *  the page decides which only once /version has answered, so this waits for
 *  either. */
export async function openPasswordForm(page: Page) {
  const email = page.getByLabel('Email');
  const other = page.getByRole('button', { name: 'or use a password' });
  await expect(email.or(other).first()).toBeVisible();
  if (!(await email.isVisible())) await other.click();
  await expect(email).toBeVisible();
}

export async function signInAs(page: Page, who: { email: string; password: string }) {
  await page.goto('/login');
  await openPasswordForm(page);
  await page.getByLabel('Email').fill(who.email);
  await page.getByLabel('Password').fill(who.password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  // Signed in is the app's shell around the page: the sidebar on a wide
  // screen, the top bar on a phone, either way the page's <main>.
  await expect(page.locator('main#main')).toBeVisible();
}

/** Opens the account menu from the sidebar's workspace row: who is signed
 *  in, Settings, Groups, keyboard shortcuts, signing out. */
export async function openAccountMenu(page: Page) {
  await page.locator('aside button.account').click();
  const menu = page.getByRole('menu', { name: 'Account' });
  await expect(menu).toBeVisible();
  return menu;
}

/** Opens the New menu from the workspace row's pen button: a document,
 *  source material, a meeting, an import. */
export async function openNewMenu(page: Page) {
  await page.locator('aside').getByRole('button', { name: 'New' }).click();
  const menu = page.getByRole('menu', { name: 'Create' });
  await expect(menu).toBeVisible();
  return menu;
}

/** Runs one of a document's less common actions -- History, Related pages,
 *  Move…, Copy link, Delete… -- from its More menu. */
export async function documentAction(page: Page, name: string | RegExp) {
  // The page's actions are in the top bar.
  await page.locator('.topbar').getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('menu', { name: 'Document actions' }).getByRole('menuitem', { name }).click();
}

/** Adds someone the way management does: with a management token, never a
 *  person's session. `make e2e` and CI create one with `codna tokens create`
 *  and pass it as CODNA_E2E_TOKEN. */
export async function createPerson(request: APIRequestContext, person: { email: string; name: string; password: string }) {
  const token = process.env.CODNA_E2E_TOKEN;
  expect(token, 'CODNA_E2E_TOKEN must hold a management token (see `make e2e`)').toBeTruthy();
  const res = await request.post('/api/users', {
    headers: { Authorization: `Bearer ${token}` },
    data: person,
  });
  expect(res.ok(), `create ${person.email}: ${res.status()}`).toBeTruthy();
}

/** Fails the test on any console error or unhandled rejection.
 *
 * A Svelte app degrades quietly: a broken effect leaves a blank region rather
 * than a stack trace, and the page still "loads". Treating console errors as
 * failures is what turns that back into a visible problem. */
export function failOnConsoleErrors(page: Page, alsoExpected: RegExp[] = []) {
  const errors: string[] = [];
  page.on('console', (msg) => {
    if (msg.type() === 'error') errors.push(msg.text());
  });
  page.on('pageerror', (err) => errors.push(String(err)));
  return () => {
    // A spec that provokes a refusal on purpose names the one it expects.
    const real = errors.filter((e) => !isExpected(e) && !alsoExpected.some((r) => r.test(e)));
    expect(real, `console errors:\n${real.join('\n')}`).toHaveLength(0);
  };
}

/** Console noise that is correct behaviour rather than a fault.
 *
 * Chrome logs every 4xx as a console error. The app probes /api/auth/me on
 * boot to find out whether anyone is signed in, and while signed out that
 * probe is a 401 -- it cannot be avoided, because the session cookie is
 * HttpOnly and therefore invisible to JavaScript.
 *
 * Anything else genuinely is a fault, which is the point of the filter being
 * this narrow. */
function isExpected(message: string): boolean {
  return /401 \(Unauthorized\)/.test(message);
}
