import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { documentAction, failOnConsoleErrors, signIn } from './helpers';

/* A page's frontmatter, typed at the top of its text (docs/adr/0049): kept
 * apart from the text when saved, and put back at the top to be edited. */

async function createDoc(page: Page, slug: string, content: string) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path: 'e2e', title: 'Runbook', slug, content },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

/** Where each phrase's first character sits, from the top of the document,
 *  so a scroll changes nothing (as click-to-edit.spec.ts measures). */
async function topsOf(page: Page, phrases: string[]): Promise<number[]> {
  return page.locator('div.text').evaluate((root, phrases) => phrases.map((text) => {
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
  }), phrases);
}

async function edit(page: Page) {
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  const cm = page.locator('.cm-content');
  await expect(cm).toBeFocused();
  return cm;
}

test.describe('frontmatter', () => {
  test('typed at the top, it is kept apart, and comes back there to edit', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `front-${Date.now()}`, '# Runbook\n\nSteps.\n');
    await page.goto(`/d/${doc.address}`);

    let cm = await edit(page);
    await cm.fill('---\nowner: ops\nreviewed: 2026\n---\n\n# Runbook\n\nSteps.\n');
    // Not a rule and a heading: the page's properties, as reading shows them.
    const drawn = cm.locator('dl[aria-label="Properties"]');
    await expect(drawn.locator('dt')).toHaveText(['Owner', 'Reviewed']);
    await expect(page.locator('.cm-line.cm-md-h2')).toHaveCount(0);
    // With the cursor in it, the YAML as written.
    await page.keyboard.press('ControlOrMeta+Home');
    await expect(page.locator('.cm-line.cm-md-front')).toHaveCount(4);
    await expect(drawn).toHaveCount(0);
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();

    // Read, the page is its text alone.
    const prose = page.locator('.prose');
    await expect(prose).toContainText('Steps.');
    await expect(prose).not.toContainText('owner');
    await expect(prose.locator('hr')).toHaveCount(0);
    // The frontmatter is the page's, in Page info and to the API.
    await documentAction(page, 'Page info');
    const info = page.getByRole('dialog', { name: 'Page info' });
    await expect(info).toContainText('owner');
    await expect(info).toContainText('ops');
    await info.getByRole('button', { name: 'Close' }).click();
    const saved = (await (await page.request.get(`/api/documents/${doc.id}`)).json()).document;
    expect(saved.content).toBe('# Runbook\n\nSteps.\n');
    expect(saved.frontmatter).toEqual({ owner: 'ops', reviewed: 2026 });

    // Opened again, it is at the top of the text: a click on a row opens it
    // there, at that key.
    cm = await edit(page);
    await cm.locator('dl[aria-label="Properties"] dt', { hasText: 'Owner' }).click();
    await expect(page.locator('.cm-line').first()).toHaveText('---');
    await expect(page.locator('.cm-line.cm-md-front').nth(1)).toHaveText('owner: ops');
    expect(await page.evaluate(() => getSelection()?.focusNode?.textContent)).toBe('owner: ops');
    await cm.fill('---\nowner: it\n---\n\n# Runbook\n\nSteps.\n');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Saved' }).last()).toBeVisible();
    const again = (await (await page.request.get(`/api/documents/${doc.id}`)).json()).document;
    expect(again.frontmatter).toEqual({ owner: 'it' });

    // Taken out of the text, it is gone.
    // Selected with the editor's own key, not fill(): fill selects in the DOM
    // and types a moment later, and with the properties drawn at the top the
    // editor has to hear of that selection before the typing lands. With
    // nothing moving on the page it sometimes had not, and the text was added
    // at the end instead.
    await edit(page);
    await page.keyboard.press('ControlOrMeta+A');
    await page.keyboard.insertText('# Runbook\n\nSteps.\n');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.locator('.prose')).toBeVisible();
    await expect.poll(async () => (await (await page.request.get(`/api/documents/${doc.id}`)).json()).document.frontmatter ?? {}).toEqual({});
    assertClean();
  });

  test('a link in it is a link: in Page info, and in what links to its target', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const company = await createDoc(page, `front-co-${stamp}`, '# Company\n');
    const contact = await createDoc(page, `front-contact-${stamp}`,
      `---\ncompany: "[Company](./front-co-${stamp}.md)"\n---\n\nMet at a conference.\n`);

    await page.goto(`/d/${contact.address}`);
    await documentAction(page, 'Page info');
    const info = page.getByRole('dialog', { name: 'Page info' });
    const link = info.getByRole('link', { name: 'Company' });
    await expect(link).toHaveAttribute('href', `/d/${company.address}`);
    await info.getByRole('button', { name: 'Close' }).click();

    // The link graph is written after the save, so the target may take a
    // moment to list it.
    await expect.poll(async () => {
      const res = await page.request.get(`/api/documents/${company.id}/backlinks`);
      return ((await res.json()).backlinks ?? []).length;
    }).toBe(1);
    await page.goto(`/d/${company.address}`);
    await expect(page.locator('#backlinks').getByRole('link', { name: 'Runbook' })).toHaveAttribute('href', `/d/${contact.address}`);
  });

  test('it is shown under the title, key beside value, while reading', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const company = await createDoc(page, `props-co-${stamp}`, '# Company\n');
    const contact = await createDoc(page, `props-${stamp}`,
      `---\ncompany: "[Company](./props-co-${stamp}.md)"\nemail: ana@example.com\nactive: true\nnote: ""\nroles: [cto, founder]\n---\n\nMet at a conference.\n`);

    await page.goto(`/d/${contact.address}`);
    const props = page.locator('dl[aria-label="Properties"]');
    await expect(props).toBeVisible();
    // In the frontmatter's order, each key as a label, the empty note left out.
    await expect(props.locator('dt')).toHaveText(['Active', 'Company', 'Email', 'Roles']);
    await expect(props.locator('dd')).toHaveText(['Yes', 'Company', 'ana@example.com', 'ctofounder']);
    await expect(props.locator('dd[data-kind="list"] .tag')).toHaveText(['cto', 'founder']);
    await expect(props.getByRole('link', { name: 'Company' })).toHaveAttribute('href', `/d/${company.address}`);
    await expect(props.getByRole('link', { name: 'ana@example.com' })).toHaveAttribute('href', 'mailto:ana@example.com');
    // Not part of the text, which is read as it was written.
    await expect(page.locator('.prose')).toHaveText('Met at a conference.');

    // Editing, the editor draws it the same, until the cursor goes into it.
    const cm = await edit(page);
    await expect(cm.locator('dl[aria-label="Properties"] dt')).toHaveText(['Active', 'Company', 'Email', 'Roles']);
    await page.keyboard.press('ArrowUp');
    await expect(page.locator('.cm-line').first()).toHaveText('---');
    await page.keyboard.press('Escape');
    await expect(props).toBeVisible();

    // A link followed from it opens its page.
    await props.getByRole('link', { name: 'Company' }).click();
    await expect(page).toHaveURL(new RegExp(`/d/${company.address}$`));
    assertClean();
  });

  for (const [name, body] of [
    ['a paragraph', 'Steps to follow.\n\nThen more.\n'],
    ['a heading', '## Steps to follow\n\nThen more.\n'],
    ['the title heading reading leaves out', '# Runbook\n\nSteps to follow.\n\nThen more.\n'],
  ] as const) {
    test(`moves nothing when a click starts editing, above ${name}`, async ({ page }) => {
      await signIn(page);
      const doc = await createDoc(page, `props-still-${Date.now()}`,
        `---\nowner: ops\nemail: ana@example.com\nroles: [cto, founder]\nactive: true\nwhen: 2026-11-10\n---\n\n${body}`);
      await page.goto(`/d/${doc.address}`);
      await expect(page.locator('.prose')).toContainText('Then more.');
      await page.evaluate(() => document.fonts.ready);
      const phrases = ['ops', 'ana@example.com', 'founder', 'Steps to follow', 'Then more.'];
      const reading = await topsOf(page, phrases);

      await page.locator('.prose').getByText('Then more.').click();
      await expect(page.locator('.cm-content')).toBeFocused();
      await page.evaluate(() => document.fonts.ready);
      const editing = await topsOf(page, phrases);
      const moved = phrases.map((p, i) => ({ p, by: Math.round((editing[i] - reading[i]) * 10) / 10 })).filter((m) => Math.abs(m.by) > 1);
      expect(moved, 'what moved when editing started').toEqual([]);
    });
  }

  test('a raw page CoDNA filed shows no properties: they are in Page info', async ({ page }) => {
    await signIn(page);
    const res = await page.request.post('/api/ingest/text', { data: { title: `Pasted ${Date.now()}`, content: 'As it came.\n' } });
    expect(res.ok(), await res.text()).toBeTruthy();
    const { address } = (await res.json()) as { address: string };
    await page.goto(`/d/${address}`);
    await expect(page.locator('.prose')).toContainText('As it came.');
    await expect(page.locator('dl[aria-label="Properties"]')).toHaveCount(0);
    await documentAction(page, 'Page info');
    await expect(page.getByRole('dialog', { name: 'Page info' })).toContainText('converter');
  });

  test('YAML that does not read is refused, and the text stays to be put right', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `front-bad-${Date.now()}`, '# Runbook\n\nSteps.\n');
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.fill('---\nowner: [ops\n---\n\nSteps.\n');
    await page.keyboard.press('ControlOrMeta+s');
    const alert = page.getByRole('alert');
    await expect(alert).toContainText('frontmatter at the top of the page is not valid YAML on line 2');
    await expect(cm).toContainText('owner: [ops');
    const kept = (await (await page.request.get(`/api/documents/${doc.id}`)).json()).document;
    expect(kept.version).toBe(1);
  });

  test('a block that would unfold to gigabytes is text, opens to edit, and is refused by its line', async ({ page }) => {
    // The save it ends with is refused on purpose.
    const assertClean = failOnConsoleErrors(page, [/400 \(Bad Request\)/]);
    await signIn(page);
    // Each line holds ten uses of the line before (internal/markdown/plainyaml.go).
    const lines = ['a: &a [x, x, x, x, x, x, x, x, x, x]'];
    for (let i = 1; i < 9; i++) {
      const [prev, name] = [String.fromCharCode(96 + i), String.fromCharCode(97 + i)];
      lines.push(`${name}: &${name} [${Array(10).fill(`*${prev}`).join(', ')}]`);
    }
    const block = `---\n${lines.join('\n')}\n---\n`;
    // Saved over the API, where a block that does not read stays in the text.
    const started = Date.now();
    const doc = await createDoc(page, `front-unfolds-${Date.now()}`, `${block}\nSteps.\n`);
    expect(Date.now() - started).toBeLessThan(5000);
    const saved = (await (await page.request.get(`/api/documents/${doc.id}`)).json()).document;
    expect(saved.content.startsWith('---\na: &a')).toBe(true);
    expect(saved.frontmatter ?? {}).toEqual({});

    // Reading it and opening it to edit both still answer.
    await page.goto(`/d/${doc.address}`);
    await expect(page.locator('.prose')).toContainText('Steps.');
    const cm = await edit(page);
    await expect(cm).toContainText('a: &a [x, x');
    await cm.press('ControlOrMeta+End');
    await page.keyboard.type('More.');
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByRole('alert')).toContainText('names a value to use it again on line 2');
    const kept = (await (await page.request.get(`/api/documents/${doc.id}`)).json()).document;
    expect(kept.version).toBe(1);
    assertClean();
  });
});
