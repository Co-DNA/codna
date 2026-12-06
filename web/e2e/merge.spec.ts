import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

/** Saves someone else makes while a page is open: heard on the live stream
 *  (internal/live, web/src/lib/live.ts), shown to a reader, and merged into
 *  a writer's text where it does not touch theirs (editor/merge.ts). */

const PAGE = '# Runbook\n\nFirst, check the logs.\n\nThen restart the service.\n\nLast, tell the team.\n';

type Doc = { id: string; version: number; address: string };

async function createDoc(page: Page, slug: string): Promise<Doc> {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path: 'e2e', title: 'Runbook', slug, content: PAGE },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document;
}

/** Opens a page, returning once its live stream watches it, so a save made
 *  next is heard. */
async function open(page: Page, doc: Doc) {
  const watching = page.waitForResponse((r) => {
    const url = new URL(r.url());
    return url.pathname === '/api/me/live' && url.searchParams.get('watch') === doc.id;
  });
  await page.goto(`/d/${doc.address}`);
  await watching;
}

async function edit(page: Page) {
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  const cm = page.locator('.cm-content');
  await expect(cm).toBeFocused();
  return cm;
}

/** Someone else saves, as another tab or an agent would: through the API. */
async function theirSave(page: Page, doc: Doc, content: string, version: number) {
  const res = await page.request.patch(`/api/documents/${doc.id}`, { data: { content, expected_version: version } });
  expect(res.ok(), await res.text()).toBeTruthy();
}

async function saved(page: Page, doc: Doc) {
  return (await (await page.request.get(`/api/documents/${doc.id}`)).json()).document as Doc & { content: string };
}

test.describe('Saves made while a page is open', () => {
  test('a page being read shows the new version without a reload', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `merge-read-${Date.now()}`);
    await open(page, doc);
    await page.evaluate(() => ((window as unknown as { __notReloaded: boolean }).__notReloaded = true));

    await theirSave(page, doc, PAGE.replace('tell the team', 'tell the on-call team'), doc.version);
    await expect(page.locator('.prose')).toContainText('tell the on-call team');
    expect(await page.evaluate(() => (window as unknown as { __notReloaded?: boolean }).__notReloaded)).toBe(true);
    assertClean();
  });

  test('one to other paragraphs is merged into the editor, and the cursor stays put', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `merge-edit-${Date.now()}`);
    await open(page, doc);
    const cm = await edit(page);
    await cm.locator('.cm-line', { hasText: 'Then restart the service.' }).click();
    await page.keyboard.press('Home');
    await page.keyboard.type('Quickly: ');

    // Above the cursor and below it: one sweep over both would carry it off.
    await theirSave(page, doc, PAGE.replace('check the logs', 'check the error logs').replace('tell the team', 'tell the on-call team'), doc.version);
    await expect(page.getByText('Their changes are in your text now, beside yours.')).toBeVisible();
    await expect(cm).toContainText('check the error logs');
    await expect(cm).toContainText('tell the on-call team');
    await page.keyboard.type('now ');

    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.locator('.prose')).toContainText('Quickly: now Then restart the service.');
    const after = await saved(page, doc);
    expect(after.content).toBe(
      PAGE.replace('check the logs', 'check the error logs').replace('tell the team', 'tell the on-call team').replace('Then restart', 'Quickly: now Then restart'),
    );
    expect(after.version).toBe(doc.version + 2);
    assertClean();
  });

  test('one to the same words is flagged before Done, and can be compared', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `merge-clash-${Date.now()}`);
    await open(page, doc);
    const cm = await edit(page);
    await cm.fill(PAGE.replace('restart', 'reboot'));

    await theirSave(page, doc, PAGE.replace('restart', 'stop'), doc.version);
    await expect(page.getByText('and changed some of the same lines you did')).toBeVisible();
    await page.getByRole('button', { name: 'Compare' }).click();
    await expect(page.getByRole('heading', { name: 'Someone else saved first' })).toBeVisible();
    await expect(page.locator('.diff')).toContainText('-Then stop the service.');
    await expect(page.locator('.diff')).toContainText('+Then reboot the service.');
    assertClean();
  });

  test('one the page did not hear of is merged when Done is pressed', async ({ page }) => {
    // The first save is refused as a version conflict; that is what is merged.
    const assertClean = failOnConsoleErrors(page, [/status of 409 \(Conflict\)/]);
    // A stream that opens and says nothing: the save is news only to Done.
    await page.route(/\/api\/me\/live/, (route) =>
      route.fulfill({ status: 200, contentType: 'text/event-stream', body: 'retry: 60000\n\n' }),
    );
    await signIn(page);
    const doc = await createDoc(page, `merge-done-${Date.now()}`);
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.fill(PAGE.replace('check the logs', 'check the error logs'));

    await theirSave(page, doc, PAGE.replace('tell the team', 'tell the on-call team'), doc.version);
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByText(/^Saved, with .+’s changes from v2 kept$/)).toBeVisible();
    await expect(page.locator('.prose')).toContainText('tell the on-call team');
    await expect(page.locator('.prose')).toContainText('check the error logs');
    assertClean();
  });

  test('a draft left from an older version is merged with what was saved since', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `merge-draft-${Date.now()}`);
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.fill(PAGE.replace('check the logs', 'check the error logs'));
    const me = await (await page.request.get('/api/auth/me')).json();
    const key = `codna:draft:${me.user.id}:${doc.id}`;
    await expect.poll(() => page.evaluate((k) => localStorage.getItem(k), key)).not.toBeNull();

    page.on('dialog', (d) => d.accept());
    await page.locator('aside').getByRole('navigation', { name: 'Main' }).getByRole('link', { name: /^Inbox/ }).click();
    await expect(page).toHaveURL(/\/inbox$/);
    await theirSave(page, doc, PAGE.replace('tell the team', 'tell the on-call team'), doc.version);

    await page.goto(`/d/${doc.address}`);
    await page.getByRole('button', { name: 'Open in editor' }).click();
    await expect(page.getByText(/restored, and merged with what was saved since v1\./)).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Someone else saved first' })).toHaveCount(0);
    await expect(cm).toContainText('check the error logs');
    await expect(cm).toContainText('tell the on-call team');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.locator('.prose')).toContainText('check the error logs');
    expect((await saved(page, doc)).version).toBe(doc.version + 2);
    assertClean();
  });
});
