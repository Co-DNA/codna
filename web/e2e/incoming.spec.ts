import { createHmac } from 'node:crypto';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

/** Another app starts an automation (adr/0027): an incoming connection made
 *  on the Connections page has an address only its owner sees; what is sent
 *  there is kept and shown; an automation listening to it runs on each
 *  request, as its owner. */
test.describe('Automations other apps start', () => {
  test('an address is made, sent to, and starts the automation listening to it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const token = process.env.CODNA_E2E_TOKEN;
    expect(token, 'CODNA_E2E_TOKEN must hold a management token (see `make e2e`)').toBeTruthy();
    const manage = { Authorization: `Bearer ${token}` };
    const stamp = Date.now();
    const name = `form-${stamp}`;
    const policy = (await (await page.request.get('/api/manage/connection-policy', { headers: manage })).json()).policy;
    const caps = (await (await page.request.get('/api/manage/automations/capabilities', { headers: manage })).json()).capabilities;
    let automationId = '';
    let connectionId = '';

    try {
      expect((await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: true } })).ok()).toBeTruthy();
      expect((await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: true } })).ok()).toBeTruthy();
      await signIn(page);
      await page.goto('/connections');
      await page.getByRole('button', { name: 'New connection' }).click();
      const form = page.getByRole('form', { name: 'New connection' });
      await form.getByRole('radio', { name: 'Incoming address' }).check();
      await form.getByLabel('Name').fill(name);
      // Nothing to paste: CoDNA makes its address.
      await expect(form.getByLabel('Address', { exact: true })).toHaveCount(0);
      await expect(form).toContainText('CoDNA makes its address');
      await form.getByLabel('What it is for').fill('Sign-ups from the website');
      await form.getByRole('button', { name: 'Make it' }).click();

      const card = page.locator('section', { hasText: 'Yours' }).locator('li.list-row').filter({ hasText: name });
      await expect(card).toContainText('Incoming address');
      await expect(card).toContainText('Its address, shown only to you');
      await expect(card).toContainText(`from: '${name}'`);
      const address = (await card.locator('code', { hasText: '/in/' }).textContent())!.trim();
      expect(address).toMatch(/\/in\/[A-Za-z0-9_-]{43}$/);
      connectionId = (await card.getAttribute('id'))!.replace('connection-', '');
      const path = new URL(address).pathname;

      // An app sends; its retry is recognised, and starts nothing more.
      const sent = await page.request.post(path, { data: { company: 'Acme', plan: 'team' }, headers: { 'Webhook-Id': `msg-${stamp}` } });
      expect(sent.status()).toBe(202);
      const again = await page.request.post(path, { data: { company: 'Acme', plan: 'team' }, headers: { 'Webhook-Id': `msg-${stamp}` } });
      expect(again.status()).toBe(200);

      await card.getByRole('button', { name: 'What arrived' }).click();
      await expect(card.locator('.arrived li')).toHaveCount(1);
      await expect(card.locator('.arrived')).toContainText('taken · 0 runs');
      await expect(card.locator('.arrived pre')).toContainText('"company": "Acme"');

      // An automation listens to it, and is tried on the request that came.
      await page.goto('/automations/new');
      await page.getByLabel('Name').fill(`file ${name}`);
      await page.getByLabel('Kind').selectOption('incoming');
      await page.getByLabel('Listens to').selectOption(name);
      await page.getByLabel('Enabled').check();
      await page.getByRole('button', { name: 'Register' }).click();
      await expect(page).toHaveURL(/\/automations\/[0-9a-f-]+$/);
      automationId = page.url().split('/').pop()!;
      await expect(page.getByText(`when ${name} is sent a request`)).toBeVisible();
      await page.getByRole('button', { name: 'Try it on the latest request' }).click();
      await expect(page.getByText(/Tried on the latest request: 1 action it would do/)).toBeVisible();
      await expect(page.getByText(`event.request:`)).toBeVisible();

      // Sent for real, it runs, as its owner, and the run keeps what was sent.
      expect((await page.request.post(path, { data: { company: 'Beta', plan: 'solo' } })).status()).toBe(202);
      await expect(async () => {
        const runs = (await (await page.request.get(`/api/automations/${automationId}/runs`)).json()).runs as { status: string }[];
        expect(runs.map((r) => r.status)).toEqual(['ok']);
      }).toPass({ timeout: 10_000 });
      await page.reload();
      await page.getByRole('button', { name: 'Details' }).first().click();
      await expect(page.getByText('What it was given')).toBeVisible();

      assertClean();
    } finally {
      if (automationId) await page.request.delete(`/api/automations/${automationId}`);
      if (connectionId) await page.request.delete(`/api/connections/${connectionId}`);
      await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: policy.members } });
      await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: caps.connections } });
    }
  });

  test("one that checks GitHub's signature refuses what GitHub did not sign, and says why", async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const manage = { Authorization: `Bearer ${process.env.CODNA_E2E_TOKEN}` };
    const name = `github-${Date.now()}`;
    const policy = (await (await page.request.get('/api/manage/connection-policy', { headers: manage })).json()).policy;
    const caps = (await (await page.request.get('/api/manage/automations/capabilities', { headers: manage })).json()).capabilities;
    let connectionId = '';
    try {
      expect((await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: true } })).ok()).toBeTruthy();
      expect((await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: true } })).ok()).toBeTruthy();
      await signIn(page);
      await page.goto('/connections');
      await page.getByRole('button', { name: 'New connection' }).click();
      const form = page.getByRole('form', { name: 'New connection' });
      await form.getByRole('radio', { name: 'Incoming address' }).check();
      await form.getByLabel('Name').fill(name);
      // Checking a signature is an advanced choice.
      await expect(form.getByLabel('Check who sent it')).toBeHidden();
      await form.locator('summary', { hasText: 'Advanced' }).click();
      await form.getByLabel('Check who sent it').selectOption('github');
      await form.getByLabel('Its signing secret').fill('e2e-github-secret');
      await form.getByRole('button', { name: 'Make it' }).click();

      const card = page.locator('section', { hasText: 'Yours' }).locator('li.list-row').filter({ hasText: name });
      await expect(card).toContainText("Checks GitHub's signature");
      await expect(page.locator('main')).not.toContainText('e2e-github-secret');
      connectionId = (await card.getAttribute('id'))!.replace('connection-', '');
      const path = new URL((await card.locator('code', { hasText: '/in/' }).textContent())!.trim()).pathname;

      const body = JSON.stringify({ action: 'published', release: { tag_name: 'v1.2.0' } });
      const signature = 'sha256=' + createHmac('sha256', 'e2e-github-secret').update(body).digest('hex');
      const json = { 'Content-Type': 'application/json' };
      expect((await page.request.post(path, { data: body, headers: json })).status()).toBe(401);
      expect((await page.request.post(path, { data: body, headers: { ...json, 'X-Hub-Signature-256': signature } })).status()).toBe(202);

      await card.getByRole('button', { name: 'What arrived' }).click();
      await expect(card.locator('.arrived li')).toHaveCount(2);
      await expect(card.locator('.arrived')).toContainText('refused (401): no X-Hub-Signature-256 header');
      await expect(card.locator('.arrived pre')).toContainText('"tag_name": "v1.2.0"');
      assertClean();
    } finally {
      if (connectionId) await page.request.delete(`/api/connections/${connectionId}`);
      await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: policy.members } });
      await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: caps.connections } });
    }
  });
});
