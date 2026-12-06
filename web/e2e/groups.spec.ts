import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, openAccountMenu, signIn, signInAs } from './helpers';

test.describe('Groups and Everyone', () => {
  test('groups are read here, and nothing in the UI runs the instance', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    await (await openAccountMenu(page)).getByRole('menuitem', { name: 'Groups' }).click();
    await expect(page).toHaveURL(/\/groups$/);
    await expect(page.getByRole('heading', { name: 'All groups' })).toBeVisible();
    // Everyone is built in, first, and has no member list to open.
    const everyone = page.locator('li.list-row').filter({ has: page.getByText('Everyone', { exact: true }) });
    await expect(everyone).toContainText('Every person here');
    await expect(everyone.getByRole('button', { name: 'Members' })).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'My groups' })).toBeVisible();
    // By name: nobody needs to know the API calls it "group:everyone".
    await expect(page.locator('.chips').getByText('Everyone', { exact: true })).toBeVisible();
    await expect(page.locator('#main').getByText(/group:/)).toHaveCount(0);

    // Nothing here makes a group, an account or a token: that is the
    // organization's managers', with a management token.
    await expect(page.getByPlaceholder('New group name')).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Accounts' })).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Service tokens' })).toHaveCount(0);
    await expect(page.locator('aside').getByRole('link', { name: 'Admin' })).toHaveCount(0);
    assertClean();

    // The old addresses: People became Groups, and Admin is gone.
    await page.goto('/people');
    await expect(page).toHaveURL(/\/groups$/);
    await page.goto('/admin');
    await expect(page.getByRole('heading', { name: 'There is nothing at this address' })).toBeVisible();
  });

  test('something shared with Everyone reaches every person', async ({ page, browser }) => {
    await signIn(page);
    const stamp = Date.now();
    const title = `Handbook ${stamp}`;
    const doc = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: 'e2e', title, content: `# ${title}\n\nFor everybody.\n` },
    });
    expect(doc.ok()).toBeTruthy();
    const id = (await doc.json()).document.id;
    const shared = await page.request.post('/api/share', {
      data: { documents: [id], recipient: 'everyone', permission: 'read' },
    });
    expect(shared.ok()).toBeTruthy();

    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    // Search is fed by the outbox, so the grant reaches the index a moment
    // after the share returns.
    await expect(async () => {
      await dana.goto(`/search?q=${encodeURIComponent(title)}`);
      await expect(dana.getByRole('link', { name: title })).toBeVisible({ timeout: 2000 });
    }).toPass({ timeout: 15000 });
    await ctx.close();
  });
});
