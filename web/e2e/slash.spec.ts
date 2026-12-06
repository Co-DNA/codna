import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

async function createDoc(page: Page, slug: string, title: string, content: string) {
  const res = await page.request.post('/api/documents', { data: { space: 'wiki', path: 'e2e/slash', slug, title, content } });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

async function contentOf(page: Page, id: string): Promise<string> {
  return (await (await page.request.get(`/api/documents/${id}`)).json()).document.content as string;
}

/** Opens the editor with the cursor at the end of the text. */
async function editAtEnd(page: Page) {
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(page.locator('.cm-content')).toBeFocused();
  await page.keyboard.press('ControlOrMeta+End');
}

/** Saves with ⌘S and waits for this save: the toast of an earlier one may
 *  still be showing, so it is the editor's own status that is read. */
async function save(page: Page) {
  const status = page.locator('.actions .hint');
  await expect(status).toHaveText(/Unsaved changes/);
  await page.keyboard.press('ControlOrMeta+s');
  await expect(status).toHaveText('Saved');
}

test.describe('Slash menu', () => {
  test('"/" offers the blocks, typing narrows them, Enter turns the line into one', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `menu-${Date.now()}`, 'Menu', 'Intro.\n\n');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);
    await page.keyboard.type('/');
    const menu = page.locator('.cm-editor').getByRole('listbox');
    await expect(menu).toBeVisible();
    await expect(menu.getByRole('option')).toHaveCount(12);
    await page.keyboard.type('h2');
    await expect(menu.getByRole('option').first()).toHaveText(/Heading 2/);
    await expect(menu.getByRole('option').first()).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Enter');
    await expect(menu).toBeHidden();
    await page.keyboard.type('Section');
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('Intro.\n\n## Section');
    assertClean();
  });

  test('Escape closes the menu and keeps writing', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `esc-${Date.now()}`, 'Esc', 'Text.\n\n');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);
    await page.keyboard.type('/');
    const menu = page.locator('.cm-editor').getByRole('listbox');
    await expect(menu).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(menu).toBeHidden();
    // Still editing: the menu took the Escape, not the page.
    await expect(page.locator('.cm-content')).toBeFocused();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await page.keyboard.type('a slash stays.');
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('Text.\n\n/a slash stays.');
  });

  test('no menu in "and/or", nor in code', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `none-${Date.now()}`, 'None', '```\nconst x = 1;\n```\n\n');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);
    const menu = page.locator('.cm-editor').getByRole('listbox');
    await page.keyboard.type('this and/or that');
    await expect(menu).toBeHidden();
    await page.locator('.cm-line', { hasText: 'const x' }).click();
    await page.keyboard.press('End');
    await page.keyboard.type(' /');
    await expect(menu).toBeHidden();
  });

  test('a divider under a paragraph leaves the paragraph a paragraph', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `hr-${Date.now()}`, 'Rule', 'A paragraph.');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);
    await page.keyboard.press('Enter');
    await page.keyboard.type('/divider');
    await expect(page.locator('.cm-editor').getByRole('option').first()).toHaveText(/Divider/);
    await page.keyboard.press('Enter');
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('A paragraph.\n\n---\n');
  });

  test('a table comes with its first heading ready to be named', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `table-${Date.now()}`, 'Table', 'People:\n\n');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);
    await page.keyboard.type('/table');
    await page.locator('.cm-editor').getByRole('option', { name: /Table/ }).click();
    await page.keyboard.type('Name');
    await save(page);
    expect(await contentOf(page, doc.id)).toBe('People:\n\n| Name | Column 2 |\n| --- | --- |\n|  |  |');
  });

  test('"/link" picks a page and writes the link', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    await createDoc(page, `target-${stamp}`, `Slash target ${stamp}`, 'Here.\n');
    const doc = await createDoc(page, `linking-${stamp}`, 'Linking', 'See ');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);
    await page.keyboard.type('/link');
    await expect(page.locator('.cm-editor').getByRole('option').first()).toHaveText(/Link to a page/);
    await page.keyboard.press('Enter');
    const picker = page.getByRole('dialog', { name: 'Link to a document' });
    await expect(picker).toBeVisible();
    await picker.getByRole('combobox').fill(`Slash target ${stamp}`);
    await picker.getByRole('option', { name: new RegExp(`Slash target ${stamp}`) }).first().click();
    await save(page);
    expect(await contentOf(page, doc.id)).toBe(`See [Slash target ${stamp}](./target-${stamp}.md)`);
  });
});
