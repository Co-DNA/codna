import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

/* Diagrams (docs/adr/0019): a ```mermaid block is drawn as the picture it
 * describes, while reading and while writing, in the page's colours, and
 * the stored text never changes. What Mermaid draws is sanitised again
 * before it reaches the page, which happy-dom cannot check: it is checked
 * here, in Chrome. */

const fence = (...lines: string[]) => ['```mermaid', ...lines, '```'].join('\n');

const FLOW = fence('flowchart LR', '  Browser --> Core', '  Core --> Store[(Postgres)]');

async function createDoc(page: Page, slug: string, content: string) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path: 'e2e/diagrams', slug: `${slug}-${Date.now()}`, title: 'Diagrams', content },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

async function contentOf(page: Page, id: string): Promise<string> {
  return (await (await page.request.get(`/api/documents/${id}`)).json()).document.content as string;
}

/** The fill of the diagram's first box, as the browser paints it. */
function boxFill(page: Page, scope: string) {
  return page.locator(`${scope} .diagram-canvas svg .node`).first().locator('rect, path, polygon').first();
}

test.describe('Diagrams', () => {
  test('a mermaid block is drawn while reading, its text kept as it was written', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const body = `Before the diagram.\n\n${FLOW}\n\nAfter the diagram.\n`;
    const doc = await createDoc(page, 'reading', body);
    await page.goto(`/d/${doc.address}`);

    const figure = page.locator('.prose .diagram');
    await expect(figure).toHaveAttribute('data-diagram', 'drawn');
    const svg = figure.locator('.diagram-canvas svg');
    await expect(svg).toBeVisible();
    await expect(svg).toContainText('Postgres');
    await expect(figure.locator('.diagram-source')).toBeHidden();
    await expect(page.getByText('After the diagram.')).toBeVisible();

    // Its stylesheet is about the diagram alone.
    const rules = await svg.evaluate((el) => {
      const id = el.id;
      return Array.from(el.querySelector('style')?.sheet?.cssRules ?? []).map((r) => ({ id, text: r.cssText }));
    });
    expect(rules.length).toBeGreaterThan(5);
    for (const { id, text } of rules) expect(text.startsWith(`#${id}`) || text.startsWith('@keyframes'), text).toBe(true);

    expect(await contentOf(page, doc.id)).toBe(body);
    assertClean();
  });

  test('a wide diagram is shrunk to the column, whole, and opens full size', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const chain = Array.from({ length: 14 }, (_, i) => `  N${i}[Step number ${i}] --> N${i + 1}[Step number ${i + 1}]`);
    const doc = await createDoc(page, 'wide', `Wide.\n\n${fence('flowchart LR', ...chain)}\n`);
    await page.goto(`/d/${doc.address}`);
    const figure = page.locator('.prose .diagram');
    const canvas = figure.locator('.diagram-canvas');
    await expect(canvas.locator('svg')).toBeVisible();
    const sizes = await canvas.evaluate((el) => {
      const svg = el.querySelector('svg')!;
      return {
        drawn: Number(svg.getAttribute('width')),
        shown: svg.getBoundingClientRect().width,
        room: el.clientWidth,
        scroll: el.scrollWidth,
        page: document.documentElement.scrollWidth,
        viewport: document.documentElement.clientWidth,
      };
    });
    expect(sizes.drawn).toBeGreaterThan(sizes.room);
    expect(sizes.shown).toBeLessThanOrEqual(sizes.room);
    expect(sizes.scroll).toBeLessThanOrEqual(sizes.room);
    expect(sizes.page).toBeLessThanOrEqual(sizes.viewport);

    // A click opens it over the page, larger than in the column.
    await canvas.locator('svg').click();
    const view = page.getByRole('dialog', { name: 'Diagram' });
    await expect(view).toBeVisible();
    const viewed = view.locator('.diagram-view-stage svg');
    await expect(viewed).toBeVisible();
    const width = async () => Number(await viewed.getAttribute('width'));
    const fitted = await width();
    expect(fitted).toBeGreaterThan(sizes.shown);
    await expect(view.locator('.diagram-view-level')).toHaveText(/^\d+%$/);

    // Zoomed in and back, and at actual size it is dragged to move around.
    await view.getByRole('button', { name: 'Zoom in' }).click();
    expect(await width()).toBeGreaterThan(fitted);
    await page.keyboard.press('0');
    expect(await width()).toBe(fitted);
    await view.locator('.diagram-view-level').click();
    await expect(view.locator('.diagram-view-level')).toHaveText('100%');
    expect(await width()).toBe(sizes.drawn);
    const area = view.locator('.diagram-view-area');
    const box = (await area.boundingBox())!;
    const before = await area.evaluate((el) => el.scrollLeft);
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 - 200, box.y + box.height / 2, { steps: 5 });
    await page.mouse.up();
    expect(await area.evaluate((el) => el.scrollLeft)).toBeGreaterThan(before);

    await page.keyboard.press('Escape');
    await expect(view).toHaveCount(0);
    await expect(figure.locator('.diagram-expand')).toBeFocused();

    // The expand button opens it too, and Close shuts it.
    await figure.locator('.diagram-expand').click();
    await expect(view).toBeVisible();
    await view.getByRole('button', { name: 'Close' }).click();
    await expect(view).toHaveCount(0);
    assertClean();
  });

  test('a block that does not parse shows its text and one line on what was wrong', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, 'broken', `Before.\n\n${fence('flowchart LR', '  A --> B--')}\n\n${FLOW}\n\nAfter.\n`);
    await page.goto(`/d/${doc.address}`);

    const [broken, fine] = [page.locator('.prose .diagram').nth(0), page.locator('.prose .diagram').nth(1)];
    await expect(broken).toHaveAttribute('data-diagram', 'error');
    await expect(broken.locator('.diagram-source')).toBeVisible();
    await expect(broken.locator('.diagram-source')).toContainText('A --> B--');
    await expect(broken.locator('.diagram-error')).toHaveText(/^Parse error on line \d+/);
    await expect(broken.locator('svg')).toHaveCount(0);
    // The rest of the page is as ever.
    await expect(fine).toHaveAttribute('data-diagram', 'drawn');
    await expect(page.getByText('After.')).toBeVisible();

    // And in the editor, with the cursor elsewhere, the same.
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(page.locator('.cm-content')).toBeFocused();
    const editorBroken = page.locator('.cm-md-diagram-block .diagram').first();
    await expect(editorBroken).toHaveAttribute('data-diagram', 'error');
    await expect(editorBroken.locator('.diagram-error')).toHaveText(/^Parse error on line \d+/);
    assertClean();
  });

  test('nothing in a diagram runs, links out or restyles the page', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const dialogs: string[] = [];
    page.on('dialog', (d) => {
      dialogs.push(d.message());
      void d.dismiss();
    });
    await signIn(page);
    const doc = await createDoc(page, 'hostile', [
      'Hostile.',
      '',
      fence('flowchart LR', '  X --> Y["<img src=x onerror=alert(1)>"]', '  click X href "javascript:alert(2)"', '  click Y call alert(3)'),
      '',
      fence(
        '%%{init: {"securityLevel": "loose", "htmlLabels": true, "flowchart": {"htmlLabels": true}, "themeCSS": "} body {display:none} x {"}}%%',
        'flowchart LR',
        '  P["<b onmouseover=alert(4)>bold</b>"] --> Q',
      ),
      '',
      fence('flowchart LR', '  A:::evil --> B', '  classDef evil fill:#f00} body{display:none} .y{color:red'),
      '',
      'After.',
    ].join('\n'));
    await page.goto(`/d/${doc.address}`);
    await expect(page.locator('.prose .diagram[data-diagram="drawn"]')).toHaveCount(2);
    await expect(page.locator('.prose .diagram').nth(2)).toHaveAttribute('data-diagram', /drawn|error/);

    const prose = page.locator('.prose');
    await expect(prose.locator('.diagram-canvas foreignObject')).toHaveCount(0);
    await expect(prose.locator('.diagram-canvas img')).toHaveCount(0);
    await expect(prose.locator('.diagram-canvas script')).toHaveCount(0);
    await expect(prose.locator('.diagram-canvas a')).toHaveCount(0);
    const handlers = await prose.evaluate((el) =>
      Array.from(el.querySelectorAll('.diagram-canvas *')).flatMap((n) => Array.from(n.attributes).filter((a) => /^on/i.test(a.name)).map((a) => a.name)),
    );
    expect(handlers).toEqual([]);

    // A click on a diagram while reading opens it full size, not its text.
    await prose.locator('.diagram-canvas svg').first().click();
    await expect(page.getByRole('dialog', { name: 'Diagram' })).toBeVisible();
    await expect(page.locator('.cm-content')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await page.locator('.diagram-canvas svg').nth(1).hover();
    await expect(page.locator('body')).toBeVisible();
    await expect(page.getByText('After.')).toBeVisible();
    expect(dialogs).toEqual([]);
    assertClean();
  });

  test('in the editor: drawn with the cursor outside, its text with the cursor in it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const body = `Before the diagram.\n\n${FLOW}\n\nAfter the diagram.\n`;
    const doc = await createDoc(page, 'editing', body);
    await page.goto(`/d/${doc.address}`);
    await expect(page.locator('.prose .diagram-canvas svg')).toBeVisible();

    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    const cm = page.locator('.cm-content');
    await expect(cm).toBeFocused();
    const block = page.locator('.cm-md-diagram-block:not(.cm-md-diagram-editing)');
    await expect(block.locator('.diagram-canvas svg')).toBeVisible();
    await expect(cm.locator('.cm-line', { hasText: 'Browser --> Core' })).toHaveCount(0);

    // Its expand button opens it full size and leaves the cursor where it was.
    await block.hover();
    await block.locator('.diagram-expand').click();
    await expect(page.getByRole('dialog', { name: 'Diagram' })).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog', { name: 'Diagram' })).toHaveCount(0);
    await expect(cm.locator('.cm-line', { hasText: 'Browser --> Core' })).toHaveCount(0);

    // A click on it puts the cursor in its text, and the drawing stays under it.
    await block.locator('.diagram-canvas svg').click();
    await expect(cm.locator('.cm-line', { hasText: 'Browser --> Core' })).toBeVisible();
    const editing = page.locator('.cm-md-diagram-editing');
    await expect(editing.locator('.diagram-canvas svg')).toBeVisible();

    // Written to: drawn again under the text.
    await cm.locator('.cm-line', { hasText: 'Store[(Postgres)]' }).click();
    await page.keyboard.press('End');
    await page.keyboard.type('\nCore --> Search[Typesense]');
    await expect(editing.locator('.diagram-canvas svg')).toContainText('Typesense');

    // Half-written: the last drawing stays, with what is wrong under it.
    await page.keyboard.type('\nSearch -->');
    await expect(editing.locator('.diagram-error')).toBeVisible();
    await expect(editing.locator('.diagram-canvas svg')).toContainText('Typesense');
    await page.keyboard.type(' Store');
    await expect(editing.locator('.diagram-error')).toHaveCount(0);

    // The cursor elsewhere: drawn, with the change.
    await cm.getByText('After the diagram.').click();
    await expect(page.locator('.cm-md-diagram-editing')).toHaveCount(0);
    await expect(block.locator('.diagram-canvas svg')).toContainText('Typesense');

    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.locator('.actions .hint')).toHaveText('Saved');
    // Only what was typed changed.
    const saved = await contentOf(page, doc.id);
    expect(saved).toMatch(/\[\(Postgres\)\]\n *Core --> Search\[Typesense\]\n *Search --> Store\n```\n/);
    expect(saved.replace(/\n *Core --> Search\[Typesense\]\n *Search --> Store/, '')).toBe(body);
    assertClean();
  });

  test('drawn in dark colours, and again when the theme changes', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await page.emulateMedia({ colorScheme: 'dark' });
    await signIn(page);
    const doc = await createDoc(page, 'dark', `Dark.\n\n${FLOW}\n`);
    await page.goto(`/d/${doc.address}`);
    await expect(page.locator('.prose .diagram')).toHaveAttribute('data-diagram', 'drawn');
    // --bg-raised and --text, dark.
    await expect(boxFill(page, '.prose')).toHaveCSS('fill', 'rgb(37, 37, 37)');
    await expect(page.locator('.prose .diagram-canvas svg .nodeLabel, .prose .diagram-canvas svg .node text').first()).toHaveCSS('fill', 'rgb(240, 239, 237)');

    // The system turns light: drawn again in light colours.
    await page.emulateMedia({ colorScheme: 'light' });
    await expect(boxFill(page, '.prose')).toHaveCSS('fill', 'rgb(255, 255, 255)');

    // Dark chosen in CoDNA, which marks <html> as the theme store does.
    await page.evaluate(() => (document.documentElement.dataset.theme = 'dark'));
    await expect(boxFill(page, '.prose')).toHaveCSS('fill', 'rgb(37, 37, 37)');

    // And in the editor, which follows a change too.
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(boxFill(page, '.cm-md-diagram-block')).toHaveCSS('fill', 'rgb(37, 37, 37)');
    await page.evaluate(() => (document.documentElement.dataset.theme = 'light'));
    await expect(boxFill(page, '.cm-md-diagram-block')).toHaveCSS('fill', 'rgb(255, 255, 255)');
    assertClean();
  });
});
