import { expect, test } from './fixtures/test';
import { createPerson, failOnConsoleErrors, signIn, signInAs } from './helpers';

test.describe('Home', () => {
  test('someone new is shown how to begin, until they have or say so', async ({ page, browser }) => {
    const stamp = Date.now();
    const fresh = { email: `new-${stamp}@codna.test`, name: `New ${stamp}`, password: 'a-new-persons-password' };
    await createPerson(page.request, fresh);
    const ctx = await browser.newContext();
    const them = await ctx.newPage();
    const assertClean = failOnConsoleErrors(them);
    await signInAs(them, fresh);

    const card = them.getByRole('region', { name: 'Get started' });
    await expect(card).toBeVisible();
    // The test server has an MCP endpoint, so connecting an agent comes first.
    await expect(card.getByRole('link')).toHaveText(['Connect your AI agent', 'Add source material', 'Write your first page']);
    await expect(card.locator('li.done')).toHaveCount(0);

    // Adding something ticks its step.
    const filed = await them.request.post('/api/ingest/text', {
      data: { title: `Notes ${stamp}`, content: 'Something to start from.' },
    });
    expect(filed.ok(), await filed.text()).toBeTruthy();
    await them.reload();
    await expect(card.locator('li.done')).toHaveText(/Add source material/);

    // Once their agent has called a tool, connecting is done too.
    await them.route('**/api/auth/me', async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      if (body.user) body.user.agent_last_call_at = new Date().toISOString();
      await route.fulfill({ response: res, json: body });
    });
    await them.reload();
    await expect(card.locator('li.done')).toHaveCount(2);
    await expect(card.locator('li.done').first()).toContainText('Connected: your agent last called just now.');

    // Hidden, it stays hidden.
    await card.getByRole('button', { name: 'Hide Get started' }).click();
    await expect(card).toHaveCount(0);
    await them.reload();
    await expect(them.getByRole('heading', { name: 'Recently updated' })).toBeVisible();
    await expect(them.getByRole('region', { name: 'Get started' })).toHaveCount(0);
    assertClean();
    await ctx.close();
  });

  test('what was read lately is there to go back to, and only for whoever read it', async ({ page }) => {
    await signIn(page);
    await page.goto('/d/wiki:codna/linking');
    await expect(page.locator('.prose')).toBeVisible();
    await page.goto('/d/wiki:codna/permissions');
    await expect(page.locator('.prose')).toBeVisible();

    await page.goto('/');
    const reading = page.getByRole('region', { name: 'Continue reading' });
    await expect(reading.getByRole('link').first()).toHaveText('Permissions');
    await expect(reading.getByRole('link', { name: 'Linking' })).toBeVisible();

    // The palette, opened with nothing typed, offers the same.
    await page.keyboard.press('ControlOrMeta+k');
    const palette = page.getByRole('dialog', { name: 'Quick open' });
    await expect(palette.getByRole('listbox', { name: 'Recently viewed' })).toBeVisible();
    await expect(palette.getByRole('option').first()).toContainText('Permissions');
    // Grouped by when they were opened: both just now, so under Today alone.
    await expect(palette.getByText('Today', { exact: true })).toBeVisible();
    await expect(palette.getByText('Past week', { exact: true })).toHaveCount(0);
    await page.keyboard.press('Escape');

    // Signing out forgets it.
    const me = await (await page.request.get('/api/auth/me')).json();
    await page.locator('aside button.account').click();
    await page.getByRole('menuitem', { name: 'Sign out' }).click();
    await expect(page).toHaveURL(/\/login$/);
    expect(await page.evaluate((id) => localStorage.getItem(`codna:recent:${id}`), me.user.id)).toBeNull();
  });
});
