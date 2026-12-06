import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

async function createDoc(page: Page, slug: string, content: string) {
  const res = await page.request.post('/api/documents', { data: { space: 'wiki', path: 'e2e/format', slug, title: slug, content } });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

async function contentOf(page: Page, id: string): Promise<string> {
  return (await (await page.request.get(`/api/documents/${id}`)).json()).document.content as string;
}

/** Opens the editor with the cursor at the start of the first `text` in the
 *  document, then selects `length` characters from there. */
async function select(page: Page, text: string, length = text.length) {
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  const cm = page.locator('.cm-content');
  await expect(cm).toBeFocused();
  await page.keyboard.press('ControlOrMeta+Home');
  const doc = await cm.evaluate((el) => el.textContent ?? '');
  // Arrow keys step over hidden marks one visible character at a time, which
  // is exactly what the reader sees; count in what is shown.
  for (let i = 0; i < doc.indexOf(text); i++) await page.keyboard.press('ArrowRight');
  for (let i = 0; i < length; i++) await page.keyboard.press('Shift+ArrowRight');
}

/** Saves with ⌘S and waits for this save: the toast of an earlier one may
 *  still be showing, so it is the editor's own status that is read. */
async function save(page: Page) {
  const status = page.locator('.actions .hint');
  await expect(status).toHaveText(/Unsaved changes/);
  await page.keyboard.press('ControlOrMeta+s');
  await expect(status).toHaveText('Saved');
}

test.describe('Formatting', () => {
  test('a toolbar appears over selected text, and its buttons format it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `bar-${Date.now()}`, 'Make this bold, please.\n');
    await page.goto(`/d/${doc.address}`);
    await select(page, 'this');
    const toolbar = page.getByRole('toolbar', { name: 'Format' });
    await expect(toolbar).toBeVisible();
    const bold = toolbar.getByRole('button', { name: 'Bold' });
    await expect(bold).toHaveAttribute('aria-pressed', 'false');
    await bold.click();
    await expect(bold).toHaveAttribute('aria-pressed', 'true');
    // The words stay selected, and the editor keeps the focus.
    await expect(page.locator('.cm-content')).toBeFocused();
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('Make **this** bold, please.\n');

    // And off again: back to exactly what it was.
    await bold.click();
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('Make this bold, please.\n');
    assertClean();
  });

  test('keys format as in any writing tool', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `keys-${Date.now()}`, 'one two three four\n');
    await page.goto(`/d/${doc.address}`);
    await select(page, 'one');
    await page.keyboard.press('ControlOrMeta+b');
    await page.keyboard.press('ArrowRight');
    for (let i = 0; i < 3; i++) await page.keyboard.press('ArrowRight');
    for (let i = 0; i < 3; i++) await page.keyboard.press('Shift+ArrowRight');
    await page.keyboard.press('ControlOrMeta+i');
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('**one** *two* three four\n');

    await page.keyboard.press('ControlOrMeta+Alt+2');
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('## **one** *two* three four\n');
  });

  test('the toolbar is reached from the keyboard; Escape lets go of it, then the selection, then editing', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `esc-${Date.now()}`, 'Some words to format.\n');
    await page.goto(`/d/${doc.address}`);
    await select(page, 'words');
    const toolbar = page.getByRole('toolbar', { name: 'Format' });
    await expect(toolbar).toBeVisible();

    await page.keyboard.press('Alt+F10');
    await expect(toolbar.getByRole('button', { name: 'Bold' })).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(toolbar.getByRole('button', { name: 'Italic' })).toBeFocused();
    await page.keyboard.press('Escape');
    // Back in the text, the selection as it was.
    await expect(page.locator('.cm-content')).toBeFocused();
    await expect(toolbar).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(toolbar).toBeHidden();
    await expect(page.locator('.cm-content')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(page.locator('.prose')).toBeVisible();
  });

  test('no toolbar while dragging, and none in code', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `drag-${Date.now()}`, 'Drag across these words.\n\n```\ncode here\n```\n');
    await page.goto(`/d/${doc.address}`);
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    const words = page.locator('.cm-line', { hasText: 'Drag across' });
    const box = (await words.boundingBox())!;
    await page.mouse.move(box.x + 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(box.x + 120, box.y + box.height / 2, { steps: 4 });
    const toolbar = page.getByRole('toolbar', { name: 'Format' });
    await expect(toolbar).toBeHidden();
    await page.mouse.up();
    await expect(toolbar).toBeVisible();

    const code = page.locator('.cm-line', { hasText: 'code here' });
    await code.click();
    await page.keyboard.press('Home');
    await page.keyboard.press('Shift+End');
    await expect(toolbar).toBeHidden();
  });

  test('Tab moves a list item in under the one above; outside a list it moves on', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `tab-${Date.now()}`, '- one\n- two\n\nA paragraph.\n');
    await page.goto(`/d/${doc.address}`);
    await select(page, 'two', 0);
    await page.keyboard.press('Tab');
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('- one\n  - two\n\nA paragraph.\n');
    await page.keyboard.press('Shift+Tab');
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('- one\n- two\n\nA paragraph.\n');

    // In the paragraph, Tab leaves the text, as from any text box.
    await page.keyboard.press('ControlOrMeta+End');
    await page.keyboard.press('ArrowUp');
    await page.keyboard.press('Tab');
    await expect(page.locator('.cm-content')).not.toBeFocused();
  });
});
