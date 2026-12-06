import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

/** The owner writes a page Dana cannot yet see. */
async function writePage(page: Page, path: string, slug: string, title: string) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path, slug, title, content: `# ${title}\n\nShared while Dana looks.\n` },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

async function share(page: Page, address: string) {
  const res = await page.request.post('/api/share', {
    data: { documents: [address], recipient: DANA.email, permission: 'read' },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
}

/** Resolves once the page's live stream has answered, so whatever happens
 *  next is heard. Set up before the navigation that opens it. */
function listening(page: Page) {
  return page.waitForResponse((r) => new URL(r.url()).pathname === '/api/me/live');
}

/** Marks the page, so a reload -- which would clear the mark -- shows. */
async function mark(page: Page) {
  await page.evaluate(() => ((window as unknown as { __notReloaded: boolean }).__notReloaded = true));
}
async function notReloaded(page: Page) {
  expect(await page.evaluate(() => (window as unknown as { __notReloaded?: boolean }).__notReloaded)).toBe(true);
}

test.describe('Live updates', () => {
  test("a share shows on the other person's open Home, and in their badge, without a reload", async ({ page, browser }) => {
    const stamp = Date.now();
    await signIn(page);
    const doc = await writePage(page, `e2e/live-${stamp}`, 'home', `Live home ${stamp}`);

    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    const assertClean = failOnConsoleErrors(dana);
    const stream = listening(dana);
    await signInAs(dana, DANA);
    await stream;

    // Her news read, so the badge counts what is still waiting and nothing
    // in flight; it settles on that before anything is shared.
    expect((await dana.request.post('/api/me/notifications/read')).ok()).toBeTruthy();
    const counts = await (await dana.request.get('/api/me/inbox-counts')).json();
    const waiting = counts.decisions + counts.suggestions + counts.unread;
    const badge = dana.locator('aside a.nav-item[href="/inbox"] .badge');
    if (waiting > 0) await expect(badge).toHaveText(String(waiting));
    else await expect(badge).toHaveCount(0);
    await mark(dana);

    await share(page, doc.address);

    const shared = dana.getByRole('region', { name: 'Shared with you recently' });
    await expect(shared.getByRole('link', { name: `Live home ${stamp}` })).toBeVisible();
    await expect(dana.getByRole('region', { name: 'Recently updated' }).getByRole('link', { name: `Live home ${stamp}` })).toBeVisible();
    await expect(badge).toHaveText(String(waiting + 1));
    await notReloaded(dana);
    assertClean();
    await ctx.close();
  });

  test("a share fills the folder and the sidebar Dana has open, and taking it away empties them", async ({ page, browser }) => {
    const stamp = Date.now();
    await signIn(page);
    const folder = `e2e/live-${stamp}`;
    const doc = await writePage(page, folder, 'page', `Live folder ${stamp}`);

    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    const assertClean = failOnConsoleErrors(dana);
    await signInAs(dana, DANA);
    // The folder's page, before she can see anything in it: the sidebar
    // opens down to it, and both are empty of it.
    const stream = listening(dana);
    await dana.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    await stream;
    const main = dana.locator('#main');
    const sidebar = dana.locator('aside');
    await expect(main.getByRole('heading', { level: 1 })).toBeVisible();
    await expect(main.getByRole('link', { name: `Live folder ${stamp}` })).toHaveCount(0);
    await mark(dana);

    await share(page, doc.address);
    await expect(main.getByRole('link', { name: `Live folder ${stamp}` })).toBeVisible();
    await expect(sidebar.getByRole('treeitem', { name: `Live folder ${stamp}` })).toBeVisible();

    const revoked = await page.request.delete(`/api/documents/${doc.id}/access?principal=${encodeURIComponent(DANA.email)}`);
    expect(revoked.ok(), await revoked.text()).toBeTruthy();
    await expect(main.getByRole('link', { name: `Live folder ${stamp}` })).toHaveCount(0);
    await expect(sidebar.getByRole('treeitem', { name: `Live folder ${stamp}` })).toHaveCount(0);
    await notReloaded(dana);
    assertClean();
    await ctx.close();
  });
});
