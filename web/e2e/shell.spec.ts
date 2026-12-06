import { expect, test } from './fixtures/test';
import { createPerson, documentAction, failOnConsoleErrors, openAccountMenu, signIn, signInAs } from './helpers';

test.describe('Theme', () => {
  test('a choice is applied at once, survives a reload, and can be handed back to the OS', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    // The choice lives in Settings, under Appearance.
    await page.goto('/settings');

    const group = page.getByRole('group', { name: 'Theme' });
    await group.getByRole('button', { name: 'Dark' }).click();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(page.locator('body')).toHaveCSS('background-color', 'rgb(25, 25, 25)');
    await expect(group.getByRole('button', { name: 'Dark' })).toHaveAttribute('aria-pressed', 'true');

    await page.reload();
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');

    await page.getByRole('group', { name: 'Theme' }).getByRole('button', { name: 'Light' }).click();
    await expect(page.locator('body')).toHaveCSS('background-color', 'rgb(255, 255, 255)');

    await page.getByRole('group', { name: 'Theme' }).getByRole('button', { name: 'System' }).click();
    await expect(page.locator('html')).not.toHaveAttribute('data-theme', /.+/);
    assertClean();
  });

  test('the favicon is served', async ({ page }) => {
    const res = await page.request.get('/favicon.svg');
    expect(res.status()).toBe(200);
    expect(res.headers()['content-type']).toContain('image/svg+xml');
  });
});

test.describe('Error page', () => {
  test('an unknown route says so inside the shell', async ({ page }) => {
    await signIn(page);
    await page.goto('/no/such/page');
    await expect(page.getByRole('heading', { name: 'There is nothing at this address' })).toBeVisible();
    await expect(page.locator('aside button.account')).toBeVisible();
  });
});

test.describe('Navigation shell', () => {
  test('the sidebar knows where you are', async ({ page }) => {
    await signIn(page);
    await page.goto('/browse?space=wiki');
    await expect(page.locator('aside a[href="/browse?space=wiki"]')).toHaveAttribute('aria-current', 'page');
    // Only the one: Raw and Output may or may not be listed, depending on
    // whether this person has anything there yet.
    await expect(page.locator('aside [aria-current="page"]')).toHaveCount(1);

    // A search scoped to a space is not "being in" that space; the search
    // page has its own box, holding the query.
    await page.goto('/search?q=permissions&space=wiki');
    await expect(page.locator('aside [aria-current="page"]')).toHaveCount(0);
    await expect(page.locator('#main').getByRole('searchbox', { name: 'Search' })).toHaveValue('permissions');

    await page.goto('/automations');
    await expect(page.locator('aside a[href="/automations"]')).toHaveAttribute('aria-current', 'page');
    await page.goto('/');
    await expect(page.locator('aside').getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Home' })).toHaveAttribute('aria-current', 'page');
  });

  test('New offers a document, source material, a meeting, a recording or an import, and a document starts where you are', async ({ page }) => {
    await signIn(page);
    await page.goto('/browse?space=wiki&path=codna');
    const create = page.locator('aside').getByRole('button', { name: 'New' });
    await create.click();
    const menu = page.getByRole('menu', { name: 'Create' });
    await expect(menu).toBeVisible();
    // A meeting, too, where the server holds them.
    const { meetings } = await (await page.request.get('/api/instance')).json();
    await expect(menu.getByRole('menuitem')).toHaveText([
      'New document', 'Add source material', ...(meetings ? ['Start a meeting', 'Schedule a meeting'] : []), 'Record a meeting', 'Import from another tool',
    ]);
    // Opened by the pointer, the first item takes focus, as from the keyboard.
    await expect(menu.getByRole('menuitem', { name: 'New document' })).toBeFocused();
    await menu.getByRole('menuitem', { name: 'New document' }).click();
    await expect(page).toHaveURL(/\/new\?space=wiki&path=codna$/);
  });

  test('a menu is worked from the keyboard, and gives focus back', async ({ page }) => {
    await signIn(page);
    const account = page.locator('aside').getByRole('button', { name: /, account menu$/ });
    await account.focus();
    await page.keyboard.press('Enter');
    const menu = page.getByRole('menu', { name: 'Account' });
    await expect(menu).toBeVisible();
    await expect(account).toHaveAttribute('aria-expanded', 'true');
    await expect(menu.getByRole('menuitem', { name: 'Settings' })).toBeFocused();

    await page.keyboard.press('ArrowUp');
    await expect(menu.getByRole('menuitem', { name: 'Sign out' })).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(menu.getByRole('menuitem', { name: 'Settings' })).toBeFocused();
    await page.keyboard.press('End');
    await expect(menu.getByRole('menuitem', { name: 'Sign out' })).toBeFocused();
    // A letter goes to the next item that starts with it -- and is not taken
    // as a page shortcut behind the menu.
    await page.keyboard.press('k');
    await expect(menu.getByRole('menuitem', { name: 'Keyboard shortcuts' })).toBeFocused();

    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
    await expect(account).toBeFocused();
    await expect(account).toHaveAttribute('aria-expanded', 'false');

    // ArrowUp on the button opens it at the end.
    await page.keyboard.press('ArrowUp');
    await expect(menu.getByRole('menuitem', { name: 'Sign out' })).toBeFocused();
    // An item that opens a dialog closes the menu first, so the dialog gives
    // focus back to the menu's button.
    await page.keyboard.press('Home');
    await page.keyboard.press('k');
    await page.keyboard.press('Enter');
    const sheet = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
    await expect(sheet).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(sheet).toBeHidden();
    await expect(account).toBeFocused();
  });

  test('menu items and folder names are written as their rows are', async ({ page }) => {
    // A global .label rule once made every menu item's name and every
    // folder's name in the tree 12px and faint, a dangerous item's name grey,
    // and the folder you are in no bolder than the rest.
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const folder = `e2e/sizes-${stamp}`;
    const make = async (slug: string, title: string) => {
      const res = await page.request.post('/api/documents', {
        data: { space: 'wiki', path: folder, slug, title, content: `# ${title}\n` },
      });
      expect(res.ok(), await res.text()).toBeTruthy();
      return (await res.json()).document as { address: string };
    };
    const ledger = await make('ledger', `Ledger ${stamp}`);
    await make('almanac', `Almanac ${stamp}`);
    const look = (l: import('@playwright/test').Locator) =>
      l.evaluate((e) => {
        const s = getComputedStyle(e);
        return { size: s.fontSize, weight: s.fontWeight, color: s.color };
      });

    // In the tree, a folder's name is its row's size, weight and colour, and
    // a page's size beside it.
    await page.goto(`/d/${ledger.address}`);
    const tree = page.getByRole('tree', { name: 'Spaces' });
    const name = tree.getByRole('treeitem', { name: `Sizes ${stamp}`, exact: true });
    const other = tree.getByRole('treeitem', { name: `Almanac ${stamp}` });
    await expect(other).toBeVisible();
    expect(await look(name)).toEqual(await look(name.locator('..')));
    expect((await look(name)).size).toBe((await look(other)).size);
    // The folder whose page is open is bold, as the page being read is.
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    await expect(name).toHaveAttribute('aria-current', 'page');
    expect((await look(name)).weight).toBe('600');

    // A menu item's name is the item's size and colour; Delete… is red.
    const menu = await openAccountMenu(page);
    const items = await menu.getByRole('menuitem').evaluateAll((els) =>
      els.map((e) => {
        const label = e.querySelector('.label')!;
        const [a, b] = [getComputedStyle(e), getComputedStyle(label)];
        return { name: label.textContent, item: [a.fontSize, a.color], label: [b.fontSize, b.color] };
      }),
    );
    expect(items.length).toBeGreaterThan(2);
    for (const i of items) expect(i.label, i.name ?? '').toEqual(i.item);
    await page.keyboard.press('Escape');
    await page.goto(`/d/${ledger.address}`);
    await page.locator('.topbar').getByRole('button', { name: 'More', exact: true }).click();
    const actions = page.getByRole('menu', { name: 'Document actions' });
    const del = actions.getByRole('menuitem', { name: /Delete/ });
    const first = actions.getByRole('menuitem').first();
    expect(await look(del.locator('.label'))).toEqual(await look(del));
    expect((await look(del)).color).not.toBe((await look(first)).color);
    await page.keyboard.press('Escape');
    assertClean();
  });

  test('a space is listed once it holds something', async ({ page, browser }) => {
    const stamp = Date.now();
    const fresh = { email: `fresh-${stamp}@codna.test`, name: `Fresh ${stamp}`, password: 'a-fresh-password-here' };
    await createPerson(page.request, fresh);
    const ctx = await browser.newContext();
    const them = await ctx.newPage();
    const assertClean = failOnConsoleErrors(them);
    await signInAs(them, fresh);

    // Someone new has nothing in Raw or Output: only Wiki, the place to start.
    const aside = them.locator('aside');
    await expect(aside.locator('a[href="/browse?space=wiki"]')).toBeVisible();
    await expect(aside.locator('a[href="/browse?space=raw"]')).toHaveCount(0);
    await expect(aside.locator('a[href="/browse?space=output"]')).toHaveCount(0);

    // Filing something into Raw lists it at once, without a reload.
    await them.goto('/upload');
    await them.getByText('Or paste something').click();
    await them.getByLabel('What is it').fill(`Notes ${stamp}`);
    await them.getByLabel('Content').fill('Pasted for the sidebar test.');
    await them.getByRole('button', { name: 'File into raw' }).click();
    await expect(them.getByTestId('upload-result')).toContainText(`Notes ${stamp}`);
    await expect(aside.locator('a[href="/browse?space=raw"]')).toBeVisible();
    assertClean();
    await ctx.close();
  });

  test('a skip link is the first tab stop and lands on the content', async ({ page }) => {
    await signIn(page);
    // Of a page as it loads: after a navigation inside the app, focus is
    // already in the page (shell-keys.spec.ts).
    await page.reload();
    await expect(page.locator('main#main')).toBeVisible();
    await page.keyboard.press('Tab');
    await expect(page.getByRole('link', { name: 'Skip to content' })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page.locator('#main')).toBeFocused();
  });

  test('the sidebar is as wide as its edge is dragged, by pointer or keyboard, and stays so', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    await signIn(page);
    const aside = page.locator('aside#sidebar');
    const width = async () => Math.round((await aside.boundingBox())!.width);
    const edge = page.getByRole('separator', { name: 'Sidebar width' });
    await expect.poll(width).toBe(248);
    await expect(edge).toHaveAttribute('aria-valuenow', '248');

    const drag = async (by: number) => {
      const box = (await edge.boundingBox())!;
      const x = box.x + box.width / 2;
      await page.mouse.move(x, 400);
      await page.mouse.down();
      await page.mouse.move(x + by, 400, { steps: 5 });
      await page.mouse.up();
    };
    await drag(100);
    await expect.poll(width).toBe(348);
    await expect(edge).toHaveAttribute('aria-valuenow', '348');
    // Text was not selected on the way.
    expect(await page.evaluate(() => String(getSelection()))).toBe('');

    // Kept for next time, and there from the first paint.
    await page.reload();
    await expect.poll(width).toBe(348);

    // Never narrower than 200px.
    await drag(-200);
    await expect.poll(width).toBe(200);

    // From the keyboard: End is as wide as the window allows, the arrows
    // move it 16px.
    await edge.focus();
    await page.keyboard.press('End');
    await expect.poll(width).toBe(480);
    await page.keyboard.press('ArrowLeft');
    await expect.poll(width).toBe(464);
    await expect(edge).toHaveAttribute('aria-valuenow', '464');

    // A smaller window narrows it so the page keeps 560px, and the choice
    // comes back once there is room again.
    await page.setViewportSize({ width: 900, height: 800 });
    await expect.poll(width).toBe(340);
    await expect(edge).toHaveAttribute('aria-valuemax', '340');
    await page.setViewportSize({ width: 1280, height: 800 });
    await expect.poll(width).toBe(464);

    // A double click puts the usual width back, as no choice at all.
    await edge.dblclick();
    await expect.poll(width).toBe(248);
    expect(await page.evaluate(() => localStorage.getItem('codna.sidebar'))).toBeNull();
    assertClean();
  });

  test('? opens the shortcuts sheet and / opens search', async ({ page }) => {
    await signIn(page);
    await page.keyboard.press('Shift+?');
    const sheet = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
    await expect(sheet).toBeVisible();
    await expect(sheet).toContainText('Search');
    await page.keyboard.press('Escape');
    await expect(sheet).toBeHidden();

    await page.keyboard.press('/');
    const box = page.getByRole('combobox', { name: 'Search documents' });
    await expect(box).toBeFocused();
    // Typing a slash into the focused field is typing, not a shortcut.
    await page.keyboard.type('a/b');
    await expect(box).toHaveValue('a/b');
  });
});

test.describe('Phone', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test('the sidebar is a drawer that traps focus and closes on Escape or navigation', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    const menu = page.getByRole('button', { name: 'Menu', exact: true });
    await expect(menu).toHaveAttribute('aria-expanded', 'false');
    await expect(page.getByRole('dialog', { name: 'Navigation' })).toBeHidden();
    // A drawer has no edge to drag.
    await expect(page.getByRole('separator', { name: 'Sidebar width' })).toHaveCount(0);

    await menu.click();
    const drawer = page.getByRole('dialog', { name: 'Navigation' });
    await expect(drawer).toBeVisible();
    await expect(menu).toHaveAttribute('aria-expanded', 'true');

    // Tabbing round and round never reaches the page behind: it is inert.
    // Between the last control and the first, focus passes through the
    // document itself (the browser's own chrome in a real window), which is
    // still not the page's content.
    for (let i = 0; i < 15; i++) {
      await page.keyboard.press('Tab');
      const escaped = await page.evaluate(() => {
        const el = document.activeElement;
        return el !== null && el !== document.body && el !== document.documentElement && el.closest('dialog') === null;
      });
      expect(escaped, `focus escaped the drawer on tab ${i + 1}`).toBe(false);
    }

    await page.keyboard.press('Escape');
    await expect(drawer).toBeHidden();
    await expect(menu).toBeFocused();

    await menu.click();
    await drawer.getByRole('link', { name: 'Inbox' }).click();
    await expect(page).toHaveURL(/\/inbox$/);
    await expect(drawer).toBeHidden();

    // The top bar's search button opens search, ready to type into.
    await page.getByRole('button', { name: 'Search' }).click();
    await expect(page.getByRole('combobox', { name: 'Search documents' })).toBeFocused();
    assertClean();
  });
});

test.describe('Feedback', () => {
  test('saving says so, and deleting asks first', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: 'e2e', title: `Feedback ${stamp}`, slug: `feedback-${stamp}`, content: '# Feedback\n\nBefore.\n' },
    });
    expect(created.ok()).toBeTruthy();
    await page.goto(`/d/wiki:e2e/feedback-${stamp}`);

    // Edit puts the cursor in the editor.
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    const editor = page.getByLabel('Document content');
    await expect(editor).toBeFocused();
    await editor.fill('# Feedback\n\nAfter.\n');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    await expect(page.locator('.prose')).toContainText('After.');
    // And focus came back to Edit.
    await expect(page.getByRole('button', { name: 'Edit', exact: true })).toBeFocused();

    // Delete asks, and Cancel is the safe answer -- which hands focus back to
    // the menu Delete was chosen from.
    await documentAction(page, 'Delete…');
    const dialog = page.getByRole('dialog', { name: /Delete/ });
    await expect(dialog).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused();
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
    await expect(page.getByRole('heading', { name: `Feedback ${stamp}` })).toBeVisible();
    await expect(page.locator('.topbar').getByRole('button', { name: 'More', exact: true })).toBeFocused();

    await documentAction(page, 'Delete…');
    await page.getByRole('dialog', { name: /Delete/ }).getByRole('button', { name: 'Delete' }).click();
    await expect(page).toHaveURL(/\/$/);
    await expect(page.getByRole('status').filter({ hasText: 'Deleted' })).toBeVisible();
    assertClean();
  });

  test('a panel says whether it is open, and gives focus back to what opened it', async ({ page }) => {
    await signIn(page);
    await page.goto('/d/wiki:codna/permissions');
    const more = page.locator('.topbar').getByRole('button', { name: 'More', exact: true });
    const panel = page.locator('#history-panel');

    // From the More menu: closing returns to its button.
    await documentAction(page, 'Activity');
    await expect(panel).toBeVisible();
    await panel.getByRole('button', { name: 'Close' }).click();
    await expect(panel).toHaveCount(0);
    await expect(more).toBeFocused();

    // From "Updated" in the top bar: it says the panel is open, and gets focus back.
    const updated = page.locator('.topbar').getByRole('button', { name: /^Updated/ });
    await expect(updated).toHaveAttribute('aria-expanded', 'false');
    await updated.click();
    await expect(updated).toHaveAttribute('aria-expanded', 'true');
    await panel.getByRole('button', { name: 'Close' }).click();
    await expect(panel).toHaveCount(0);
    await expect(updated).toBeFocused();
  });
});
