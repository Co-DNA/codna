import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

async function createDoc(page: Page, path: string, slug: string, title: string, content = `# ${title}\n\nBody of ${title}.\n`) {
  const res = await page.request.post('/api/documents', { data: { space: 'wiki', path, slug, title, content } });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string; title: string };
}

/** Waits until the background work has recorded that `from` links to `to`. */
async function expectLinkedFrom(page: Page, to: { address: string }, fromTitle: string) {
  await expect(async () => {
    await page.goto(`/d/${to.address}`);
    await expect(page.locator('footer').getByRole('link', { name: fromTitle })).toBeVisible({ timeout: 1000 });
  }).toPass({ timeout: 20_000 });
}

test.describe('Writing', () => {
  test('a link to another page is picked, not typed, and is a real link', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const target = await createDoc(page, `e2e/pick-${stamp}/other`, 'target', `Picked target ${stamp}`);
    const source = await createDoc(page, `e2e/pick-${stamp}/here`, 'source', `Picking source ${stamp}`, '# Source\n\nSee ');

    await page.goto(`/d/${source.address}`);
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    const cm = page.locator('.cm-content');
    await expect(cm).toBeFocused();
    await page.keyboard.press('ControlOrMeta+End');

    await page.getByRole('button', { name: 'Link to a page' }).click();
    const picker = page.getByRole('dialog', { name: 'Link to a document' });
    await expect(picker).toBeVisible();
    await picker.getByRole('combobox').fill(`Picked target ${stamp}`);
    await picker.getByRole('option', { name: new RegExp(`Picked target ${stamp}`) }).first().click();
    await expect(picker).toBeHidden();
    // Shown as a link, as it reads...
    await expect(cm.locator('.cm-md-link', { hasText: `Picked target ${stamp}` })).toBeVisible();
    // ...and written relative to where this page lives, as the server would
    // write it: the markdown is there in Source.
    await page.getByRole('button', { name: 'Source' }).click();
    await expect(cm).toContainText(`[Picked target ${stamp}](../other/target.md)`);

    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    await page.getByRole('button', { name: 'Done' }).click();
    const link = page.locator('.prose a[data-internal="true"]', { hasText: `Picked target ${stamp}` });
    await expect(link).toHaveAttribute('href', `/d/${target.address}`);
    // And the server agrees: the target lists the source as linking to it.
    await expectLinkedFrom(page, target, `Picking source ${stamp}`);
    assertClean();
  });

  test('inside the editor, ⌘K and [[ pick a link, and [[ stays typed if nothing is picked', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const source = await createDoc(page, `e2e/keys-${stamp}`, 'source', `Keys ${stamp}`, '# Keys\n\n');
    await page.goto(`/d/${source.address}`);
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    const cm = page.locator('.cm-content');
    await expect(cm).toBeFocused();
    await page.keyboard.press('ControlOrMeta+End');

    // ⌘K here picks a link; it does not open quick open and leave the page.
    await page.keyboard.press('ControlOrMeta+k');
    const picker = page.getByRole('dialog', { name: 'Link to a document' });
    await expect(picker).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(picker).toBeHidden();
    await expect(cm).toBeFocused();

    await page.keyboard.type('Before [[');
    await expect(picker).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(picker).toBeHidden();
    await expect(cm).toContainText('Before [[');
  });

  test('"[[" in code is two brackets, not a link', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const doc = await createDoc(page, `e2e/code-${stamp}`, 'cargo', `Cargo ${stamp}`, '# Cargo\n\n');
    await page.goto(`/d/${doc.address}`);
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    const cm = page.locator('.cm-content');
    await expect(cm).toBeFocused();
    await page.keyboard.press('ControlOrMeta+End');
    await page.keyboard.type('```toml\n[[bin]]\n');
    await page.keyboard.type('And `x[[y` inline.');
    await expect(page.getByRole('dialog', { name: 'Link to a document' })).toBeHidden();
    await expect(cm).toContainText('[[bin]]');
    await expect(cm).toContainText('x[[y');
  });

  test('a wiki page is written from source material, and cites it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const filed = await page.request.post('/api/ingest/text', {
      data: { title: `Interview notes ${stamp}`, content: 'What the customer said.' },
    });
    expect(filed.ok(), await filed.text()).toBeTruthy();
    const raw = (await filed.json()) as { address: string };

    await page.goto(`/d/${raw.address}`);
    await page.getByRole('link', { name: 'Write a wiki page from this' }).click();
    await expect(page).toHaveURL(/\/new\?from=/);
    await expect(page.getByLabel('Title')).toHaveValue(`Interview notes ${stamp}`);
    await expect(page.locator('.cm-content .cm-md-link', { hasText: `Interview notes ${stamp}` })).toBeVisible();
    await page.getByRole('button', { name: 'Source' }).click();
    await expect(page.locator('.cm-content')).toContainText(`Source: [Interview notes ${stamp}](`);

    await page.getByLabel('Title').fill(`What customers want ${stamp}`);
    await page.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(page).toHaveURL(/\/d\/wiki:/);
    await expect(page.locator('.prose a[data-internal="true"]', { hasText: `Interview notes ${stamp}` })).toHaveAttribute('href', `/d/${raw.address}`);
    await expectLinkedFrom(page, raw, `What customers want ${stamp}`);
    assertClean();
  });

  test('moving a new page before creating it keeps its links pointing where they did', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const target = await createDoc(page, `e2e/move-${stamp}`, 'target', `Moved-around target ${stamp}`);

    await page.goto(`/new?space=wiki&path=e2e/move-${stamp}`);
    await page.getByLabel('Title').fill(`Mover ${stamp}`);
    await page.locator('.cm-content').click();
    await page.getByRole('button', { name: 'Link to a page' }).click();
    const picker = page.getByRole('dialog', { name: 'Link to a document' });
    await picker.getByRole('combobox').fill(`Moved-around target ${stamp}`);
    await picker.getByRole('option', { name: new RegExp(`Moved-around target ${stamp}`) }).first().click();
    // The address is what is under test: read it as written.
    await page.getByRole('button', { name: 'Source' }).click();
    await expect(page.locator('.cm-content')).toContainText('(./target.md)');

    // Somewhere two folders deeper: the link is rewritten to still reach it.
    await page.getByRole('button', { name: 'Change' }).click();
    await page.getByLabel('Folder').fill(`e2e/move-${stamp}/deeper/still`);
    await expect(page.locator('.cm-content')).toContainText('(../../target.md)');
    await page.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/wiki:e2e/move-${stamp}/deeper/still/mover-${stamp}$`));
    await expect(page.locator('.prose a[data-internal="true"]', { hasText: `Moved-around target ${stamp}` })).toHaveAttribute('href', `/d/${target.address}`);
  });
});
