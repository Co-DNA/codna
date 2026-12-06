import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { documentAction, failOnConsoleErrors, signIn } from './helpers';

async function createDoc(page: Page, slug: string, content: string, extra: Record<string, unknown> = {}) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path: 'e2e', title: slug, slug, content, ...extra },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return `wiki:e2e/${slug}`;
}

test.describe('Reading', () => {
  test('headings get anchors and a table of contents', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/d/wiki:codna/permissions');
    await expect(page.locator('.prose h2').first()).toHaveAttribute('id', /.+/);

    // At the window's right edge: a line per heading, which opens to the
    // headings as links under the pointer.
    const toc = page.getByRole('navigation', { name: 'On this page' });
    await expect(toc).toBeVisible();
    const links = toc.getByRole('link');
    expect(await links.count()).toBeGreaterThanOrEqual(2);
    await toc.hover();
    const second = links.nth(1);
    await expect(second).toHaveCSS('opacity', '1');
    const href = await second.getAttribute('href');
    await second.click();
    await expect(page).toHaveURL(new RegExp(`${href!.replace('#', '#')}$`));
    assertClean();
  });

  test('narrower, the headings are in the page menu, and go to the heading', async ({ page }) => {
    await page.setViewportSize({ width: 900, height: 800 });
    await signIn(page);
    await page.goto('/d/wiki:codna/permissions');
    await expect(page.getByRole('navigation', { name: 'On this page' })).toBeHidden();
    await page.locator('.topbar').getByRole('button', { name: 'More' }).click();
    const group = page.getByRole('group', { name: 'On this page' });
    await expect(group).toBeVisible();
    const second = group.getByRole('menuitem').nth(1);
    const text = (await second.textContent())!.trim();
    await second.click();
    await expect(page).toHaveURL(/#.+$/);
    const heading = page.locator(`.prose [id="${new URL(page.url()).hash.slice(1)}"]`);
    await expect(heading).toContainText(text);
    await expect(heading).toBeFocused();
  });

  test('as AI reads it: the header and the markdown an AI tool receives, in place of the page', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const address = await createDoc(page, `as-ai-${stamp}`, `# As AI ${stamp}\n\nSome **bold** text.\n`, { tags: ['support'] });

    await page.goto(`/d/${address}`);
    const toggle = page.locator('.topbar').getByRole('button', { name: 'As AI reads it' });
    await expect(toggle).toHaveAttribute('aria-pressed', 'false');
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-pressed', 'true');
    await expect(page.getByRole('status').filter({ hasText: 'This is what Claude, ChatGPT and your other AI tools receive' })).toBeVisible();
    const text = page.locator('pre.asai');
    await expect(text).toContainText(`address: ${address}`);
    await expect(text).toContainText('can_edit: true');
    await expect(text).toContainText('tags: support');
    // The markdown as stored, not the page drawn from it.
    await expect(text).toContainText('Some **bold** text.');
    await expect(page.locator('.prose')).toHaveCount(0);
    await expect(page.getByRole('navigation', { name: 'On this page' })).toHaveCount(0);

    await page.getByRole('button', { name: 'Back to the page' }).click();
    await expect(page.locator('.prose strong')).toHaveText('bold');
    await expect(toggle).toBeFocused();
    assertClean();
  });

  test('narrower, as AI reads it is in the page menu', async ({ page }) => {
    await page.setViewportSize({ width: 900, height: 800 });
    await signIn(page);
    const stamp = Date.now();
    const address = await createDoc(page, `as-ai-narrow-${stamp}`, `# Narrow ${stamp}\n\nText.\n`);
    await page.goto(`/d/${address}`);
    await expect(page.locator('.topbar').getByRole('button', { name: 'As AI reads it' })).toHaveCount(0);
    await documentAction(page, 'As AI reads it');
    await expect(page.locator('pre.asai')).toContainText(`address: ${address}`);
    await documentAction(page, 'Back to the page');
    await expect(page.locator('.prose')).toContainText('Text.');
  });

  test('what an author writes as HTML is not executed', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const address = await createDoc(page, `unsafe-${stamp}`, [
      '# Unsafe',
      '',
      '<script>document.title = "owned"</script>',
      '<a href="javascript:alert(1)">click</a>',
      '<img src="x" onerror="document.title = \'owned\'">',
      '',
      'A real link: [overview](../codna/overview.md).',
      '',
      '<details><summary>Kept</summary>Safe HTML survives.</details>',
    ].join('\n'));

    await page.goto(`/d/${address}`);
    const prose = page.locator('.prose');
    await expect(prose).toBeVisible();
    await expect(prose.locator('script')).toHaveCount(0);
    await expect(prose.locator('a[href^="javascript:"]')).toHaveCount(0);
    await expect(prose.locator('img[onerror]')).toHaveCount(0);
    await expect(prose.locator('a[data-internal]')).toHaveCount(1);
    await expect(prose.locator('details')).toBeVisible();
    expect(await page.title()).not.toContain('owned');
    assertClean();
  });

  test('a table wider than the column scrolls in it, never the page', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const head = Array.from({ length: 14 }, (_, i) => `Column ${i + 1}`);
    const row = head.map((_, i) => `wiki:handbook/a-long-address-${i}`);
    const address = await createDoc(page, `wide-${Date.now()}`,
      `Before the table.\n\n| ${head.join(' | ')} |\n|${head.map(() => '---').join('|')}|\n| ${row.join(' | ')} |\n\nAfter the table.\n`);
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 800 });
      await page.goto(`/d/${address}`);
      await expect(page.locator('.prose')).toContainText('After the table.');
      const sizes = await page.evaluate(() => {
        const frame = document.querySelector('.prose .table-scroll') as HTMLElement;
        return { page: document.documentElement.scrollWidth, window: innerWidth, frame: frame.clientWidth, table: frame.scrollWidth };
      });
      expect(sizes.page, `the page at ${width}px`).toBeLessThanOrEqual(sizes.window);
      expect(sizes.table, `the table at ${width}px`).toBeGreaterThan(sizes.frame);
      // Editing draws the same table, the same size, in the same frame.
      const reading = await page.locator('.prose .table-scroll table').boundingBox();
      await page.getByRole('button', { name: 'Edit', exact: true }).click();
      const drawn = page.locator('.cm-md-table-block .table-scroll');
      await expect(drawn).toBeVisible();
      const editing = await drawn.evaluate((frame) => ({
        page: document.documentElement.scrollWidth, frame: frame.clientWidth, table: frame.scrollWidth,
      }));
      const box = await drawn.locator('table').boundingBox();
      expect(editing.page, `the page editing at ${width}px`).toBeLessThanOrEqual(sizes.window);
      expect(editing.table, `the table editing at ${width}px`).toBeGreaterThan(editing.frame);
      expect(Math.abs(box!.width - reading!.width), `the table's width editing at ${width}px`).toBeLessThanOrEqual(1);
      expect(Math.abs(box!.height - reading!.height), `the table's height editing at ${width}px`).toBeLessThanOrEqual(1);
      await page.getByRole('button', { name: 'Done' }).click();
    }
    assertClean();
  });

  test('fenced code is coloured', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const address = await createDoc(page, `code-${stamp}`, '# Code\n\n```js\nconst answer = 42;\n```\n');
    await page.goto(`/d/${address}`);
    await expect(page.locator('.prose code .tok-keyword').first()).toHaveText('const');
    await expect(page.locator('.prose code .tok-number').first()).toHaveText('42');
  });

  test('the page says who wrote it, when, and what its frontmatter holds', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const address = await createDoc(page, `meta-${stamp}`, '# Meta\n\nBody.\n', {
      frontmatter: { owner: 'ops', reviewed: 2026 },
      tags: ['e2e-meta'],
    });
    await page.goto(`/d/${address}`);
    // When it was edited is in the top bar; who made it, and its front
    // matter, in Page info.
    await expect(page.locator('.topbar')).toContainText('Updated just now');
    await documentAction(page, 'Page info');
    const info = page.getByRole('dialog', { name: 'Page info' });
    await expect(info).toContainText('by Admin');
    await expect(info).toContainText('owner');
    await expect(info).toContainText('ops');
    await info.getByRole('button', { name: 'Close' }).click();
    // The address is in the property row, in mono.
    await expect(page.locator('.meta .addr')).toHaveText(address);
    // Tags are links to the browse page filtered by that tag.
    await expect(page.locator('.meta a.tag', { hasText: 'e2e-meta' })).toHaveAttribute('href', /tags=e2e-meta/);
    // And the crumb goes to the folder.
    await expect(page.getByRole('navigation', { name: 'Location' }).getByRole('link', { name: 'E2E' }))
      .toHaveAttribute('href', '/browse?space=wiki&path=e2e');
  });

  test('a failure to load backlinks does not hide the document', async ({ page }) => {
    await signIn(page);
    await page.route('**/api/documents/*/backlinks', (route) =>
      route.fulfill({ status: 500, contentType: 'application/json', body: '{"error":{"code":"internal","message":"boom"}}' }),
    );
    await page.goto('/d/wiki:codna/permissions');
    await expect(page.locator('.prose h2').first()).toBeVisible();
    await expect(page.getByText(/Could not load what links here/)).toBeVisible();
  });
});
