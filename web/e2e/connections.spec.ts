import { expect, test } from './fixtures/test';
import { DANA, OWNER, failOnConsoleErrors, signIn, signInAs } from './helpers';

/** People's own connections (adr/0025): made on the Connections page when
 *  management lets members, shared with a teammate for use, never read back. */
test.describe('Connections people make', () => {
  test('one is made, shared with a teammate who uses it by its name, and removed', async ({ page, browser }) => {
    const assertClean = failOnConsoleErrors(page);
    const token = process.env.CODNA_E2E_TOKEN;
    expect(token, 'CODNA_E2E_TOKEN must hold a management token (see `make e2e`)').toBeTruthy();
    const manage = { Authorization: `Bearer ${token}` };
    const stamp = Date.now();
    const name = `ads-${stamp}`;
    const policy = (await (await page.request.get('/api/manage/connection-policy', { headers: manage })).json()).policy;
    const caps = (await (await page.request.get('/api/manage/automations/capabilities', { headers: manage })).json()).capabilities;

    try {
      // While only management makes them, the page says so and offers nothing.
      expect((await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: false } })).ok()).toBeTruthy();
      await signIn(page);
      // Connections has its own place in the sidebar, not only under Automations.
      await page.goto('/');
      await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Connections' }).click();
      await expect(page).toHaveURL(/\/connections$/);
      await expect(page.getByText('Only whoever runs this CoDNA makes connections here')).toBeVisible();
      await expect(page.getByRole('button', { name: 'New connection' })).toHaveCount(0);

      expect((await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: true, hosts: [] } })).ok()).toBeTruthy();
      expect((await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: true } })).ok()).toBeTruthy();
      await page.reload();
      await page.getByRole('button', { name: 'New connection' }).click();
      const form = page.getByRole('form', { name: 'New connection' });
      // The kind first, then only its fields, with a name to start from.
      await expect(form.getByLabel('Name')).toHaveCount(0);
      await form.getByRole('radio', { name: 'Webhook' }).check();
      await expect(form.getByLabel('Name')).toBeFocused();
      await expect(form.getByLabel('Name')).toHaveValue(/^webhook/);
      await expect(form.getByLabel('Header')).toBeHidden();
      await form.getByLabel('Name').fill(name);
      // A name that never resolves: nothing leaves this spec.
      await form.getByLabel('Address', { exact: true }).fill('https://ads.example.invalid/v1/hook');
      await form.getByLabel(/^Token\b/).fill('Bearer e2e-secret');
      await form.getByLabel('What it is for').fill('Campaign numbers, by day');
      await form.getByRole('button', { name: 'Make it' }).click();

      // Made, it opens to show what it holds; its row says it is on.
      const card = page.locator('section', { hasText: 'Yours' }).locator('li.list-row').filter({ hasText: name });
      await expect(card.locator('.status')).toHaveText('On');
      await expect(card).toContainText('posts to ads.example.invalid');
      await expect(card).toContainText('Sends Authorization');
      await expect(card).toContainText(`actions.post('${name}', { … })`);
      await expect(page.locator('main')).not.toContainText('e2e-secret');

      // Switched off and on from its row.
      const toggle = card.getByRole('switch', { name: `${name} on` });
      await expect(toggle).toHaveAttribute('aria-checked', 'true');
      await toggle.click();
      await expect(card.locator('.status')).toHaveText('Off');
      await expect(toggle).toHaveAttribute('aria-checked', 'false');
      await toggle.click();
      await expect(card.locator('.status')).toHaveText('On');

      // Closed, it is one line; opened again, the rest is back.
      await card.locator('.list-row-main').click();
      await expect(card.getByRole('button', { name: 'Share…' })).toHaveCount(0);
      await card.locator('.list-row-main').click();
      await card.getByRole('button', { name: 'Share…' }).click();
      await card.getByRole('combobox', { name: 'Share with' }).fill(DANA.email);
      // To see its data is offered first (adr/0038); her scripts are to name it.
      await card.getByLabel('To').selectOption('use');
      await card.getByRole('button', { name: 'Share', exact: true }).click();
      await expect(page.getByRole('status').filter({ hasText: `may use ${name}` })).toBeVisible();
      await expect(card.locator('.chip')).toHaveCount(1);

      // Dana is told, sees it shared with her, and her scripts name it.
      const other = await browser.newContext();
      const dana = await other.newPage();
      await signInAs(dana, DANA);
      await dana.goto('/inbox');
      await expect(dana.locator('.feed li').filter({ hasText: `let you use the connection ${name}` })).toBeVisible();
      await dana.goto('/connections');
      const shared = dana.locator('section', { hasText: 'Shared with you' }).locator('li').filter({ hasText: name });
      await expect(shared.getByRole('switch')).toHaveCount(0);
      await shared.locator('.list-row-main').click();
      await expect(shared).toContainText(`actions.post('${name}'`);
      const reach = await (await dana.request.get('/api/automations/connections')).json();
      const theirs = (reach.connections as { name: string; owner?: string }[]).find((c) => c.name === name);
      expect(theirs?.owner).toBe(OWNER.email);

      // She may use it, and nothing more.
      const mine = await (await page.request.get('/api/connections')).json();
      const id = (mine.own as { id: string; name: string }[]).find((c) => c.name === name)!.id;
      expect((await dana.request.patch(`/api/connections/${id}`, { data: { description: 'hers now' } })).status()).toBe(404);
      expect((await dana.request.post(`/api/connections/${id}/share`, { data: { with: 'everyone' } })).status()).toBe(404);
      await other.close();

      await card.getByRole('button', { name: 'Remove' }).click();
      await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
      await expect(card).toHaveCount(0);
    } finally {
      const left = await (await page.request.get('/api/connections')).json().catch(() => ({ own: [] }));
      for (const c of (left.own ?? []) as { id: string; name: string }[]) {
        if (c.name === name) await page.request.delete(`/api/connections/${c.id}`);
      }
      await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: policy.members, hosts: policy.hosts } });
      await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: caps.connections } });
    }
    assertClean();
  });
});
