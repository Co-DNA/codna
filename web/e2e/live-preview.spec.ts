import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

async function createDoc(page: Page, slug: string, title: string, content: string) {
  const res = await page.request.post('/api/documents', { data: { space: 'wiki', path: 'e2e/live', slug, title, content } });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

async function contentOf(page: Page, id: string): Promise<string> {
  const res = await page.request.get(`/api/documents/${id}`);
  return (await res.json()).document.content as string;
}

async function edit(page: Page) {
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  const cm = page.locator('.cm-content');
  await expect(cm).toBeFocused();
  return cm;
}

test.describe('Live preview', () => {
  test('markdown reads as written while editing, and shows its syntax at the cursor', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    await createDoc(page, `other-${stamp}`, 'Other', 'Elsewhere.\n');
    const doc = await createDoc(page, `marks-${stamp}`, `Marks ${stamp}`, `Some **bold** words and a [link](./other-${stamp}.md).\n\n## Section\n`);
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);

    // Just opened: nothing but the words.
    await expect(cm.locator('.cm-md-strong')).toHaveText('bold');
    await expect(cm.locator('.cm-md-link')).toHaveText('link');
    await expect(cm).not.toContainText('**');
    await expect(cm).not.toContainText('](./');
    await expect(cm).not.toContainText('## ');

    // At the cursor, the markdown.
    await cm.locator('.cm-md-strong').click();
    await expect(cm).toContainText('**bold**');
    await cm.locator('.cm-md-h2').click();
    await expect(cm).toContainText('## Section');
    await expect(cm).not.toContainText('**');

    // Focus elsewhere: the words again.
    await page.getByLabel('Title').focus();
    await expect(cm).not.toContainText('## ');
    assertClean();
  });

  test('writing is set as it reads', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `type-${stamp}`, `Type ${stamp}`, 'A paragraph.\n\n## A heading\n\nMore.\n');
    await page.goto(`/d/${doc.address}`);
    const size = (selector: string) => page.locator(selector).first().evaluate((el) => getComputedStyle(el).fontSize);
    const reading = { body: await size('.prose p'), h2: await size('.prose h2') };
    await edit(page);
    expect(await size('.cm-content .cm-line:not(.cm-md-h)')).toBe(reading.body);
    expect(await size('.cm-content .cm-md-h2')).toBe(reading.h2);
  });

  test('reading keeps blocks apart -- a quote under a list, the paragraphs of a quote -- and ticks in the same colour', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `gaps-${stamp}`, `Gaps ${stamp}`, 'A paragraph.\n\n- [ ] one\n- [x] two\n\n> First.\n>\n> Second.\n\nAfter.\n');
    await page.goto(`/d/${doc.address}`);
    const prose = page.locator('.prose').first();
    const gap = async (upper: string, lower: string) => {
      const a = (await prose.locator(upper).first().boundingBox())!;
      const b = (await prose.locator(lower).first().boundingBox())!;
      return b.y - (a.y + a.height);
    };
    const between = await gap(':scope > p', ':scope > ul');
    expect(between).toBeGreaterThan(8);
    expect(await gap(':scope > ul', ':scope > blockquote')).toBeCloseTo(between, 0);
    expect(await gap('blockquote > p:nth-child(1)', 'blockquote > p:nth-child(2)')).toBeCloseTo(between, 0);

    const accent = (selector: string) => page.locator(selector).first().evaluate((el) => getComputedStyle(el).accentColor);
    const reading = await accent('.prose input[type=checkbox]');
    expect(reading).not.toBe('auto');
    await edit(page);
    expect(await accent('.cm-md-task')).toBe(reading);
  });

  test('a checkbox is ticked by clicking it, one character in the markdown', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `todo-${stamp}`, `Todo ${stamp}`, '- [ ] Write the plan\n- [x] Read the brief\n');
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    const boxes = cm.locator('input.cm-md-task');
    await expect(boxes).toHaveCount(2);
    await boxes.first().click();
    await expect(boxes.first()).toBeChecked();
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    expect(await contentOf(page, doc.id)).toBe('- [x] Write the plan\n- [x] Read the brief\n');
  });

  test('typing through an input method lands as typed, in the middle of a bold word too', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `ime-${stamp}`, `IME ${stamp}`, 'Some **bold** words.\n');
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);

    // The cursor between "bo" and "ld".
    const at = await cm.locator('.cm-md-strong').evaluate((el) => {
      const range = document.createRange();
      range.setStart(el.firstChild!, 2);
      range.setEnd(el.firstChild!, 3);
      const r = range.getBoundingClientRect();
      return { x: r.left, y: r.top + r.height / 2 };
    });
    await page.mouse.click(at.x, at.y);

    // Japanese, as an input method composes it: kana first, then the kanji
    // chosen, then committed. Then Georgian, typed straight in.
    type Seen = { composition?: string[] };
    await cm.evaluate((el) => {
      const seen: string[] = ((window as Seen).composition = []);
      for (const type of ['compositionstart', 'compositionend']) el.addEventListener(type, () => seen.push(type));
    });
    const cdp = await page.context().newCDPSession(page);
    await cdp.send('Input.imeSetComposition', { text: 'に', selectionStart: 1, selectionEnd: 1 });
    await cdp.send('Input.imeSetComposition', { text: 'にほん', selectionStart: 3, selectionEnd: 3 });
    await cdp.send('Input.imeSetComposition', { text: '日本', selectionStart: 2, selectionEnd: 2 });
    await cdp.send('Input.insertText', { text: '日本' });
    expect(await page.evaluate(() => (window as Seen).composition)).toEqual(['compositionstart', 'compositionend']);
    await page.keyboard.insertText('ცოდნა');
    // At the cursor, the word shows its marks.
    await expect(cm).toContainText('Some **bo日本ცოდნაld** words.');

    // Away from the word, they hide again: the preview caught up.
    await page.keyboard.press('End');
    await expect(cm).not.toContainText('**');
    await expect(cm.locator('.cm-md-strong')).toHaveText('bo日本ცოდნაld');
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    expect(await contentOf(page, doc.id)).toBe('Some **bo日本ცოდნაld** words.\n');
    assertClean();
  });

  test('⌘-click follows a link; a plain click puts the cursor in it', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const target = await createDoc(page, `target-${stamp}`, `Target ${stamp}`, 'Arrived.\n');
    const doc = await createDoc(page, `from-${stamp}`, `From ${stamp}`, `Go [there](./target-${stamp}.md) now.\n`);
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.locator('.cm-md-link').click();
    await expect(cm).toContainText(`(./target-${stamp}.md)`);
    await expect(page).toHaveURL(new RegExp(`/d/${doc.address}$`));
    await page.keyboard.press('Escape');
    await edit(page);
    await page.locator('.cm-md-link').click({ modifiers: ['ControlOrMeta'] });
    await expect(page).toHaveURL(new RegExp(`/d/${target.address}$`));
    await expect(page.locator('.prose')).toContainText('Arrived.');
  });

  test('a page edits as it reads: no second title, tables drawn, wrapped lines joined', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(
      page, `blocks-${stamp}`, `Blocks ${stamp}`,
      `# Blocks ${stamp}\n\nOne line\nwrapped at a column.\n\n| Name | Value |\n|---|---|\n| alpha | 1 |\n`,
    );
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    // The heading that repeats the title is left out, as reading leaves it.
    await expect(cm).not.toContainText(`Blocks ${stamp}`);
    // One paragraph, as it renders.
    await expect(cm).toContainText('One line wrapped at a column.');
    // The table is a table until the cursor goes in.
    const table = cm.locator('.cm-md-table-block table');
    await expect(table).toBeVisible();
    await expect(cm).not.toContainText('|---|');
    await table.getByRole('cell', { name: 'alpha' }).click();
    await expect(cm).toContainText('| alpha | 1 |');
    await page.keyboard.type('x');
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    expect(await contentOf(page, doc.id)).toContain('| xalpha | 1 |');

    // Enter in a paragraph starts a new one: a single line break would be
    // joined back into it, here and when read.
    await cm.getByText('One line wrapped at a column.').click();
    await page.keyboard.press('End');
    await page.keyboard.press('Enter');
    await page.keyboard.type('A new paragraph.');
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByRole('status').filter({ hasText: 'Saved' }).last()).toBeVisible();
    await expect.poll(() => contentOf(page, doc.id)).toContain('wrapped at a column.\n\nA new paragraph.\n');
    assertClean();
  });

  test('End after a link goes past it, so typing carries on outside it', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `end-${stamp}`, `End ${stamp}`, 'Read [the plan](./plan.md)\n');
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.getByText('Read').click();
    await page.keyboard.press('End');
    await page.keyboard.type(' first.');
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    expect(await contentOf(page, doc.id)).toBe('Read [the plan](./plan.md) first.\n');
  });

  test('Source shows the markdown as it is, and is remembered', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `src-${stamp}`, `Src ${stamp}`, 'Some **bold**.\n');
    await page.goto(`/d/${doc.address}`);
    let cm = await edit(page);
    await expect(cm).not.toContainText('**');
    const source = page.getByRole('button', { name: 'Source' });
    await source.click();
    await expect(source).toHaveAttribute('aria-pressed', 'true');
    await expect(cm).toContainText('Some **bold**.');
    await page.keyboard.press('Escape');

    await page.reload();
    cm = await edit(page);
    await expect(page.getByRole('button', { name: 'Source' })).toHaveAttribute('aria-pressed', 'true');
    await expect(cm).toContainText('Some **bold**.');
    // And back.
    await page.getByRole('button', { name: 'Source' }).click();
    await expect(cm).not.toContainText('**');
  });

  test('opening the docs to edit and leaving changes nothing', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    for (const address of ['wiki:codna/data-model', 'wiki:codna/linking', 'wiki:codna/permissions', 'wiki:codna/adr/index']) {
      await page.goto(`/d/${address}`);
      const cm = await edit(page);
      // Through the whole page, where every kind of block gets drawn.
      for (let i = 0; i < 12; i++) await page.keyboard.press('PageDown');
      await page.keyboard.press('ControlOrMeta+End');
      await page.keyboard.press('ControlOrMeta+Home');
      await expect(cm).toBeFocused();
      await expect(page.getByText('No changes yet')).toBeVisible();
      await page.keyboard.press('Escape');
      await expect(page.locator('.prose')).toBeVisible();
    }
    assertClean();
  });
});
