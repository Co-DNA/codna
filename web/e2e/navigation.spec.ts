import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

async function createDoc(page: Page, path: string, slug: string, title: string, tags: string[] = []) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path, title, slug, content: `# ${title}\n\nBody of ${title}.\n`, tags },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return `wiki:${path}/${slug}`;
}

test.describe('Finding things', () => {
  test('the sidebar tree opens to the document being read, and walks folders', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const folder = `e2e/nav-${stamp}`;
    const a = await createDoc(page, folder, 'alpha', `Alpha ${stamp}`);
    await createDoc(page, `${folder}/deeper`, 'beta', `Beta ${stamp}`);
    // A sibling folder sharing a prefix must not be swept in anywhere.
    await createDoc(page, `${folder}-old`, 'gamma', `Gamma ${stamp}`);

    await page.goto(`/d/${a}`);
    const aside = page.locator('aside');
    // Revealed: wiki, e2e and the folder are open, and the page is marked.
    await expect(aside.getByRole('treeitem', { name: `Alpha ${stamp}` })).toHaveAttribute('aria-current', 'page');
    // The row says whether it is open; its chevron, hidden from assistive
    // technology, opens it with the mouse.
    const deeper = aside.getByRole('treeitem', { name: 'Deeper', exact: true });
    await expect(deeper).toHaveAttribute('aria-expanded', 'false');
    await aside.getByRole('button', { name: 'Expand Deeper', includeHidden: true }).click();
    await expect(deeper).toHaveAttribute('aria-expanded', 'true');
    await aside.getByRole('treeitem', { name: `Beta ${stamp}` }).click();
    await expect(page).toHaveURL(new RegExp(`/d/wiki:${folder}/deeper/beta$`));
    await expect(aside.getByRole('treeitem', { name: `Beta ${stamp}` })).toHaveAttribute('aria-current', 'page');
    assertClean();
  });

  test('crumbs lead to the folder, which lists only what is in it', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const folder = `e2e/nav-${stamp}`;
    const a = await createDoc(page, folder, 'alpha', `Alpha ${stamp}`);
    await createDoc(page, folder, 'beta', `Beta ${stamp}`);
    await createDoc(page, `${folder}-old`, 'gamma', `Gamma ${stamp}`);

    await page.goto(`/d/${a}`);
    await page.getByRole('navigation', { name: 'Location' }).getByRole('link', { name: `Nav ${stamp}` }).click();
    await expect(page).toHaveURL(new RegExp(`/browse\\?space=wiki&path=e2e(%2F|/)nav-${stamp}$`));
    // The sidebar tree still shows these too; the listing is what is tested.
    const main = page.locator('#main');
    await expect(main.getByRole('heading', { name: `Nav ${stamp}` })).toBeVisible();
    await expect(main.getByRole('link', { name: `Alpha ${stamp}` })).toBeVisible();
    await expect(main.getByRole('link', { name: `Beta ${stamp}` })).toBeVisible();
    await expect(main.getByRole('link', { name: `Gamma ${stamp}` })).toHaveCount(0);
    // The header's one primary action makes a page here.
    await expect(main.getByRole('link', { name: 'New page' })).toHaveAttribute('href', new RegExp(`path=e2e(%2F|/)nav-${stamp}`));
  });

  test('tags narrow a listing, from the URL or a chip', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-tag-${stamp}`;
    await createDoc(page, 'e2e', `tagged-${stamp}`, `Tagged ${stamp}`, [tag]);
    await createDoc(page, 'e2e', `untagged-${stamp}`, `Untagged ${stamp}`);

    await page.goto(`/browse?space=wiki&tags=${tag}`);
    await expect(page.getByRole('link', { name: `Tagged ${stamp}` })).toBeVisible();
    await expect(page.getByRole('link', { name: `Untagged ${stamp}` })).toHaveCount(0);

    await page.goto('/browse?space=wiki&all=1');
    await page.locator('#main a.tag', { hasText: tag }).first().click();
    await expect(page).toHaveURL(new RegExp(`tags=${tag}`));
    await expect(page.getByRole('link', { name: `Untagged ${stamp}` })).toHaveCount(0);
  });

  test('a listing pages and sorts', async ({ page }) => {
    await signIn(page);
    await page.goto('/browse?space=wiki&all=1&limit=5');
    const rows = page.locator('#main a[href^="/d/"]');
    await expect(rows).toHaveCount(5);
    await page.getByRole('button', { name: 'Load more' }).click();
    await expect.poll(async () => rows.count()).toBeGreaterThan(5);

    await page.goto('/browse?space=wiki&all=1&limit=5&sort=title');
    const titles = await page.locator('#main a[href^="/d/"] .list-row-title').allTextContents();
    const sorted = [...titles].sort((x, y) => x.toLowerCase().localeCompare(y.toLowerCase()));
    expect(titles).toEqual(sorted);
  });

  test('search pages, scopes to a folder, and works from its own box', async ({ page }) => {
    await signIn(page);
    await page.goto('/search?q=codna&per_page=5');
    await expect(page.locator('#main .list-row').first()).toBeVisible();
    await page.getByRole('link', { name: 'Next' }).click();
    await expect(page).toHaveURL(/page=2/);
    await expect(page.locator('#main .list-row').first()).toBeVisible();

    await page.goto('/search?q=permissions&space=wiki&path=codna');
    await expect(page.getByText(/^In Wiki › Codna/)).toBeVisible();
    // Each result says where it lives, as folders, not as an address.
    for (const place of await page.locator('#main .list-row .where').allTextContents()) {
      expect(place).toMatch(/^Codna\b/);
    }

    await page.goto('/search');
    const box = page.getByRole('searchbox', { name: 'Search', exact: true });
    await expect(box).toBeVisible();
    await box.fill('permissions');
    await box.press('Enter');
    await expect(page).toHaveURL(/q=permissions/);
    await expect(page.locator('#main .list-row').first()).toBeVisible();
  });
  test('a folder opens by its name, and shows its folders, then its own pages', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const folder = `e2e/open-${stamp}`;
    const handbook = await createDoc(page, folder, 'handbook', `Handbook ${stamp}`);
    await createDoc(page, folder, 'index', `About ${stamp}`);
    await createDoc(page, `${folder}/runbooks`, 'deploys', `Deploys ${stamp}`);
    await createDoc(page, `${folder}/runbooks/incidents`, 'sev1', `Sev1 ${stamp}`);

    // The folder's name in the sidebar is a link to its page.
    await page.goto(`/d/${handbook}`);
    const aside = page.locator('aside');
    await aside.getByRole('treeitem', { name: new RegExp(`^Open ${stamp}`) }).click();
    await expect(page).toHaveURL(new RegExp(`/browse\\?space=wiki&path=e2e(%2F|/)open-${stamp}$`));
    await expect(aside.getByRole('treeitem', { name: new RegExp(`^Open ${stamp}`) })).toHaveAttribute('aria-current', 'page');

    const main = page.locator('#main');
    // The crumbs are in the top bar, "/" between.
    await expect(page.getByRole('navigation', { name: 'Location' })).toHaveText(new RegExp(`^Wiki\\s*/\\s*E2E\\s*/\\s*Open ${stamp}$`));
    // Its index introduces it, and is not listed again below.
    await expect(main.getByRole('link', { name: new RegExp(`About this folder.*About ${stamp}`) })).toBeVisible();
    const folders = main.getByRole('region', { name: 'Folders' });
    await expect(folders.getByRole('link', { name: /^Runbooks/ })).toContainText('2 pages');
    const pages = main.getByRole('region', { name: 'Pages' });
    await expect(pages.getByRole('link', { name: new RegExp(`Handbook ${stamp}`) })).toBeVisible();
    await expect(pages.getByRole('link', { name: new RegExp(`About ${stamp}`) })).toHaveCount(0);
    await expect(pages.getByRole('link', { name: new RegExp(`Deploys ${stamp}`) })).toHaveCount(0);

    // Everything beneath it, each saying where below it it lives.
    await main.getByLabel('Include subfolders').check();
    await expect(page).toHaveURL(/all=1/);
    const everything = main.getByRole('region', { name: `Everything in Open ${stamp}` });
    const sev1 = everything.getByRole('link', { name: new RegExp(`Sev1 ${stamp}`) });
    await expect(sev1).toContainText('Runbooks › Incidents');
    await expect(sev1.locator('.space-badge')).toHaveCount(0);
    assertClean();
  });

  test('a folder that holds only folders says so, and offers what is in them', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    await createDoc(page, `e2e/only-${stamp}/inner`, 'leaf', `Leaf ${stamp}`);
    await page.goto(`/browse?space=wiki&path=e2e%2Fonly-${stamp}`);
    const main = page.locator('#main');
    await expect(main.getByText(`No pages directly in Only ${stamp}.`)).toBeVisible();
    await main.getByRole('link', { name: 'Show the pages in its folders' }).click();
    await expect(main.getByRole('link', { name: new RegExp(`Leaf ${stamp}`) })).toBeVisible();
  });

  test('the tree closes what it opened for the last page, keeps what you opened, and collapses', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const a = await createDoc(page, `e2e/branch-a-${stamp}/deep-${stamp}`, 'one', `One ${stamp}`);
    const b = await createDoc(page, `e2e/branch-b-${stamp}`, 'two', `Two ${stamp}`);
    await createDoc(page, `e2e/branch-c-${stamp}`, 'three', `Three ${stamp}`);
    const aside = page.locator('aside');
    const row = (name: string) => aside.getByRole('treeitem', { name, exact: true });
    // Hidden from assistive technology, which has the row's own state.
    const chevron = (name: string) => aside.getByRole('button', { name: new RegExp(`^(Expand|Collapse) ${name}$`), includeHidden: true });

    await page.goto(`/d/${a}`);
    await expect(row(`Deep ${stamp}`)).toHaveAttribute('aria-expanded', 'true');
    // Opened by hand: stays open wherever the reader goes next.
    await chevron(`Branch c ${stamp}`).click();
    await expect(row(`Branch c ${stamp}`)).toHaveAttribute('aria-expanded', 'true');

    await page.goto(`/d/${b}`);
    await expect(row(`Branch b ${stamp}`)).toHaveAttribute('aria-expanded', 'true');
    await expect(row(`Branch a ${stamp}`)).toHaveAttribute('aria-expanded', 'false');
    await expect(row(`Branch c ${stamp}`)).toHaveAttribute('aria-expanded', 'true');

    await aside.getByRole('button', { name: 'Collapse all folders' }).click();
    await expect(aside.locator('.folder [aria-expanded="true"]')).toHaveCount(0);
    // The spaces themselves stay open, their folders listed and closed.
    await expect(row(`Branch b ${stamp}`)).toBeHidden();
    await expect(row('Wiki')).toHaveAttribute('aria-expanded', 'true');
    await expect(aside.getByRole('button', { name: 'Collapse all folders' })).toHaveCount(0);
  });

  test('the page being read is brought into view in a long tree, and a long name shows whole', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const long = `A page with a title far too long for the sidebar to show at once ${stamp}`;
    const deep = await createDoc(page, `e2e/view-${stamp}/one/two/three`, 'long', long);
    // The last of the architecture decisions, below the fold of a tree that
    // also lists every page of codna/ above them.
    const res = await page.request.get('/api/documents/tree?space=wiki&path=codna/adr');
    // Not the index, which the tree lists first, as the folder's introduction.
    const adr = ((await res.json()).documents as { address: string; title: string; slug: string }[])
      .filter((d) => d.slug !== 'index' && d.slug !== 'readme');
    const last = adr[adr.length - 1];

    await page.goto(`/d/${last.address}`);
    const scroller = page.locator('aside .sidebar-scroll');
    const row = scroller.getByRole('treeitem', { name: last.title });
    await expect(row).toHaveAttribute('aria-current', 'page');
    await expect(async () => {
      const [box, at] = await Promise.all([scroller.boundingBox(), row.boundingBox()]);
      expect(at!.y).toBeGreaterThanOrEqual(box!.y);
      expect(at!.y + at!.height).toBeLessThanOrEqual(box!.y + box!.height + 1);
    }).toPass();
    // Scrolled, the tree is set off from the menu above it.
    await expect(scroller).toHaveAttribute('data-scrolled', '');

    await page.goto(`/d/${deep}`);
    const longRow = page.locator('aside').getByRole('treeitem', { name: long });
    await longRow.hover();
    await expect(longRow).toHaveAttribute('title', long);
  });
  test('folders read as words, and Raw files by the month they arrived', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `customer-success-${stamp}/api-docs`, 'intro', `Intro ${stamp}`);
    await page.goto(`/d/${doc}`);
    const aside = page.locator('aside');
    await expect(aside.getByRole('treeitem', { name: new RegExp(`^Customer success ${stamp}`) })).toBeVisible();
    const main = page.locator('#main');
    const location = page.getByRole('navigation', { name: 'Location' });
    await expect(location).toHaveText(new RegExp(`^Wiki\\s*/\\s*Customer success ${stamp}\\s*/\\s*API docs$`));
    // Only what is shown changes: the folder's address keeps its path.
    await location.getByRole('link', { name: 'API docs' }).click();
    await expect(page).toHaveURL(new RegExp(`path=customer-success-${stamp}(%2F|/)api-docs$`));
    await expect(main.getByRole('heading', { level: 1 })).toHaveText('API docs');

    // Raw files are filed by when they arrived, and a month reads as one.
    const res = await page.request.post('/api/ingest/text', { data: { title: `Pasted ${stamp}`, content: 'As it came.\n' } });
    expect(res.ok(), await res.text()).toBeTruthy();
    const { address } = (await res.json()) as { address: string };
    const [, year, month] = address.match(/^raw:(\d{4})\/(\d{2})\//) ?? [];
    const monthName = new Date(Number(year), Number(month) - 1, 1).toLocaleString('en', { month: 'long' });
    await page.goto(`/d/${address}`);
    await expect(page.getByRole('navigation', { name: 'Location' })).toHaveText(new RegExp(`^Raw\\s*/\\s*${year}\\s*/\\s*${monthName}$`));
    // Raw's own page lists everything in it, newest first, each by its month.
    await page.goto('/browse?space=raw');
    await expect(main.getByLabel('Include subfolders')).toBeChecked();
    await expect(main.locator('a[href^="/d/"]').first()).toContainText(`Pasted ${stamp}`);
    await expect(main.getByRole('link', { name: new RegExp(`Pasted ${stamp}`) })).toContainText(`${monthName} ${year}`);
    // Unticked, it is a folder like any other: the year. Raw holds no pages
    // of its own, so the page that follows has no filters to untick: click,
    // because uncheck() waits to see a box that is no longer there.
    await main.getByLabel('Include subfolders').click();
    await expect(page).toHaveURL(/all=0/);
    await expect(main.getByRole('region', { name: 'Folders' }).getByRole('link', { name: new RegExp(`^${year}`) })).toBeVisible();
  });
});
