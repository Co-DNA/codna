import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

async function createDoc(page: Page, path: string, slug: string, title: string, tags: string[] = []) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path, title, slug, content: `# ${title}\n\nBody of ${title}.\n`, tags },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

/** Every screen that lists things is the same screen: a wide page, one
 *  header, one kind of row, and a filter that is one control. */
test.describe('List screens', () => {
  test('a list opens wider than a document, under one header with its one primary action', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await page.setViewportSize({ width: 1600, height: 900 });
    await signIn(page);

    for (const [url, title, action] of [
      ['/automations', 'Automations', 'New automation'],
      ['/browse?space=wiki', 'Wiki', 'New page'],
      ['/inbox', 'Inbox', null],
      ['/groups', 'Groups', null],
      ['/search?q=permissions', 'Results for “permissions”', null],
    ] as const) {
      await page.goto(url);
      const main = page.locator('#main');
      const heading = main.getByRole('heading', { level: 1 });
      await expect(heading).toHaveText(title);
      await expect(heading).toHaveCount(1);
      // Wider than the 720px reading measure, and no wider than 70rem.
      const width = (await main.locator('.wide-page').boundingBox())!.width;
      expect(width, `${url} is a wide page`).toBeGreaterThan(900);
      expect(width).toBeLessThanOrEqual(1120);
      if (action) {
        // One primary action, at the right of the title's row.
        const primary = main.locator('header .btn-primary');
        await expect(primary).toHaveCount(1);
        await expect(primary).toHaveText(action);
        const [h, b] = [(await heading.boundingBox())!, (await primary.boundingBox())!];
        expect(b.x).toBeGreaterThan(h.x + h.width);
        expect(Math.abs(b.y - h.y)).toBeLessThan(40);
      }
    }

    // A document keeps the reading measure.
    await page.goto('/d/wiki:codna/permissions');
    await expect(page.locator('.prose h2').first()).toBeVisible();
    expect((await page.locator('.prose').boundingBox())!.width).toBeLessThanOrEqual(720);
    assertClean();
  });

  test('a row is one target, and its own controls stay its own', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const folder = `e2e/rows-${stamp}`;
    const tag = `e2e-row-${stamp}`;
    await createDoc(page, folder, 'tagged', `Tagged ${stamp}`, [tag]);
    await createDoc(page, `${folder}/inner`, 'leaf', `Leaf ${stamp}`);

    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    const main = page.locator('#main');
    // A folder and a page are the same row: a tile, a title, one line.
    const folderRow = main.getByRole('region', { name: 'Folders' }).locator('li.list-row');
    const pageRow = main.getByRole('region', { name: 'Pages' }).locator('li.list-row').filter({ hasText: `Tagged ${stamp}` });
    for (const row of [folderRow, pageRow]) {
      await expect(row.locator('.list-row-icon')).toBeVisible();
      await expect(row.getByRole('link').first()).toHaveClass(/list-row-main/);
      expect((await row.boundingBox())!.height).toBeGreaterThanOrEqual(52);
    }
    await expect(folderRow).toContainText('Inner');
    await expect(folderRow).toContainText('1 page');

    // Anywhere on the row opens it: here, on the time at its right, which
    // is not inside the link's own box.
    const when = (await pageRow.locator('.list-row-when').boundingBox())!;
    await page.mouse.click(when.x + when.width / 2, when.y + when.height / 2);
    await expect(page).toHaveURL(new RegExp(`/d/wiki:${folder}/tagged$`));
    await page.goBack();

    // Its tag is a link of its own, over the row's.
    await pageRow.getByRole('link', { name: tag }).click();
    await expect(page).toHaveURL(new RegExp(`tags=${tag}`));
  });

  test('a filter is one Tab stop: arrows move within it, Enter chooses', async ({ page, browser }) => {
    await signIn(page);
    const stamp = Date.now();
    const folder = `e2e/filter-${stamp}`;
    const doc = await createDoc(page, folder, 'one', `One ${stamp}`);
    const shared = await page.request.post('/api/share', { data: { documents: [doc.address], recipient: DANA.email, permission: 'read' } });
    expect(shared.ok(), await shared.text()).toBeTruthy();

    // A folder's status: toggle buttons, the chosen one pressed.
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    const status = page.getByRole('group', { name: 'Status' });
    const all = status.getByRole('button', { name: 'All' });
    const draft = status.getByRole('button', { name: 'Draft' });
    await expect(all).toHaveAttribute('aria-pressed', 'true');
    await all.focus();
    await page.keyboard.press('ArrowRight');
    await expect(draft).toBeFocused();
    // Moving is not choosing.
    await expect(all).toHaveAttribute('aria-pressed', 'true');
    await page.keyboard.press('End');
    await expect(status.getByRole('button', { name: 'Trash' })).toBeFocused();
    await page.keyboard.press('Home');
    await page.keyboard.press('ArrowRight');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/status=draft/);
    await expect(draft).toHaveAttribute('aria-pressed', 'true');
    await expect(draft).toBeFocused();
    // One Tab stop: the next Tab is out of the group.
    await page.keyboard.press('Tab');
    await expect(status.locator(':focus')).toHaveCount(0);

    // The inbox's filter is the same control, and filters what is there.
    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    await dana.goto('/inbox');
    const show = dana.getByRole('group', { name: 'Show' });
    const news = dana.locator('.feed li').filter({ hasText: /gave you access/ }).first();
    await expect(news).toBeVisible();
    await show.getByRole('button', { name: 'Shared with you' }).click();
    await expect(show.getByRole('button', { name: 'Shared with you' })).toHaveAttribute('aria-pressed', 'true');
    await expect(show.getByRole('button', { name: 'All' })).toHaveAttribute('aria-pressed', 'false');
    await expect(news).toBeVisible();
    await show.getByRole('button', { name: 'Suggested edits' }).click();
    await expect(news).toHaveCount(0);
    await ctx.close();
  });
});

/** A list by keyboard (lib/listKeys.ts): rows are walked with the arrows or
 *  J and K, the list is one Tab stop, and the keys keep out of everything
 *  that is not a list. */
test.describe('Lists by keyboard', () => {
  /** A folder holding a folder and three pages, two of them tagged. */
  async function folderOfThree(page: Page) {
    const stamp = Date.now();
    const folder = `e2e/keys-${stamp}`;
    await createDoc(page, folder, 'alpha', `Alpha ${stamp}`, [`e2e-keys-a-${stamp}`]);
    await createDoc(page, folder, 'beta', `Beta ${stamp}`, [`e2e-keys-b-${stamp}`]);
    await createDoc(page, folder, 'gamma', `Gamma ${stamp}`);
    await createDoc(page, `${folder}/inner`, 'leaf', `Leaf ${stamp}`);
    const main = page.locator('#main');
    const row = (name: string) => main.locator('.list-rows > li').filter({ hasText: name });
    const line = (name: string) => row(name).locator('.list-row-main');
    return { stamp, folder, main, row, line };
  }

  test('rows are walked with the arrows or J and K, Enter opens, and going back lands on the row', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const { stamp, folder, main, line } = await folderOfThree(page);
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    await expect(line(`Gamma ${stamp}`)).toBeVisible();

    // From the page, where a navigation leaves focus: ↓ is the first row,
    // which is the folder, a row like the pages after it.
    await main.focus();
    await page.keyboard.press('ArrowDown');
    await expect(line('Inner')).toBeFocused();
    await page.keyboard.press('j');
    await expect(line(`Alpha ${stamp}`)).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(line(`Beta ${stamp}`)).toBeFocused();
    await page.keyboard.press('k');
    await expect(line(`Alpha ${stamp}`)).toBeFocused();
    await page.keyboard.press('ArrowUp');
    await expect(line('Inner')).toBeFocused();
    // An end is an end: the key stays in the list.
    await page.keyboard.press('ArrowUp');
    await expect(line('Inner')).toBeFocused();
    await page.keyboard.press('End');
    await expect(line(`Gamma ${stamp}`)).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(line(`Gamma ${stamp}`)).toBeFocused();
    await page.keyboard.press('Home');
    await expect(line('Inner')).toBeFocused();

    // Enter is the row's own link; back puts focus on the row it opened,
    // though the list loads its rows after the page comes back.
    await page.keyboard.press('j');
    await page.keyboard.press('j');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/d/wiki:${folder}/beta$`));
    await expect(page.locator('.prose')).toContainText(`Body of Beta ${stamp}`);
    await page.goBack();
    await expect(line(`Beta ${stamp}`)).toBeFocused();
    await page.keyboard.press('ArrowDown');
    await expect(line(`Gamma ${stamp}`)).toBeFocused();
    assertClean();
  });

  test('a list is one Tab stop: a row’s line, its own controls, then out', async ({ page }) => {
    await signIn(page);
    const { stamp, folder, main, row, line } = await folderOfThree(page);
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    await expect(line(`Gamma ${stamp}`)).toBeVisible();

    // One row is in the Tab order, the first until a key says otherwise.
    const inTabOrder = main.locator('.list-rows .list-row-main:not([tabindex="-1"])');
    await expect(inTabOrder).toHaveCount(1);
    await expect(inTabOrder).toContainText('Inner');
    await expect(row(`Alpha ${stamp}`).locator('a.tag')).toHaveAttribute('tabindex', '-1');

    await main.focus();
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('ArrowDown');
    await expect(line(`Alpha ${stamp}`)).toBeFocused();
    await expect(inTabOrder).toHaveCount(1);
    await expect(inTabOrder).toContainText(`Alpha ${stamp}`);
    // Its tag is the next Tab; the row below keeps its own out of the way.
    await expect(row(`Beta ${stamp}`).locator('a.tag')).toHaveAttribute('tabindex', '-1');
    await page.keyboard.press('Tab');
    await expect(row(`Alpha ${stamp}`).locator('a.tag')).toBeFocused();
    // And the Tab after that has left the rows, with three of them to go.
    await page.keyboard.press('Tab');
    await expect(main.locator('.list-rows :focus')).toHaveCount(0);
    // Back in, at the row that was left.
    await page.keyboard.press('Shift+Tab');
    await expect(row(`Alpha ${stamp}`).locator('a.tag')).toBeFocused();
    // From a row's own control the keys still walk the rows.
    await page.keyboard.press('ArrowDown');
    await expect(line(`Beta ${stamp}`)).toBeFocused();
  });

  test('the keys keep out of a document, a field, a dialog and a list with no rows', async ({ page }) => {
    await signIn(page);
    // A document has no rows: ↓ scrolls it, as it always did.
    await page.goto('/d/wiki:codna/permissions');
    await expect(page.locator('.prose h2').first()).toBeVisible();
    await page.locator('#main').focus();
    await page.keyboard.press('ArrowDown');
    await expect.poll(() => page.evaluate(() => window.scrollY)).toBeGreaterThan(0);

    // A field takes its letters.
    await page.goto('/search?q=permissions');
    const main = page.locator('#main');
    await expect(main.locator('.list-rows > li').first()).toBeVisible();
    const box = page.getByRole('searchbox', { name: 'Search', exact: true });
    await box.focus();
    await page.keyboard.press('End');
    await page.keyboard.type('jk');
    await expect(box).toHaveValue('permissionsjk');
    await expect(box).toBeFocused();

    // Under an open dialog the rows stay where they are.
    await main.focus();
    await page.keyboard.press('?');
    await expect(page.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeVisible();
    await page.keyboard.press('ArrowDown');
    await page.keyboard.press('j');
    await expect(main.locator('.list-rows :focus')).toHaveCount(0);
    await page.keyboard.press('Escape');

    // After G, the next key is the sequence's: G then J goes nowhere.
    await main.focus();
    await page.keyboard.press('g');
    await page.keyboard.press('j');
    await expect(main.locator('.list-rows :focus')).toHaveCount(0);
    await page.keyboard.press('j');
    await expect(main.locator('.list-rows > li').first().locator('.list-row-main')).toBeFocused();

    // A list with nothing in it has no rows to go to.
    await page.goto('/search?q=zzz-no-such-page-anywhere-zzz');
    await expect(main.getByText(/Nothing matches/)).toBeVisible();
    await main.focus();
    await page.keyboard.press('ArrowDown');
    await expect(main).toBeFocused();
  });

  test('Alt+↑ goes up one level, and the sheet of shortcuts lists the keys', async ({ page }) => {
    await signIn(page);
    const { stamp, folder, main, line } = await folderOfThree(page);
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(`${folder}/inner`)}`);
    await expect(line(`Leaf ${stamp}`)).toBeVisible();
    await main.focus();
    await page.keyboard.press('Alt+ArrowUp');
    await expect(page).toHaveURL(new RegExp(`/browse\\?space=wiki&path=e2e(%2F|/)keys-${stamp}$`));
    await expect(main.getByRole('heading', { level: 1 })).toHaveText(`Keys ${stamp}`);
    // From a row, too.
    await expect(line('Inner')).toBeVisible();
    await page.keyboard.press('ArrowDown');
    await expect(line('Inner')).toBeFocused();
    await page.keyboard.press('Alt+ArrowUp');
    await expect(page).toHaveURL(/\/browse\?space=wiki&path=e2e$/);
    await page.keyboard.press('Alt+ArrowUp');
    await expect(page).toHaveURL(/\/browse\?space=wiki$/);
    // A space has nothing above it.
    await page.keyboard.press('Alt+ArrowUp');
    await expect(page).toHaveURL(/\/browse\?space=wiki$/);

    await page.keyboard.press('?');
    const sheet = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
    await expect(sheet.getByRole('heading', { name: 'Lists' })).toBeVisible();
    await expect(sheet).toContainText('Next row, or J');
    await expect(sheet).toContainText('Previous row, or K');
    await expect(sheet).toContainText('Open the row');
    await expect(sheet).toContainText('Up one level');
    await page.keyboard.press('Escape');
    // The keys are a list's: away from one, the sheet does not offer them.
    await page.goto('/d/wiki:codna/permissions');
    await expect(page.locator('.prose h2').first()).toBeVisible();
    await page.locator('#main').focus();
    await page.keyboard.press('?');
    await expect(sheet).toBeVisible();
    await expect(sheet.getByRole('heading', { name: 'Lists' })).toHaveCount(0);
  });

  test('every list is walked the same: automations, groups and the inbox', async ({ page, browser }) => {
    await signIn(page);
    const stamp = Date.now();
    const made = await page.request.post('/api/automations', {
      data: {
        name: `keys ${stamp}`, kind: 'event', enabled: false, triggers: ['document.created'],
        scope: { tags: [`e2e-keys-${stamp}`] }, script: "export default function ({ actions }) { actions.log('seen') }",
      },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    const automation = (await made.json()).automation as { id: string };
    const doc = await createDoc(page, `e2e/keys-${stamp}`, 'shared', `Shared ${stamp}`);
    const shared = await page.request.post('/api/share', { data: { documents: [doc.address], recipient: DANA.email, permission: 'read' } });
    expect(shared.ok(), await shared.text()).toBeTruthy();

    try {
      // An automation's row: its line, then its switch and Edit, then out.
      await page.goto('/automations');
      const main = page.locator('#main');
      const row = main.locator('.list-rows > li').filter({ hasText: `keys ${stamp}` });
      await expect(row).toBeVisible();
      await main.focus();
      await page.keyboard.press('ArrowDown');
      await expect(main.locator('.list-rows > li').first().locator('.list-row-main')).toBeFocused();
      await row.locator('.list-row-main').focus();
      await page.keyboard.press('Tab');
      await expect(row.getByRole('switch', { name: `Run keys ${stamp}` })).toBeFocused();
      await page.keyboard.press('Tab');
      await expect(row.getByRole('link', { name: 'Edit' })).toBeFocused();
      await page.keyboard.press('Tab');
      await expect(main.locator('.list-rows :focus')).toHaveCount(0);

      // A group opens nothing, and is a stop all the same: its line takes
      // focus, and its Members button is the next Tab.
      await page.goto('/groups');
      const everyone = main.locator('.list-rows > li').filter({ hasText: 'Every person here' });
      await expect(everyone).toBeVisible();
      await main.focus();
      await page.keyboard.press('j');
      await expect(everyone.locator('.list-row-main')).toBeFocused();
    } finally {
      await page.request.delete(`/api/automations/${automation.id}`);
    }

    // The inbox's rows keep their own controls: the keys stop on the first.
    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    await dana.goto('/inbox');
    const rows = dana.locator('#main .list-rows > li');
    await expect(rows.first()).toBeVisible();
    await dana.locator('#main').focus();
    await dana.keyboard.press('ArrowDown');
    await expect(rows.first().locator(':focus')).toHaveCount(1);
    if ((await rows.count()) > 1) {
      await dana.keyboard.press('j');
      await expect(rows.nth(1).locator(':focus')).toHaveCount(1);
      await dana.keyboard.press('k');
      await expect(rows.first().locator(':focus')).toHaveCount(1);
    }
    await ctx.close();
  });
});

/** A folder is only the pages whose address starts with it, so New folder
 *  makes one with its introduction page. It is asked for from a folder's
 *  header and from the palette, which also finds folders by name. */
test.describe('Making a folder, and finding one', () => {
  test('a list, a folder and New folder, by keyboard alone', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const name = `Keyboard ${stamp}`;
    const main = page.locator('#main');
    const palette = page.getByRole('dialog', { name: 'Quick open' });
    const dialog = page.getByRole('dialog', { name: 'New folder in Wiki' });
    const here = new RegExp(`/browse\\?space=wiki&path=keyboard-${stamp}$`);
    /** Tab, until the header's button of that name has focus. */
    const tabTo = async (button: string) => {
      const target = main.getByRole('button', { name: button, exact: true });
      for (let i = 0; i < 8 && !(await target.evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press('Tab');
      await expect(target).toBeFocused();
    };

    // To the wiki by its two keys, and to New folder by Tab.
    await page.goto('/');
    await expect(main).toBeVisible();
    await page.keyboard.press('g');
    await page.keyboard.press('w');
    await expect(page).toHaveURL(/\/browse\?space=wiki$/);
    await expect(main.getByRole('heading', { level: 1 })).toHaveText('Wiki');
    // The page has focus after the navigation, so Tab starts in it.
    await expect(main).toBeFocused();
    await tabTo('New folder');
    await page.keyboard.press('Enter');
    await expect(dialog).toBeVisible();
    await expect(dialog.getByLabel('Name')).toBeFocused();
    await expect(dialog).toContainText('A folder is made with an introduction page, shown at its top.');

    // No name is refused in place, saying what to do.
    await page.keyboard.press('Enter');
    await expect(dialog.getByRole('alert')).toContainText('A folder needs a name');
    await expect(dialog.getByLabel('Name')).toBeFocused();
    await page.keyboard.type(name);
    await expect(dialog.getByRole('alert')).toHaveCount(0);
    await expect(dialog).toContainText(`wiki:keyboard-${stamp}/`);
    await page.keyboard.press('Enter');

    // Made: on its screen, said once, and in the sidebar's tree.
    await expect(page).toHaveURL(here);
    await expect(page.getByRole('status').filter({ hasText: 'Folder made' })).toBeVisible();
    await expect(dialog).toHaveCount(0);
    await expect(main.getByRole('heading', { level: 1 })).toHaveText(name);
    await expect(page.locator('aside').getByRole('treeitem', { name, exact: true }).first()).toBeVisible();
    // Its introduction is at its top: the first row, which Enter opens.
    const intro = main.getByRole('link', { name: new RegExp(`About this folder.*${name}`) });
    await expect(intro).toBeVisible();
    await page.keyboard.press('ArrowDown');
    await expect(intro).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/d/wiki:keyboard-${stamp}/index$`));
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(name);
    await expect(page.locator('.prose')).toContainText(`Say what belongs in ${name} and who looks after it.`);
    // Back, by the browser's own key: on the row that was opened.
    await page.goBack();
    await expect(intro).toBeFocused();

    // The same name again, from the palette's own New folder: refused beside
    // the field, with the folder that is there one Tab away.
    await page.keyboard.press('g');
    await page.keyboard.press('w');
    await expect(page).toHaveURL(/\/browse\?space=wiki$/);
    await page.keyboard.press('ControlOrMeta+k');
    await expect(palette.getByRole('option', { name: 'New page' })).toBeVisible();
    await expect(palette.getByRole('listbox')).toHaveAttribute('aria-busy', 'false');
    await page.keyboard.press('End');
    await expect(palette.getByRole('option', { name: 'New folder' })).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Enter');
    await expect(palette).toBeHidden();
    await expect(dialog).toBeVisible();
    await page.keyboard.type(name.toLowerCase());
    await expect(dialog.getByRole('alert')).toContainText(`There is already a folder called ${name} here`);
    await page.keyboard.press('Enter');
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Tab');
    await expect(dialog.getByRole('link', { name: `Open ${name}` })).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(here);
    await expect(dialog).toHaveCount(0);

    // And found again by its name, from anywhere: "Folder in Wiki".
    await page.keyboard.press('g');
    await page.keyboard.press('h');
    await expect(page).toHaveURL(/\/$/);
    await page.keyboard.press('ControlOrMeta+k');
    await page.keyboard.type(`keyboard ${stamp}`);
    const found = palette.getByRole('option', { name: new RegExp(`^${name} Folder in Wiki$`) });
    await expect(found).toBeVisible();
    await expect(palette.getByRole('listbox')).toHaveAttribute('aria-busy', 'false');
    for (let i = 0; i < 12 && (await found.getAttribute('aria-selected')) !== 'true'; i++) await page.keyboard.press('ArrowDown');
    await expect(found).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(here);
    await expect(main.getByRole('heading', { level: 1 })).toHaveText(name);
    assertClean();
  });

  test('New folder is made inside the folder being looked at, and a slip says what was probably meant', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const folder = `e2e/make-${stamp}`;
    await createDoc(page, `${folder}/runbooks`, 'deploys', `Deploys ${stamp}`);
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    const main = page.locator('#main');
    const button = main.getByRole('button', { name: 'New folder' });
    // A second button, beside the header's one primary action.
    await expect(button).not.toHaveClass(/btn-primary/);
    await button.click();
    const dialog = page.getByRole('dialog', { name: `New folder in Wiki › E2E › Make ${stamp}` });
    await expect(dialog).toBeVisible();
    const field = dialog.getByLabel('Name');

    // One letter off a folder that is here: said, and not refused.
    await field.fill('Runbook');
    await expect(dialog).toContainText('Did you mean Runbooks? It is already here.');
    await expect(dialog.getByRole('alert')).toHaveCount(0);
    // The folder that is here: refused, however the name is written.
    await field.fill('RUNBOOKS');
    await expect(dialog.getByRole('alert')).toContainText('There is already a folder called Runbooks here. Choose another name, or open that one.');
    await dialog.getByRole('button', { name: 'Make folder' }).click();
    await expect(dialog).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`path=e2e(%2F|/)make-${stamp}$`));

    // Cancel makes nothing, and gives focus back to what opened it.
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toHaveCount(0);
    await expect(button).toBeFocused();

    // A new name: made in this folder, as its introduction page, titled as typed.
    await button.click();
    await expect(field).toHaveValue('');
    await field.fill('Vendor Notes');
    await expect(dialog).toContainText(`wiki:${folder}/vendor-notes/`);
    await dialog.getByRole('button', { name: 'Make folder' }).click();
    await expect(page).toHaveURL(new RegExp(`path=e2e(%2F|/)make-${stamp}(%2F|/)vendor-notes$`));
    await expect(page.getByRole('status').filter({ hasText: 'Folder made' })).toBeVisible();
    await expect(main.getByRole('heading', { level: 1 })).toHaveText('Vendor notes');
    await expect(main.getByRole('link', { name: /About this folder.*Vendor Notes/ })).toBeVisible();
    const made = await page.request.get(`/api/documents/by-address?address=${encodeURIComponent(`wiki:${folder}/vendor-notes/index`)}`);
    expect(made.ok(), await made.text()).toBeTruthy();
    expect(((await made.json()).document as { title: string }).title).toBe('Vendor Notes');

    // The sidebar's tree has it, and so has the folder it was made in.
    await expect(page.locator('aside').getByRole('treeitem', { name: 'Vendor notes', exact: true })).toBeVisible();
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    await expect(main.getByRole('region', { name: 'Folders' }).getByRole('link', { name: /^Vendor notes/ })).toContainText('1 page');

    // Raw is never written by hand: no folder is made there.
    await page.goto('/browse?space=raw');
    await expect(main.getByRole('heading', { level: 1 })).toHaveText('Raw');
    await expect(main.getByRole('button', { name: 'New folder' })).toHaveCount(0);
    assertClean();
  });

  test('the palette offers what can be made where the person is, and finds a folder by a word of its place', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const folder = `e2e/find-${stamp}`;
    await createDoc(page, `${folder}/quarterly-plans`, 'q1', `Q1 ${stamp}`);
    const palette = page.getByRole('dialog', { name: 'Quick open' });

    // With nothing typed: what was opened lately, then what can be made.
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    await expect(page.locator('#main').getByRole('heading', { level: 1 })).toHaveText(`Find ${stamp}`);
    await page.keyboard.press('ControlOrMeta+k');
    await expect(palette.getByText('Create', { exact: true })).toBeVisible();
    await expect(palette.getByRole('option', { name: 'New page' })).toBeVisible();
    // New folder starts in the folder being looked at.
    await palette.getByRole('option', { name: 'New folder' }).click();
    const dialog = page.getByRole('dialog', { name: `New folder in Wiki › E2E › Find ${stamp}` });
    await expect(dialog).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(dialog).toHaveCount(0);

    // Typing its name offers it too; typing something else does not.
    await page.keyboard.press('ControlOrMeta+k');
    await palette.getByRole('combobox').fill('new fo');
    await expect(palette.getByRole('option', { name: 'New folder' })).toBeVisible();
    await expect(palette.getByRole('option', { name: 'New page' })).toHaveCount(0);
    // Its whole name typed is what Enter means, whatever pages mention it.
    await palette.getByRole('combobox').fill('New folder');
    await expect(palette.getByRole('listbox')).toHaveAttribute('aria-busy', 'false');
    await expect(palette.getByRole('option', { name: 'New folder', exact: true })).toHaveAttribute('aria-selected', 'true');
    await palette.getByRole('combobox').fill('old');
    await expect(palette.getByRole('option', { name: /Search for/ })).toBeVisible();
    await expect(palette.getByRole('option', { name: 'New folder' })).toHaveCount(0);

    // A folder is found by its name as read, and says where it is.
    await palette.getByRole('combobox').fill(`quarterly find ${stamp}`);
    const found = palette.getByRole('option', { name: `Quarterly plans Folder in Wiki › E2E › Find ${stamp}` });
    await expect(found).toBeVisible();
    // "Search for…" stays the last row.
    await expect(palette.getByRole('option').last()).toContainText('Search for');
    await found.click();
    await expect(page).toHaveURL(new RegExp(`path=e2e(%2F|/)find-${stamp}(%2F|/)quarterly-plans$`));
    await expect(page.locator('#main').getByRole('heading', { level: 1 })).toHaveText('Quarterly plans');

    // Picking a page to link to offers pages only.
    await page.goto(`/d/wiki:${folder}/quarterly-plans/q1`);
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(page.locator('.cm-content')).toBeFocused();
    await page.getByRole('button', { name: 'Link to a page' }).click();
    const picker = page.getByRole('dialog', { name: 'Link to a document' });
    await expect(picker).toBeVisible();
    await expect(picker.getByRole('listbox')).toHaveAttribute('aria-busy', 'false');
    await expect(picker.getByRole('option', { name: 'New folder' })).toHaveCount(0);
    await picker.getByRole('combobox').fill(`quarterly find ${stamp}`);
    await expect(picker.getByRole('listbox')).toHaveAttribute('aria-busy', 'false');
    await expect(picker.getByRole('option', { name: /Folder in Wiki/ })).toHaveCount(0);
  });
});
