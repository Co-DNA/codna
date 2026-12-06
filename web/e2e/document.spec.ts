import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { documentAction, failOnConsoleErrors, openPasswordForm, signIn } from './helpers';

const DANA = { email: 'dana@codna.local', password: 'a-long-enough-password' };

async function signInAs(page: Page, who: { email: string; password: string }) {
  await page.goto('/login');
  await openPasswordForm(page);
  await page.getByLabel('Email').fill(who.email);
  await page.getByLabel('Password').fill(who.password);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.locator('main#main')).toBeVisible();
}

async function createDoc(page: Page, path: string, slug: string, title: string, tags: string[] = []) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path, title, slug, content: `# ${title}\n\nBody of ${title}.\n`, tags },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

test.describe('A document over its life', () => {
  test('moves, with the new address shown before it happens', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    await createDoc(page, `e2e/mv-${stamp}`, 'one', `Mover ${stamp}`);

    await page.goto(`/d/wiki:e2e/mv-${stamp}/one`);
    await documentAction(page, 'Move…');
    const dialog = page.getByRole('dialog', { name: /Move/ });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByLabel('Space')).toBeFocused();
    // Its contents sit inside it, not against its edges.
    const [outer, inner] = await Promise.all([dialog.boundingBox(), dialog.locator('form').boundingBox()]);
    expect(inner!.x - outer!.x).toBeGreaterThanOrEqual(16);
    expect(inner!.y - outer!.y).toBeGreaterThanOrEqual(16);
    await expect(dialog.locator('label', { hasText: 'Folder' })).toHaveText('Folder · optional');
    await expect(dialog.getByLabel('Address')).toHaveValue('one');
    await dialog.getByLabel('Folder').fill(`E2E/Mv ${stamp}/Moved Here`);
    await expect(dialog.locator('code')).toHaveText(`wiki:e2e/mv-${stamp}/moved-here/one`);
    // Exact: the folder suggestions can hold a "Moved here" from another run.
    await dialog.getByRole('button', { name: 'Move', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/wiki:e2e/mv-${stamp}/moved-here/one$`));
    await expect(page.locator('article > header h1')).toHaveText(`Mover ${stamp}`);
    await expect(page.getByRole('navigation', { name: 'Location' })).toContainText('Moved here');
    assertClean();
  });

  test('a folder is chosen from those there are, and a typo is caught before it makes one', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    await createDoc(page, `e2e/pick-folder-${stamp}`, 'one', `Picker ${stamp}`);
    await page.goto(`/d/wiki:e2e/pick-folder-${stamp}/one`);
    await documentAction(page, 'Move…');
    const dialog = page.getByRole('dialog', { name: /Move/ });
    const folder = dialog.getByLabel('Folder');
    // Where it is now, said in words, with what it holds.
    await expect(dialog.getByText(/· 1 page you can see/)).toBeVisible();

    // A slip of a letter: said to be a new folder, with the one meant offered.
    await folder.fill('codna/adrr');
    await expect(dialog.getByText('New folder: it will be made when this is saved.')).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Codna › ADR' })).toBeVisible();
    // The folder it probably meant is first in the list, so Enter takes it.
    await folder.press('Enter');
    await expect(folder).toHaveValue('codna/adr');
    await expect(dialog.getByText(/Wiki › Codna › ADR · \d+ pages you can see/)).toBeVisible();

    // The list: opened with Down, filtered by typing words, chosen with Enter.
    await folder.fill('');
    await folder.press('ArrowDown');
    const list = dialog.getByRole('listbox', { name: 'Places in Wiki' });
    await expect(list.getByRole('option', { name: /Top of Wiki/ })).toBeVisible();
    await folder.fill('codn');
    await expect(list.getByRole('option').first()).toHaveAccessibleName(/^Codna codna$/);
    await folder.press('Enter');
    await expect(folder).toHaveValue('codna');
    await expect(list).toBeHidden();
    await expect(dialog.locator('code')).toHaveText('wiki:codna/one');
    // Escape closes the list, not the dialog.
    await folder.press('ArrowDown');
    await expect(list).toBeVisible();
    await folder.press('Escape');
    await expect(list).toBeHidden();
    await expect(dialog).toBeVisible();
    assertClean();
  });

  test('deletes, shows up under Deleted, and comes back', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    await createDoc(page, `e2e/del-${stamp}`, 'gone', `Gone ${stamp}`);

    await page.goto(`/d/wiki:e2e/del-${stamp}/gone`);
    await documentAction(page, 'Delete…');
    await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
    await expect(page).toHaveURL(/\/$/);

    await page.goto(`/browse?space=wiki&path=e2e%2Fdel-${stamp}`);
    await expect(page.locator('#main').getByRole('link', { name: `Gone ${stamp}` })).toHaveCount(0);
    // The status filter is a group of toggle buttons; Trash is one of them.
    const status = page.getByRole('group', { name: 'Status' });
    await expect(status.getByRole('button', { name: 'All' })).toHaveAttribute('aria-pressed', 'true');
    await status.getByRole('button', { name: 'Trash' }).click();
    await expect(status.getByRole('button', { name: 'Trash' })).toHaveAttribute('aria-pressed', 'true');
    await expect(page).toHaveURL(/deleted=1/);
    const row = page.locator('#main li').filter({ hasText: `Gone ${stamp}` });
    await expect(row).toContainText('in Trash');
    await row.getByRole('button', { name: 'Restore' }).click();
    await expect(page.getByRole('status').filter({ hasText: /Restored/ })).toBeVisible();
    await expect(row).toHaveCount(0);

    await page.goto(`/d/wiki:e2e/del-${stamp}/gone`);
    await expect(page.locator('.prose')).toContainText(`Body of Gone ${stamp}`);
  });

  test('a deleted document’s own page offers to restore it; a stranger sees nothing', async ({ page, browser }) => {
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `e2e/del-${stamp}`, 'page', `Page ${stamp}`);
    expect((await page.request.delete(`/api/documents/${doc.id}`)).ok()).toBeTruthy();

    // Someone with no grant: the same Not found as for a document that never was.
    const other = await browser.newContext();
    const theirs = await other.newPage();
    await signInAs(theirs, DANA);
    await theirs.goto(`/d/wiki:e2e/del-${stamp}/page`);
    await expect(theirs.getByRole('heading', { name: 'Not found' })).toBeVisible();
    await expect(theirs.getByRole('button', { name: 'Restore' })).toHaveCount(0);
    await other.close();

    await page.goto(`/d/wiki:e2e/del-${stamp}/page`);
    await expect(page.getByText(/This document was deleted/)).toBeVisible();
    await page.getByRole('button', { name: 'Restore' }).click();
    await expect(page.locator('.prose')).toContainText(`Body of Page ${stamp}`);
  });

  test('shares every document carrying a tag, and the recipient hears about it', async ({ page, browser }) => {
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-share-${stamp}`;
    await createDoc(page, `e2e/tag-${stamp}`, 'a', `Tagged A ${stamp}`, [tag]);
    await createDoc(page, `e2e/tag-${stamp}`, 'b', `Tagged B ${stamp}`, [tag]);

    await page.goto(`/d/wiki:e2e/tag-${stamp}/a`);
    await page.getByRole('button', { name: 'Share', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    await dialog.getByRole('combobox', { name: 'Share with' }).fill(DANA.email);
    await dialog.getByText('Share by tag').click();
    // The page's first tag is offered; it is the one wanted here.
    await expect(dialog.locator('.bytag').getByText(tag, { exact: true })).toBeVisible();
    await dialog.getByRole('button', { name: 'Share everything tagged' }).click();
    await expect(page.getByRole('status').filter({ hasText: /Shared 2 pages/ })).toBeVisible();
    await expect(dialog.getByRole('link', { name: `Tagged B ${stamp}` })).toBeVisible();
    // A popover: Escape closes it.
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();

    const other = await browser.newContext();
    const dana = await other.newPage();
    await signInAs(dana, DANA);
    await dana.goto('/inbox');
    const note = dana.locator('.feed li').filter({ hasText: /gave you access to 2 documents/ }).first();
    await expect(note).toBeVisible();
    await expect(note).toHaveClass(/unread/);
    await expect(note.getByRole('link', { name: `Tagged A ${stamp}` })).toBeVisible();
    await note.getByRole('button', { name: 'Mark as read' }).click();
    await expect(note).not.toHaveClass(/unread/);
    await other.close();
  });

  test('shares by choosing whom from a list, and makes an editor of a reader', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `e2e/pick-${stamp}`, 'page', `Pick whom ${stamp}`);
    await page.goto(`/d/${doc.address}`);
    // The page says who can see it, to its owner: Share has a lock, and says.
    await expect(page.getByRole('button', { name: 'Share', exact: true })).toHaveAttribute('title', /Nobody else can see it/);
    await page.getByRole('button', { name: 'Share', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    const whom = dialog.getByRole('combobox', { name: 'Share with' });
    await expect(whom).toBeFocused();
    // Nothing is offered, let alone picked, until something is typed:
    // Everyone highlighted on focus was one Enter from the whole organization.
    await expect(dialog.getByRole('listbox')).toHaveCount(0);
    await expect(whom).toHaveAttribute('aria-expanded', 'false');

    // The owner is listed first, as having it.
    await expect(dialog.locator('.access li').first()).toContainText('Owner');

    // From the keyboard: type, choose, share. Nothing here links elsewhere,
    // so it is shared at once.
    await page.keyboard.type('every');
    await expect(dialog.getByRole('option', { name: /Everyone/ })).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Enter');
    await expect(whom).toHaveValue('Everyone');
    await page.keyboard.press('Enter');
    await expect(page.getByRole('status').filter({ hasText: 'Shared it with Everyone' })).toBeVisible();
    await expect(dialog.locator('.access li').filter({ hasText: 'Everyone' })).toContainText('Can read');

    // Everyone can read it, so Dana can: asking for that says so, and how,
    // rather than sharing it again by name.
    await whom.fill(DANA.email);
    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    await expect(dialog.getByRole('status')).toContainText('can already read this page; it is shared with Everyone');
    const dana = dialog.locator('.access li').filter({ hasText: DANA.email });
    await expect(dana).toHaveCount(0);

    // A reader asked to edit becomes an editor.
    await whom.fill(DANA.email);
    await dialog.getByLabel('Permission').selectOption('write');
    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    await expect(dana).toContainText('Can edit');
    // And asking again for what she has says so rather than doing nothing.
    await whom.fill(DANA.email);
    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    await expect(dialog.getByRole('status')).toContainText('can already edit');
    // And says so once the popover closes, by a click outside it, which
    // gives focus back to Share.
    // (On the title: a click in the body would start editing.)
    // At the title's start: the popover hangs over its middle.
    await page.locator('h1.page-title').click({ position: { x: 4, y: 10 } });
    await expect(dialog).toBeHidden();
    await expect(page.locator('.topbar').getByRole('button', { name: 'Share', exact: true })).toBeFocused();
    // Share no longer has its lock, and says whom.
    await expect(page.getByRole('button', { name: 'Share', exact: true })).toHaveAttribute('title', 'Shared with everyone here');
    assertClean();
  });

  test('takes a group share away again, by name', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    // No "share" in the folder's name: the sidebar lists it as a button, and
    // other tests look for the Share button by name.
    const doc = await createDoc(page, `e2e/takeback-${stamp}`, 'page', `Take back ${stamp}`);
    const shared = await page.request.post('/api/share', {
      data: { documents: [doc.address], recipient: 'everyone', permission: 'read' },
    });
    expect(shared.ok(), await shared.text()).toBeTruthy();

    await page.goto(`/d/${doc.address}`);
    await page.getByRole('button', { name: 'Share', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    // A group is listed by its name, with what it may do in words.
    const row = dialog.locator('.access li').filter({ hasText: 'Everyone' });
    await expect(row).toContainText('Can read');
    // Its permission is a menu: make an editor of it, or take it back.
    await row.getByRole('button', { name: "Can read: change Everyone's access" }).click();
    await expect(page.getByRole('menuitem', { name: /Can edit/ })).toBeVisible();
    await page.getByRole('menuitem', { name: 'Remove access' }).click();
    await page.getByRole('dialog', { name: /Remove/ }).getByRole('button', { name: 'Remove' }).click();
    await expect(page.getByRole('status').filter({ hasText: "Removed Everyone's access" })).toBeVisible();
    await expect(row).toHaveCount(0);
    const access = await (await page.request.get(`/api/documents/${doc.id}/access`)).json();
    expect(access.access).toHaveLength(0);
    assertClean();
  });

  test('someone who can edit a page adds a related link to it at once', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-rel-${stamp}`;
    await createDoc(page, `e2e/rel-${stamp}`, 'source', `Source ${stamp}`, [tag]);
    await createDoc(page, `e2e/rel-${stamp}`, 'target', `Target ${stamp}`, [tag]);

    await page.goto(`/d/wiki:e2e/rel-${stamp}/source`);
    await documentAction(page, 'Related pages');
    const panel = page.locator('#related-panel');
    const row = panel.locator('li').filter({ hasText: `Target ${stamp}` });
    await expect(row).toContainText('1 shared tag');
    await row.getByRole('button', { name: 'Add link' }).click();
    await expect(page.getByRole('status').filter({ hasText: `Linked to “Target ${stamp}” under Related` })).toBeVisible();
    await expect(row).toContainText('Linked');
    // The page shows the link it now has, without being reloaded.
    await expect(page.locator('.prose a[data-internal="true"]', { hasText: `Target ${stamp}` })).toBeVisible();
    await expect(panel).toBeVisible();
  });

  test('a reader suggests a related link, which waits for whoever can edit', async ({ page, browser }) => {
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-sug-${stamp}`;
    const source = await createDoc(page, `e2e/sug-${stamp}`, 'source', `Source ${stamp}`, [tag]);
    const target = await createDoc(page, `e2e/sug-${stamp}`, 'target', `Target ${stamp}`, [tag]);
    const shared = await page.request.post('/api/share', {
      data: { documents: [source.address, target.address], recipient: DANA.email, permission: 'read' },
    });
    expect(shared.ok(), await shared.text()).toBeTruthy();

    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    await dana.goto(`/d/${source.address}`);
    await documentAction(dana, 'Related pages');
    const row = dana.locator('#related-panel li').filter({ hasText: `Target ${stamp}` });
    await row.getByRole('button', { name: 'Suggest to editors' }).click();
    await row.getByLabel('Why this link').fill('They belong together.');
    await row.getByRole('button', { name: 'Suggest', exact: true }).click();
    await expect(row).toContainText('Suggested');
    await ctx.close();

    await page.goto('/inbox');
    const card = page.locator('li.proposal').filter({ hasText: `Source ${stamp}` }).filter({ hasText: `Target ${stamp}` });
    await expect(card).toBeVisible();
    await expect(card).toContainText('They belong together.');
    await card.getByRole('button', { name: 'Add the link' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Link added' })).toBeVisible();

    await page.goto(`/d/${source.address}`);
    await expect(page.locator('.prose a[data-internal="true"]', { hasText: `Target ${stamp}` })).toBeVisible();
  });

  test('a first heading that repeats the title is not shown twice', async ({ page, context }) => {
    await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    await signIn(page);
    const stamp = Date.now();
    const res = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: `e2e/same-${stamp}`, slug: 'same', title: `Same ${stamp}`, content: `# Same ${stamp}\n\n## First\n\nOne.\n\n## Second\n\nTwo.\n` },
    });
    expect(res.ok(), await res.text()).toBeTruthy();
    const doc = (await res.json()).document as { address: string };

    await page.goto(`/d/${doc.address}`);
    await expect(page.locator('article h1')).toHaveCount(1);
    await expect(page.locator('.prose h1')).toHaveCount(0);
    await expect(page.locator('.prose h2')).toHaveCount(2);
    const toc = page.getByRole('navigation', { name: 'On this page' });
    await expect(toc.getByRole('link')).toHaveText(['First', 'Second']);

    // The address, for pasting into a chat with an agent.
    await documentAction(page, 'Copy address for an agent');
    await expect(page.getByRole('status').filter({ hasText: `Copied ${doc.address}` })).toBeVisible();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(doc.address);

    // The page as an AI tool reads it, for a chat with no connector.
    await documentAction(page, 'Copy as markdown');
    await expect(page.getByRole('status').filter({ hasText: 'Copied as markdown' })).toBeVisible();
    const copied = await page.evaluate(() => navigator.clipboard.readText());
    expect(copied).toContain(`address: ${doc.address}`);
    expect(copied).toContain('## Second');

    // A chat in Claude or ChatGPT that reads it through the connector: only
    // the address goes in the link, never the page's text.
    await page.context().route(/^https:\/\/(claude\.ai|chatgpt\.com)\//, (r) => r.fulfill({ body: 'stub' }));
    for (const [item, base] of [['Open in Claude', 'https://claude.ai/new?q='], ['Open in ChatGPT', 'https://chatgpt.com/?q=']]) {
      const [popup] = await Promise.all([page.waitForEvent('popup'), documentAction(page, item)]);
      const url = popup.url();
      expect(url.startsWith(base), url).toBeTruthy();
      const prompt = new URL(url).searchParams.get('q') ?? '';
      expect(prompt).toContain(`read the page ${doc.address} with get_document`);
      expect(prompt).not.toContain('Second');
      await popup.close();
    }
  });
});
