import type { APIRequestContext, Browser, Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

/** The owner writes a page and shares it with Dana; Dana links to it from a
 *  page of her own. Whatever then happens to the target is Dana's question. */
async function linkedPair(page: Page, browser: Browser) {
  const stamp = Date.now();
  await signIn(page);
  const created = await page.request.post('/api/documents', {
    data: { space: 'wiki', path: `e2e/inbox-${stamp}`, slug: 'target', title: `Target ${stamp}`, content: `# Target\n\nThe target of ${stamp}.\n` },
  });
  expect(created.ok(), await created.text()).toBeTruthy();
  const target = (await created.json()).document as { id: string; address: string };
  const shared = await page.request.post('/api/share', {
    data: { documents: [target.address], recipient: DANA.email, permission: 'read' },
  });
  expect(shared.ok(), await shared.text()).toBeTruthy();

  const ctx = await browser.newContext();
  const dana = await ctx.newPage();
  await signInAs(dana, DANA);
  const source = await dana.request.post('/api/documents', {
    data: { space: 'wiki', path: `e2e/inbox-${stamp}`, slug: 'source', title: `Source ${stamp}`, content: '# Source\n\nSee [the target](./target.md).\n' },
  });
  expect(source.ok(), await source.text()).toBeTruthy();
  // Links are read in the background. Wait until Dana's has reached the
  // target, as it would long before anyone deleted it: a target gone before
  // the link is read leaves the link waiting for a page, not broken.
  const sourceId = ((await source.json()).document as { id: string }).id;
  await expect.poll(async () => {
    const res = await dana.request.get(`/api/documents/${target.id}/backlinks`);
    return ((await res.json()).backlinks as { document: { id: string } }[]).map((b) => b.document.id);
  }, { timeout: 15_000 }).toContain(sourceId);
  return { stamp, target, dana, close: () => ctx.close() };
}

/** Dana's row about her link, once the background work has raised it,
 *  opened to its details. */
async function cardFor(dana: Page, stamp: number) {
  const card = dana.locator('li.decision').filter({ hasText: `Source ${stamp}` });
  await expect(async () => {
    await dana.goto('/inbox');
    await expect(card).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 20_000 });
  await card.getByRole('button', { name: 'Show the details' }).click();
  return card;
}

async function move(request: APIRequestContext, id: string, address: string) {
  const res = await request.post(`/api/documents/${id}/move`, { data: { address } });
  expect(res.ok(), await res.text()).toBeTruthy();
}

test.describe('Inbox', () => {
  test('a moved link can be kept as written, and is not asked about again', async ({ page, browser }) => {
    const { stamp, target, dana, close } = await linkedPair(page, browser);
    const assertClean = failOnConsoleErrors(dana);
    await move(page.request, target.id, `wiki:e2e/inbox-${stamp}/moved/target`);

    const card = await cardFor(dana, stamp);
    await expect(card).toContainText('which has moved.');
    // The change is shown, not an unexplained "fix it".
    await expect(card.locator('code.was')).toHaveText('./target.md');
    await expect(card.locator('code.now')).toHaveText('./moved/target.md');

    await card.getByRole('button', { name: 'Keep as it is' }).click();
    await expect(dana.getByRole('status').filter({ hasText: 'Link kept as written' })).toBeVisible();
    await expect(card).toHaveCount(0);
    await dana.reload();
    await expect(dana.locator('li.decision').filter({ hasText: `Source ${stamp}` })).toHaveCount(0);
    assertClean();
    await close();
  });

  test('a link to a deleted page offers to restore it, right there', async ({ page, browser }) => {
    const { stamp, target, dana, close } = await linkedPair(page, browser);
    const deleted = await page.request.delete(`/api/documents/${target.id}`);
    expect(deleted.ok(), await deleted.text()).toBeTruthy();

    const card = await cardFor(dana, stamp);
    await expect(card).toContainText('which was deleted.');
    await card.getByRole('button', { name: `Restore “Target ${stamp}”` }).click();
    await expect(dana.getByRole('status').filter({ hasText: `Restored “Target ${stamp}”` })).toBeVisible();
    await expect(card).toHaveCount(0);

    await dana.goto(`/d/${target.address}`);
    await expect(dana.locator('.prose')).toContainText(`The target of ${stamp}.`);
    await close();
  });

  test('news is marked read all at once, and a section with nothing in it is not shown', async ({ page, browser }) => {
    const { dana, close } = await linkedPair(page, browser);
    // The share in linkedPair is news for Dana.
    await dana.goto('/inbox');
    const news = dana.getByRole('region', { name: 'Notifications' });
    await expect(news.locator('li.unread').first()).toBeVisible();
    // In the top bar, while there is something unread.
    const all = dana.locator('.topbar').getByRole('button', { name: 'Mark all as read' });
    await all.click();
    await expect(news.locator('li.unread')).toHaveCount(0);
    await expect(all).toHaveCount(0);
    await dana.reload();
    await expect(news.locator('li.unread')).toHaveCount(0);
    await close();
  });
});
