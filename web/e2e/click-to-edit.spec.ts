import type { Locator, Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

async function createDoc(page: Page, slug: string, title: string, content: string) {
  const res = await page.request.post('/api/documents', { data: { space: 'wiki', path: 'e2e/click', slug, title, content } });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

async function contentOf(page: Page, id: string): Promise<string> {
  return (await (await page.request.get(`/api/documents/${id}`)).json()).document.content as string;
}

/** The point just inside the left edge of the first character of `text`
 *  (its `nth` occurrence) under `scope`: a click there puts the caret before
 *  that character. */
async function pointAt(scope: Locator, text: string, nth = 0): Promise<{ x: number; y: number; top: number }> {
  return scope.evaluate(
    (root, [text, nth]) => {
      const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      let seen = 0;
      for (let n = walker.nextNode() as Text | null; n; n = walker.nextNode() as Text | null) {
        for (let i = n.data.indexOf(text); i >= 0; i = n.data.indexOf(text, i + 1)) {
          if (seen++ !== nth) continue;
          // On screen first: a click can only land where the page shows.
          const box0 = n.parentElement!.getBoundingClientRect();
          if (box0.top < 0 || box0.bottom > innerHeight) n.parentElement!.scrollIntoView({ block: 'center' });
          const range = document.createRange();
          range.setStart(n, i);
          range.setEnd(n, i + 1);
          const box = range.getBoundingClientRect();
          return { x: box.left + 1, y: box.top + box.height / 2, top: box.top };
        }
      }
      throw new Error(`"${text}" is not on the page`);
    },
    [text, nth] as const,
  );
}

const BODY = [
  'Plain words here.',
  '',
  'Some **bold words** and *italic text* and `inline code` here.',
  '',
  '- First item',
  '  - Nested item',
  '- [ ] Task item',
  '',
  '> Quoted line here.',
  '',
  '## Heading two',
  '',
  '| Col A | Col B |',
  '|-------|-------|',
  '| cell one | cell two |',
  '',
  '```js',
  'let value = 1;',
  '```',
  '',
  'Escaped \\*star\\* and Tom &amp; Jerry.',
  '',
  'repeat me, repeat me',
  '',
].join('\n');

/** Where each phrase's first character sits on the page, from the top of
 *  the document rather than the window, so a scroll changes nothing. */
async function topsOf(scope: Locator, phrases: string[]): Promise<number[]> {
  return scope.evaluate((root, phrases) => {
    return phrases.map((text) => {
      const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      for (let n = walker.nextNode() as Text | null; n; n = walker.nextNode() as Text | null) {
        const i = n.data.indexOf(text);
        if (i < 0) continue;
        const range = document.createRange();
        range.setStart(n, i);
        range.setEnd(n, i + 1);
        return range.getBoundingClientRect().top + scrollY;
      }
      throw new Error(`"${text}" is not on the page`);
    });
  }, phrases);
}

/** A page of the blocks whose spacing reading and editing share: paragraphs,
 *  three levels of heading, a list, a quote of two paragraphs and a callout.
 *  (Code blocks and tables show their markdown while editing, so they are
 *  not in it.) */
function rhythm(words: string[]): string {
  const [p1, h1, p2, h2, p3, li1, li2, li3, p4, h3, p5, q, q2, c1, c2, p6] = words;
  return [
    p1, '', `# ${h1}`, '', p2, '', `## ${h2}`, '', p3, '', `- ${li1}`, `- ${li2}`, `- ${li3}`, '', p4, '', `### ${h3}`, '', p5, '',
    `> ${q}`, '>', `> ${q2}`, '', '> [!TIP]', `> ${c1}`, '>', `> ${c2}`, '', p6, '',
  ].join('\n');
}

test.describe('Clicking into the text', () => {
  test('puts the cursor on the character clicked, whatever markup is around it', async ({ page }) => {
    test.setTimeout(90_000);
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `matrix-${Date.now()}`, 'Click matrix', BODY);
    await page.goto(`/d/${doc.address}`);

    // [the text clicked, which occurrence, what the markdown says after "§" is typed there]
    const cases: [string, number, string][] = [
      ['words here', 0, 'Plain §words here.'],
      ['words', 1, '**bold §words**'],
      ['text', 0, '*italic §text*'],
      ['code', 0, '`inline §code`'],
      ['item', 0, '- First §item'],
      ['Nested', 0, '  - §Nested item'],
      ['Task', 0, '- [ ] §Task item'],
      ['Quoted', 0, '> §Quoted line here.'],
      ['two', 0, '## Heading §two'],
      ['two', 1, '| cell one | cell §two |'],
      ['value', 0, 'let §value = 1;'],
      ['star', 0, '\\*§star\\*'],
      ['Jerry', 0, '&amp; §Jerry'],
      ['repeat', 1, 'repeat me, §repeat me'],
    ];

    for (const [text, nth, expected] of cases) {
      const prose = page.locator('.prose');
      await expect(prose).toBeVisible();
      const at = await pointAt(prose, text, nth);
      await page.mouse.click(at.x, at.y);
      await expect(page.locator('.cm-content'), text).toBeFocused();
      await page.keyboard.type('§');
      await page.keyboard.press('ControlOrMeta+s');
      await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
      expect(await contentOf(page, doc.id), `clicked "${text}"`).toContain(expected);
      await page.getByRole('button', { name: 'Done' }).click();
      // Take the § back out, so the next click finds the page as it was.
      const content = await contentOf(page, doc.id);
      const res = await page.request.patch(`/api/documents/${doc.id}`, { data: { content: content.replace('§', '') } });
      expect(res.ok()).toBeTruthy();
      await page.reload();
    }
    assertClean();
  });

  for (const [name, words] of [
    ['English', ['Alpha opening words.', 'Heading one text', 'Bravo after heading one.', 'Heading two text', 'Charlie after heading two.', 'List item one', 'List item two', 'List item three', 'Delta after the list.', 'Heading three text', 'Echo after heading three.', 'Quoted words here.', 'Quoted second paragraph.', 'Callout first words.', 'Callout second words.', 'Foxtrot closing words.']],
    ['Georgian', ['პირველი აბზაცი აქ არის.', 'პირველი სათაური', 'მეორე აბზაცი სათაურის შემდეგ.', 'მეორე სათაური', 'მესამე აბზაცი აქ.', 'სიის პირველი', 'სიის მეორე', 'სიის მესამე', 'მეოთხე აბზაცი სიის შემდეგ.', 'მესამე სათაური', 'მეხუთე აბზაცი აქ.', 'ციტატის სიტყვები.', 'ციტატის მეორე აბზაცი.', 'შენიშვნის პირველი სიტყვები.', 'შენიშვნის მეორე სიტყვები.', 'ბოლო აბზაცი აქ არის.']],
  ] as const) {
    test(`moves no block when editing starts, in ${name}`, async ({ page }) => {
      await signIn(page);
      const doc = await createDoc(page, `rhythm-${name.toLowerCase()}-${Date.now()}`, `Rhythm ${name}`, rhythm([...words]));
      await page.goto(`/d/${doc.address}`);
      const prose = page.locator('.prose');
      await expect(prose).toContainText(words[words.length - 1]);
      if (name === 'Georgian') await expect(prose.locator('xpath=..')).toHaveAttribute('lang', 'ka');
      await page.evaluate(() => document.fonts.ready);
      const reading = await topsOf(prose, [...words]);

      await page.getByRole('button', { name: 'Edit', exact: true }).click();
      const content = page.locator('.cm-content');
      await expect(content).toBeFocused();
      await page.evaluate(() => document.fonts.ready);
      const editing = await topsOf(content, [...words]);

      const moved = words.map((w, i) => ({ w, by: Math.round((editing[i] - reading[i]) * 10) / 10 })).filter((m) => Math.abs(m.by) > 1);
      expect(moved, 'blocks that moved when editing started').toEqual([]);
    });
  }

  test('a heading under the title it repeats moves no block when editing starts', async ({ page }) => {
    await signIn(page);
    for (const level of ['#', '##', '###']) {
      // The opening "# Plan" says what the title says: reading leaves it out
      // and the editor hides it, so the heading after it is the first shown.
      const doc = await createDoc(page, `title-heading-${level.length}-${Date.now()}`, 'Plan', `# Plan\n\n${level} Goals here\n\nShip it soon.\n`);
      await page.goto(`/d/${doc.address}`);
      const prose = page.locator('.prose');
      await expect(prose).toContainText('Ship it soon.');
      await page.evaluate(() => document.fonts.ready);
      const reading = await topsOf(prose, ['Goals here', 'Ship it soon.']);
      await page.getByRole('button', { name: 'Edit', exact: true }).click();
      const content = page.locator('.cm-content');
      await expect(content).toBeFocused();
      await page.evaluate(() => document.fonts.ready);
      const editing = await topsOf(content, ['Goals here', 'Ship it soon.']);
      const moved = editing.map((t, i) => Math.round((t - reading[i]) * 10) / 10);
      expect(moved.every((by) => Math.abs(by) <= 1), `under "${level} Goals here", moved by ${moved}`).toBe(true);
      await page.getByRole('button', { name: 'Done' }).click();
    }
  });

  test('a title of several lines keeps them when editing starts', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const title = 'Handing over the on-call rota when someone leaves the team in the middle of a quarter';
    const doc = await createDoc(page, `long-title-${Date.now()}`, title, 'The first words under the title.\n\nAnd more.\n');
    for (const width of [1280, 390]) {
      await page.setViewportSize({ width, height: 900 });
      await page.goto(`/d/${doc.address}`);
      const heading = page.locator('h1.page-title');
      await expect(heading).toHaveText(title);
      await page.evaluate(() => document.fonts.ready);
      const before = await heading.boundingBox();
      const [first] = await topsOf(page.locator('.prose'), ['The first words']);
      await page.getByRole('button', { name: 'Edit', exact: true }).click();
      await expect(page.locator('.cm-content')).toBeFocused();
      const field = page.getByRole('textbox', { name: 'Title' });
      await expect(field).toHaveValue(title);
      const after = await field.boundingBox();
      const [firstEditing] = await topsOf(page.locator('.cm-content'), ['The first words']);
      expect(before!.height, `the heading is more than one line at ${width}px`).toBeGreaterThan(80);
      expect(Math.abs(after!.height - before!.height), `the title field's height at ${width}px`).toBeLessThanOrEqual(1);
      expect(Math.abs(firstEditing - first), `the text under the title at ${width}px`).toBeLessThanOrEqual(1);
      // Enter adds no line, and a pasted break becomes a space.
      await field.focus();
      await page.keyboard.press('End');
      await page.keyboard.press('Enter');
      await expect(field).toHaveValue(title);
      await page.getByRole('button', { name: 'Done' }).click();
    }
    assertClean();
  });

  test('keeps the clicked line where it was, and comes back to it', async ({ page }) => {
    await signIn(page);
    const paragraphs = Array.from({ length: 40 }, (_, i) => `Paragraph number ${i + 1} says something.`).join('\n\n');
    const doc = await createDoc(page, `place-${Date.now()}`, 'Place', paragraphs + '\n');
    await page.goto(`/d/${doc.address}`);
    const prose = page.locator('.prose');
    await prose.getByText('Paragraph number 25 says').scrollIntoViewIfNeeded();
    const at = await pointAt(prose, 'number 25');
    await page.mouse.click(at.x, at.y);
    const cursor = page.locator('.cm-cursor').first();
    await expect(cursor).toBeVisible();
    const box = await cursor.boundingBox();
    expect(Math.abs(box!.y - at.top)).toBeLessThanOrEqual(8);

    await page.keyboard.press('Escape');
    await expect(prose).toBeVisible();
    const back = await pointAt(prose, 'number 25');
    expect(Math.abs(back.top - at.top)).toBeLessThanOrEqual(12);
  });

  test('a link is followed, a drag selects, and a double-click selects a word to replace', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const target = await createDoc(page, `to-${stamp}`, `To ${stamp}`, 'Arrived.\n');
    const doc = await createDoc(page, `links-${stamp}`, `Links ${stamp}`, `Go [there](./to-${stamp}.md) now.\n\nSelect these words please.\n`);
    await page.goto(`/d/${doc.address}`);
    const prose = page.locator('.prose');

    // A drag is a selection, as when reading.
    const from = await pointAt(prose, 'these');
    const to = await pointAt(prose, 'please');
    await page.mouse.move(from.x, from.y);
    await page.mouse.down();
    await page.mouse.move(to.x, to.y, { steps: 5 });
    await page.mouse.up();
    await expect(page.locator('.cm-content')).toHaveCount(0);
    expect(await page.evaluate(() => getSelection()?.toString())).toContain('these words');
    // And a click that only clears it stays in reading.
    const elsewhere = await pointAt(prose, 'Select');
    await page.mouse.click(elsewhere.x, elsewhere.y);
    await expect(page.locator('.cm-content')).toHaveCount(0);

    // A double-click selects the word: what is typed replaces it. The first
    // click opens the editor; the second, a moment later as a person's is,
    // lands in it and selects the word there.
    const word = await pointAt(prose, 'words');
    await page.mouse.move(word.x + 4, word.y);
    await page.mouse.down({ clickCount: 1 });
    await page.mouse.up({ clickCount: 1 });
    await page.waitForTimeout(120);
    await page.mouse.down({ clickCount: 2 });
    await page.mouse.up({ clickCount: 2 });
    await expect(page.locator('.cm-content')).toBeFocused();
    await page.keyboard.type('terms');
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    expect(await contentOf(page, doc.id)).toContain('Select these terms please.');
    await page.getByRole('button', { name: 'Done' }).click();

    // A link goes where it points.
    await prose.getByRole('link', { name: 'there' }).click();
    await expect(page).toHaveURL(new RegExp(`/d/${target.address}$`));
    await expect(page.locator('.cm-content')).toHaveCount(0);
  });

  test('someone who can only read, reads', async ({ page, browser }) => {
    await signIn(page);
    const doc = await createDoc(page, `ro-${Date.now()}`, 'Read only', 'Nothing to change here.\n');
    const shared = await page.request.post('/api/share', { data: { documents: [doc.address], recipient: DANA.email, permission: 'read' } });
    expect(shared.ok(), await shared.text()).toBeTruthy();

    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    await dana.goto(`/d/${doc.address}`);
    const at = await pointAt(dana.locator('.prose'), 'change');
    await dana.mouse.click(at.x, at.y);
    await dana.waitForTimeout(500);
    await expect(dana.locator('.cm-content')).toHaveCount(0);
    expect(await dana.locator('.prose').evaluate((el) => getComputedStyle(el).cursor)).not.toBe('text');
    await ctx.close();
  });
});

test.describe('Ticking a checkbox while reading', () => {
  test('saves that one change as a version, with a note naming the item', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `tick-${Date.now()}`, 'Tick', '- [ ] Write the plan\n- [x] Read the brief\n  - [ ] Nested step\n');
    await page.goto(`/d/${doc.address}`);
    const boxes = page.locator('.prose input[type="checkbox"]');
    await expect(boxes).toHaveCount(3);
    await expect(boxes.first()).toBeEnabled();
    await boxes.first().click();
    await expect.poll(() => contentOf(page, doc.id)).toBe('- [x] Write the plan\n- [x] Read the brief\n  - [ ] Nested step\n');
    // Still reading: a tick is not an edit.
    await expect(page.locator('.cm-content')).toHaveCount(0);
    await expect(boxes.first()).toBeChecked();

    await boxes.nth(2).click();
    await expect.poll(() => contentOf(page, doc.id)).toBe('- [x] Write the plan\n- [x] Read the brief\n  - [x] Nested step\n');
    await boxes.nth(1).click();
    await expect.poll(() => contentOf(page, doc.id)).toBe('- [x] Write the plan\n- [ ] Read the brief\n  - [x] Nested step\n');

    const history = await (await page.request.get(`/api/documents/${doc.id}/history`)).json();
    expect(history.revisions[0].change_summary).toBe('Unticked “Read the brief”');
    expect(history.revisions[1].change_summary).toBe('Ticked “Nested step”');
    assertClean();
  });

  test('a reader’s checkboxes are read-only', async ({ page, browser }) => {
    await signIn(page);
    const doc = await createDoc(page, `tick-ro-${Date.now()}`, 'Tick ro', '- [ ] Not yours to tick\n');
    const shared = await page.request.post('/api/share', { data: { documents: [doc.address], recipient: DANA.email, permission: 'read' } });
    expect(shared.ok(), await shared.text()).toBeTruthy();
    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    await dana.goto(`/d/${doc.address}`);
    await expect(dana.locator('.prose input[type="checkbox"]')).toBeDisabled();
    await ctx.close();
  });
});
