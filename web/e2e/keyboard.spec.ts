import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

test.describe('Keyboard', () => {
  test('e edits, Escape leaves an untouched edit, and the palette opens documents', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/d/wiki:codna/permissions');
    await expect(page.locator('.prose h2').first()).toBeVisible();

    await page.keyboard.press('e');
    await expect(page.locator('.cm-content')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(page.locator('.cm-content')).toHaveCount(0);
    await expect(page.locator('.prose')).toBeVisible();

    await page.keyboard.press('ControlOrMeta+k');
    const palette = page.getByRole('dialog', { name: 'Quick open' });
    await expect(palette).toBeVisible();
    await expect(palette.getByRole('combobox')).toBeFocused();
    await palette.getByRole('combobox').fill('Linking');
    // A row is named by its title and its address: "Linking wiki:codna/linking".
    const option = palette.getByRole('option', { name: /^Linking wiki:codna\/linking$/ });
    await expect(option).toBeVisible();
    // Arrows move the selection; the first row starts selected.
    await expect(palette.getByRole('option').first()).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('ArrowDown');
    await expect(palette.getByRole('option').nth(1)).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('ArrowUp');
    await expect(palette.getByRole('option').first()).toHaveAttribute('aria-selected', 'true');
    await option.click();
    await expect(page).toHaveURL(/\/d\/wiki:codna\/linking$/);
    await expect(palette).toBeHidden();

    // The last option is always "search for this", and Enter takes it. (The
    // search is typo tolerant, so even nonsense may have matches above it.)
    await page.keyboard.press('ControlOrMeta+k');
    await palette.getByRole('combobox').fill('zzz-nothing-matches');
    await expect(palette.getByRole('option', { name: /Search for/ })).toBeVisible();
    // New results put the selection back at the top, so wait for them first.
    await expect(palette.getByRole('listbox')).toHaveAttribute('aria-busy', 'false');
    await page.keyboard.press('End');
    await expect(palette.getByRole('option', { name: /Search for/ })).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/search\?q=zzz-nothing-matches/);
    assertClean();
  });

  test('following a tree link from the editor lands in read mode', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    for (const slug of ['one', 'two']) {
      const res = await page.request.post('/api/documents', {
        data: { space: 'wiki', path: `e2e/kb-${stamp}`, title: `${slug} ${stamp}`, slug, content: `# ${slug}\n` },
      });
      expect(res.ok()).toBeTruthy();
    }
    await page.goto(`/d/wiki:e2e/kb-${stamp}/one`);
    await expect(page.locator('.prose')).toContainText('one');
    await page.keyboard.press('e');
    await expect(page.locator('.cm-content')).toBeVisible();
    // Nothing typed, so nothing asks; the next document opens for reading.
    await page.locator('aside').getByRole('treeitem', { name: `two ${stamp}` }).click();
    await expect(page).toHaveURL(new RegExp(`/two$`));
    await expect(page.locator('.cm-content')).toHaveCount(0);
    await expect(page.locator('.prose')).toContainText('two');
  });

  test('Enter in quick open takes the answer to what was typed, however slow it is', async ({ page }) => {
    await signIn(page);
    await page.goto('/');
    // The app listens for keys once it has started (WebKit is slower to).
    await expect(page.locator('main#main')).toBeVisible();
    // Searches answer slowly, so Enter arrives while the rows on screen are
    // still the recently viewed or updated ones.
    await page.route('**/api/search?**', async (route) => {
      await new Promise((r) => setTimeout(r, 600));
      await route.continue();
    });
    await page.keyboard.press('ControlOrMeta+k');
    const palette = page.getByRole('dialog', { name: 'Quick open' });
    await expect(palette.getByRole('option').first()).toBeVisible();
    await palette.getByRole('combobox').pressSequentially('Linking');
    await page.keyboard.press('Enter');
    await expect(page).toHaveURL(/\/d\/wiki:codna\/linking$/);
  });
});
