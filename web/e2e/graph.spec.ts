import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

// The links between pages, drawn (docs/adr/0046). The picture is a canvas,
// so what is checked is what stands beside it: the panel that says the same
// in words, and that the renderer started under the page's
// Content-Security-Policy without a complaint.
test.describe('Graph', () => {
  test('a page’s menu opens the graph around it, and the panel walks its links', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    const stamp = Date.now();
    const make = async (slug: string, title: string, content: string) => {
      const res = await page.request.post('/api/documents', {
        data: { space: 'wiki', path: 'e2e', slug: `${slug}-${stamp}`, title, content },
      });
      expect(res.ok()).toBeTruthy();
      return (await res.json()).document;
    };
    // A title that would be markup, if a title were ever set as markup.
    const hub = await make('graph-hub', `Hub <img src=x onerror=alert(1)> ${stamp}`, 'The middle.\n');
    await make('graph-near', `Near ${stamp}`, `[the hub](graph-hub-${stamp}.md)\n`);
    await make('graph-far', `Far ${stamp}`, `[near](graph-near-${stamp}.md)\n`);
    await make('graph-further', `Further ${stamp}`, `[far](graph-far-${stamp}.md)\n`);

    // Links are read from a page a moment after it is saved.
    await expect
      .poll(async () => {
        const res = await page.request.get(`/api/graph?around=${hub.id}&depth=3`);
        return ((await res.json()).edges ?? []).length;
      })
      .toBe(3);

    await page.goto(`/d/wiki:e2e/graph-hub-${stamp}`);
    await page.getByRole('button', { name: 'More' }).click();
    await page.getByRole('menuitem', { name: 'Graph around this page' }).click();
    await expect(page).toHaveURL(/\/graph\?around=wiki%3Ae2e%2Fgraph-hub-/);

    // Two links away unless asked: the hub, what links to it, and what links
    // to that.
    await expect(page.getByTestId('graph-counts')).toHaveText('3 pages · 2 links');
    await expect(page.getByTestId('graph-stage').locator('canvas')).toBeVisible();

    // The hub is chosen to begin with, and its title is text.
    const chosen = page.getByTestId('graph-chosen');
    await expect(chosen.getByRole('heading', { level: 2 })).toHaveText(`Hub <img src=x onerror=alert(1)> ${stamp}`);
    await expect(page.locator('[data-testid="graph-stage"] img')).toHaveCount(0);
    await expect(chosen.getByRole('link', { name: 'Open page' })).toHaveAttribute('href', `/d/wiki:e2e/graph-hub-${stamp}`);

    // Walking a link from the panel chooses the page at its other end.
    await chosen.getByRole('button', { name: `Near ${stamp}` }).click();
    await expect(chosen.getByRole('heading', { level: 2 })).toHaveText(`Near ${stamp}`);
    await expect(chosen.getByRole('button', { name: `Far ${stamp}` })).toBeVisible();

    // A page is found by name.
    await page.getByLabel('Find a page in the graph').fill(`far ${stamp}`);
    await page.getByLabel('Find a page in the graph').press('Enter');
    await expect(chosen.getByRole('heading', { level: 2 })).toHaveText(`Far ${stamp}`);

    // One link further reaches the fourth page.
    await page.getByRole('group', { name: 'How many links away' }).getByRole('link', { name: '3 links' }).click();
    await expect(page.getByTestId('graph-counts')).toHaveText('4 pages · 3 links');
    assertClean();
  });

  test('the sidebar opens the wiki as a flat graph of its links, and Tree draws it as a tree', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    // Two pages in folders of their own, so the tree has a branch to name,
    // and one in Output, which the picture of the wiki leaves out. They link
    // to each other: a graph cut to its most linked pages keeps linked ones.
    const stamp = Date.now();
    for (const [space, path, slug, title, content] of [
      ['wiki', `e2e/grove-${stamp}/inner`, 'leaf', `Leaf ${stamp}`, '[its twig](twig.md)\n'],
      ['wiki', `e2e/grove-${stamp}/inner`, 'twig', `Twig ${stamp}`, '[its leaf](leaf.md)\n'],
      ['output', 'e2e', `report-${stamp}`, `Report ${stamp}`, 'x\n'],
    ]) {
      const res = await page.request.post('/api/documents', { data: { space, path, slug, title, content } });
      expect(res.ok()).toBeTruthy();
    }
    await expect
      .poll(async () => {
        const res = await page.request.get(`/api/graph?around=wiki:e2e/grove-${stamp}/inner/leaf&depth=1`);
        return ((await res.json()).edges ?? []).length;
      })
      .toBe(2);

    await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Graph' }).click();
    await expect(page.getByRole('heading', { level: 1, name: 'Graph' })).toBeVisible();
    await expect(page.getByTestId('graph-counts')).toContainText('pages');
    const stage = page.getByTestId('graph-stage');
    await expect(stage).toHaveAttribute('data-view', 'links');
    await expect(stage.locator('canvas')).toBeVisible();

    // Found by name, a page is chosen, and said beside the picture with how
    // often AI tools read it.
    // The picture has the page's width: beside it there is nothing, and over
    // its corner a box to find a page in, which offers the most linked pages
    // while it is focused and empty.
    const find = page.getByLabel('Find a page in the graph');
    await expect(page.getByRole('heading', { name: 'Most linked' })).toHaveCount(0);
    await find.focus();
    await expect(page.getByRole('heading', { name: 'Most linked' })).toBeVisible();
    await find.fill(`leaf ${stamp}`);
    await find.press('Enter');
    const chosen = page.getByTestId('graph-chosen');
    await expect(chosen.getByRole('heading', { level: 2 })).toHaveText(`Leaf ${stamp}`);
    await expect(page.getByTestId('graph-reads')).toHaveText('Not read by an AI tool in the last 30 days');

    // Only the wiki is drawn.
    await find.fill(`report ${stamp}`);
    await expect(page.getByText('No page in this graph matches.')).toBeVisible();
    await find.fill('');

    // Its settings change how it is drawn and laid out, without a complaint.
    const settings = page.getByTestId('graph-settings');
    await settings.getByText('Settings').click();
    await settings.getByLabel('By folder').uncheck();
    await settings.getByLabel(/Pages with no links/).uncheck();
    await settings.getByLabel('Link length').fill('90');
    await expect(stage.locator('canvas')).toBeVisible();

    // The same pages as a tree, the chosen page still chosen and named on it;
    // the top folders are named too, and no other page.
    await page.getByRole('group', { name: 'How the wiki is drawn' }).getByRole('link', { name: 'Tree' }).click();
    await expect(page).toHaveURL(/\/graph\?view=tree$/);
    await expect(stage).toHaveAttribute('data-view', 'tree');
    await expect(stage.locator('canvas')).toBeVisible();
    await expect(chosen.getByRole('heading', { level: 2 })).toHaveText(`Leaf ${stamp}`);
    await expect(stage.locator('.graph-labels span[data-folder]').first()).toBeAttached();
    await expect(stage.locator('.graph-labels span[data-chosen]')).toHaveText(`Leaf ${stamp}`);
    await expect(stage.locator('.graph-labels span:not([data-folder])')).toHaveCount(1);
    await expect(page.getByTestId('graph-settings')).toHaveCount(0);
    assertClean();
  });

  test('with less motion asked for, both pictures are drawn at rest', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await signIn(page);
    await page.goto('/graph');
    await expect(page.getByTestId('graph-stage').locator('canvas')).toBeVisible();
    await page.goto('/graph?view=tree');
    await expect(page.getByTestId('graph-stage').locator('canvas')).toBeVisible();
    assertClean();
  });

  test('a page that is not there says so', async ({ page }) => {
    await signIn(page);
    await page.goto('/graph?around=wiki%3Ae2e%2Fno-such-page');
    await expect(page.getByRole('alert')).toContainText('not here');
  });
});
