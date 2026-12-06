import type { Locator, Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

/** The sidebar's tree from the keyboard: one Tab stop, the arrow keys, and
 *  the roles a screen reader reads it by (lib/tree-keys.ts). */

async function createDoc(page: Page, path: string, slug: string, title: string) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path, title, slug, content: `# ${title}\n\nBody of ${title}.\n` },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

/** A folder of two pages and a folder holding a third, and a page in a
 *  folder beside it. The titles start with letters nothing else shown in
 *  the tree starts with, for typing. */
async function makeFolder(page: Page) {
  const stamp = Date.now();
  const folder = `e2e/keys-${stamp}`;
  const xenon = await createDoc(page, folder, 'xenon', `Xenon ${stamp}`);
  const xylem = await createDoc(page, folder, 'xylem', `Xylem ${stamp}`);
  await createDoc(page, `${folder}/inner`, 'yarrow', `Yarrow ${stamp}`);
  const elsewhere = await createDoc(page, `${folder}-elsewhere`, 'away', `Away ${stamp}`);
  return { stamp, folder, xenon, xylem, elsewhere };
}

/** The row the tree's Tab stop is on. */
const stop = (tree: Locator) => tree.locator('[role="treeitem"][tabindex="0"]');

/** Whether a row is inside the sidebar's scrolling region's visible part. */
async function inView(page: Page, row: Locator) {
  const scroller = page.locator('aside .sidebar-scroll');
  await expect(async () => {
    const [box, at] = await Promise.all([scroller.boundingBox(), row.boundingBox()]);
    expect(at!.y).toBeGreaterThanOrEqual(box!.y);
    expect(at!.y + at!.height).toBeLessThanOrEqual(box!.y + box!.height + 1);
  }).toPass();
}

test.describe('The sidebar tree from the keyboard', () => {
  test('is one Tab stop, entered on the page being read, with a tree’s roles', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const { stamp, xenon } = await makeFolder(page);
    await page.goto(`/d/${xenon.address}`);

    const tree = page.getByRole('tree', { name: 'Spaces' });
    const here = tree.getByRole('treeitem', { name: `Xenon ${stamp}` });
    await expect(here).toHaveAttribute('aria-current', 'page');

    // Spaces are the first level and say whether they are open; a folder
    // owns the group listing what is in it; a page is a leaf.
    await expect(tree.getByRole('treeitem', { name: 'Wiki', exact: true, level: 1, expanded: true })).toBeVisible();
    const keys = tree.getByRole('treeitem', { name: `Keys ${stamp}`, exact: true, level: 3, expanded: true });
    await expect(keys).toBeVisible();
    const owned = page.locator(`[id="${await keys.getAttribute('aria-owns')}"]`);
    await expect(owned).toHaveAttribute('role', 'group');
    await expect(owned.getByRole('treeitem', { name: `Xenon ${stamp}` })).toBeVisible();
    await expect(tree.getByRole('treeitem', { name: 'Inner', exact: true, level: 4, expanded: false })).toBeVisible();
    await expect(here).toHaveAttribute('aria-level', '4');
    await expect(here).not.toHaveAttribute('aria-expanded');

    // Exactly one row is in the Tab order, and no chevron is.
    await expect(stop(tree)).toHaveCount(1);
    await expect(stop(tree)).toHaveAccessibleName(`Xenon ${stamp}`);
    await expect(page.locator('aside .chev').first()).toBeAttached();
    await expect(page.locator('aside .chev:not([tabindex="-1"])')).toHaveCount(0);

    // Tab enters on the page being read; Tab again leaves the tree.
    const before = page.locator('aside').getByRole('button', { name: 'Collapse all folders' });
    await before.focus();
    await page.keyboard.press('Tab');
    await expect(here).toBeFocused();
    await page.keyboard.press('Tab');
    // Out of the tree, the next stop is the sidebar's foot.
    await expect(page.locator('aside').getByRole('link', { name: 'Trash' })).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await expect(here).toBeFocused();

    // Moved through, the tree keeps the place: Tab comes back to it.
    await page.keyboard.press('ArrowDown');
    const xylem = tree.getByRole('treeitem', { name: `Xylem ${stamp}` });
    await expect(xylem).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await expect(before).toBeFocused();
    await page.keyboard.press('Tab');
    await expect(xylem).toBeFocused();
    await expect(stop(tree)).toHaveCount(1);
    assertClean();
  });

  test('walks, opens and closes with the arrows, and follows a row with Enter', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const { stamp, folder, xenon, elsewhere } = await makeFolder(page);
    await page.goto(`/d/${xenon.address}`);

    const tree = page.getByRole('tree', { name: 'Spaces' });
    const row = (name: string) => tree.getByRole('treeitem', { name, exact: true });
    const inner = row('Inner');
    const keys = row(`Keys ${stamp}`);
    const yarrow = row(`Yarrow ${stamp}`);
    await row(`Xenon ${stamp}`).focus();

    // Up to the folder above the pages; Right opens it and stays on it.
    await page.keyboard.press('ArrowUp');
    await expect(inner).toBeFocused();
    await expect(inner).toHaveAttribute('aria-expanded', 'false');
    await page.keyboard.press('ArrowRight');
    await expect(inner).toHaveAttribute('aria-expanded', 'true');
    await expect(inner).toBeFocused();
    // Right again steps into it; on a page it does nothing.
    await expect(yarrow).toBeVisible();
    await page.keyboard.press('ArrowRight');
    await expect(yarrow).toBeFocused();
    await expect(yarrow).toHaveAttribute('aria-level', '5');
    await page.keyboard.press('ArrowRight');
    await expect(yarrow).toBeFocused();
    // Left goes back out to the folder, then closes it, then goes up.
    await page.keyboard.press('ArrowLeft');
    await expect(inner).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(inner).toHaveAttribute('aria-expanded', 'false');
    await expect(yarrow).toHaveCount(0);
    await expect(inner).toBeFocused();
    await page.keyboard.press('ArrowLeft');
    await expect(keys).toBeFocused();

    // Space opens and closes a folder, as its chevron does. It is left open,
    // by the reader's hand, which matters at the end.
    await page.keyboard.press('ArrowDown');
    await expect(inner).toBeFocused();
    await page.keyboard.press(' ');
    await expect(inner).toHaveAttribute('aria-expanded', 'true');
    await page.keyboard.press(' ');
    await expect(inner).toHaveAttribute('aria-expanded', 'false');
    await page.keyboard.press(' ');
    await expect(inner).toHaveAttribute('aria-expanded', 'true');

    // Home and End reach the ends of what is shown, scrolled into view.
    await page.keyboard.press('End');
    const lastRow = tree.getByRole('treeitem').last();
    await expect(lastRow).toBeFocused();
    await inView(page, lastRow);
    await page.keyboard.press('Home');
    await expect(row('Wiki')).toBeFocused();
    await inView(page, row('Wiki'));

    // A space closes and opens like a folder.
    await page.keyboard.press('ArrowLeft');
    await expect(row('Wiki')).toHaveAttribute('aria-expanded', 'false');
    await expect(keys).toHaveCount(0);
    await page.keyboard.press('ArrowRight');
    await expect(row('Wiki')).toHaveAttribute('aria-expanded', 'true');
    await expect(keys).toBeVisible();

    // Enter follows a page's link, as a click does, and the row is marked.
    await row(`Xylem ${stamp}`).focus();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/d/wiki:${folder}/xylem$`));
    await expect(row(`Xylem ${stamp}`)).toHaveAttribute('aria-current', 'page');
    // A folder's leads to its page.
    await inner.focus();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/browse\\?space=wiki&path=e2e(%2F|/)keys-${stamp}(%2F|/)inner$`));
    await expect(inner).toHaveAttribute('aria-current', 'page');

    // Opened from the keyboard is opened by hand. Going somewhere else closes
    // the folders that were opened only to show the last place, Keys among
    // them, and leaves Inner open inside it.
    await page.goto(`/d/${elsewhere.address}`);
    await expect(row(`Away ${stamp}`)).toHaveAttribute('aria-current', 'page');
    await expect(keys).toHaveAttribute('aria-expanded', 'false');
    await keys.focus();
    await page.keyboard.press('ArrowRight');
    await expect(inner).toHaveAttribute('aria-expanded', 'true');
    await expect(yarrow).toBeVisible();
    assertClean();
  });

  test('typing a name moves to it, and a typed letter is not a shortcut there', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const { stamp, xenon } = await makeFolder(page);
    await page.goto(`/d/${xenon.address}`);

    const tree = page.getByRole('tree', { name: 'Spaces' });
    const row = (name: string) => tree.getByRole('treeitem', { name, exact: true });
    await row(`Xenon ${stamp}`).focus();

    // The next row starting with the letter; the same letter again goes on,
    // round to the top.
    await page.keyboard.press('x');
    await expect(row(`Xylem ${stamp}`)).toBeFocused();
    await page.keyboard.press('x');
    await expect(row(`Xenon ${stamp}`)).toBeFocused();
    // Letters typed together narrow to a name: "xe" passes Xylem for Xenon.
    await page.waitForTimeout(700);
    await page.keyboard.type('xe');
    await expect(row(`Xenon ${stamp}`)).toBeFocused();

    // "e" edits a page anywhere else; in the tree it is a letter typed.
    await page.keyboard.press('Home');
    await page.keyboard.press('e');
    await expect(row('E2E')).toBeFocused();
    await expect(page.locator('.cm-content')).toHaveCount(0);
    // "/" begins no name, and still searches.
    await page.keyboard.press('/');
    await expect(page.getByRole('combobox', { name: 'Search documents' })).toBeFocused();
    assertClean();
  });

  test('Collapse all leaves one Tab stop, on the first row when the page is hidden', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const { stamp, xenon } = await makeFolder(page);
    await page.goto(`/d/${xenon.address}`);

    const tree = page.getByRole('tree', { name: 'Spaces' });
    const row = (name: string) => tree.getByRole('treeitem', { name, exact: true });
    await expect(stop(tree)).toHaveAccessibleName(`Xenon ${stamp}`);

    await page.locator('aside').getByRole('button', { name: 'Collapse all folders' }).click();
    await expect(row(`Xenon ${stamp}`)).toHaveCount(0);
    await expect(stop(tree)).toHaveCount(1);
    await page.locator('aside').getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Graph' }).focus();
    await page.keyboard.press('Tab');
    await expect(row('Wiki')).toBeFocused();
    assertClean();
  });

  test('a row taken away live while it has focus hands focus to the row in its place', async ({ page, browser }) => {
    await signIn(page);
    const stamp = Date.now();
    const folder = `e2e/keys-live-${stamp}`;
    const xenon = await createDoc(page, folder, 'xenon', `Xenon ${stamp}`);
    const xylem = await createDoc(page, folder, 'xylem', `Xylem ${stamp}`);
    for (const doc of [xenon, xylem]) {
      const res = await page.request.post('/api/share', {
        data: { documents: [doc.address], recipient: DANA.email, permission: 'read' },
      });
      expect(res.ok(), await res.text()).toBeTruthy();
    }

    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    const assertClean = failOnConsoleErrors(dana);
    await signInAs(dana, DANA);
    // Her open pages hear a change once the live stream has answered.
    const stream = dana.waitForResponse((r) => new URL(r.url()).pathname === '/api/me/live');
    await dana.goto(`/d/${xenon.address}`);
    await stream;

    const tree = dana.getByRole('tree', { name: 'Spaces' });
    const row = (name: string) => tree.getByRole('treeitem', { name, exact: true });
    await row(`Xenon ${stamp}`).focus();
    await dana.keyboard.press('ArrowDown');
    await expect(row(`Xylem ${stamp}`)).toBeFocused();

    const revoked = await page.request.delete(`/api/documents/${xylem.id}/access?principal=${encodeURIComponent(DANA.email)}`);
    expect(revoked.ok(), await revoked.text()).toBeTruthy();
    await expect(row(`Xylem ${stamp}`)).toHaveCount(0);
    await expect(tree.locator('[role="treeitem"]:focus')).toHaveCount(1);
    await expect(stop(tree)).toHaveCount(1);
    // And the keys still work from there.
    await dana.keyboard.press('Home');
    await expect(row('Wiki')).toBeFocused();
    assertClean();
    await ctx.close();
  });
});

test.describe('The sidebar tree in the phone’s drawer', () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test('walks and follows from the keyboard there too', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const { stamp, folder, xenon } = await makeFolder(page);
    await page.goto(`/d/${xenon.address}`);

    await page.getByRole('button', { name: 'Menu', exact: true }).click();
    const drawer = page.getByRole('dialog', { name: 'Navigation' });
    await expect(drawer).toBeVisible();
    const tree = drawer.getByRole('tree', { name: 'Spaces' });
    const row = (name: string) => tree.getByRole('treeitem', { name, exact: true });
    await expect(stop(tree)).toHaveAccessibleName(`Xenon ${stamp}`);

    await stop(tree).focus();
    await page.keyboard.press('ArrowUp');
    await expect(row('Inner')).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(row(`Yarrow ${stamp}`)).toBeVisible();
    await page.keyboard.press('ArrowRight');
    await expect(row(`Yarrow ${stamp}`)).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(new RegExp(`/d/wiki:${folder}/inner/yarrow$`));
    await expect(drawer).toBeHidden();
    assertClean();
  });
});
