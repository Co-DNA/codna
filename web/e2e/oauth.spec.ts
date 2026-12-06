import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

/** Signing a connection in (adr/0032): management registers an app, a person
 *  makes an API connection that signs in through it, goes to the provider and
 *  comes back signed in as their account. The provider is one this spec runs:
 *  it hands back a code for whatever state it was sent, and that code's tokens
 *  when CoDNA asks for them.
 *
 *  The callback goes to CODNA_PUBLIC_URL, where the person's session cookie
 *  must reach it: run with CODNA_URL set to the same origin. */
test.describe('Signing a connection in', () => {
  let provider: Server;
  let issuer = '';
  const asked: { scope: string; challenge: string }[] = [];

  test.beforeAll(async () => {
    provider = createServer((req, res) => {
      const url = new URL(req.url ?? '/', 'http://provider.test');
      if (url.pathname === '/authorize') {
        asked.push({ scope: url.searchParams.get('scope') ?? '', challenge: url.searchParams.get('code_challenge') ?? '' });
        const back = new URL(url.searchParams.get('redirect_uri') ?? '');
        back.searchParams.set('code', 'e2e-code');
        back.searchParams.set('state', url.searchParams.get('state') ?? '');
        res.writeHead(302, { Location: back.toString() }).end();
        return;
      }
      if (url.pathname === '/token') {
        const claims = Buffer.from(JSON.stringify({ email: 'nino@acme.test' })).toString('base64url');
        res.writeHead(200, { 'Content-Type': 'application/json' }).end(JSON.stringify({
          access_token: 'e2e-access', refresh_token: 'e2e-refresh', expires_in: 3600, id_token: `h.${claims}.s`,
        }));
        return;
      }
      res.writeHead(404).end();
    });
    await new Promise<void>((done) => provider.listen(0, '127.0.0.1', done));
    issuer = `http://127.0.0.1:${(provider.address() as AddressInfo).port}`;
  });
  test.afterAll(() => provider?.close());

  test('a person signs a connection in through an app management registered', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const token = process.env.CODNA_E2E_TOKEN;
    expect(token, 'CODNA_E2E_TOKEN must hold a management token (see `make e2e`)').toBeTruthy();
    const manage = { Authorization: `Bearer ${token}` };
    const stamp = Date.now();
    const app = `sheets-${stamp}`;
    const name = `sheet-${stamp}`;
    const policy = (await (await page.request.get('/api/manage/connection-policy', { headers: manage })).json()).policy;

    try {
      await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: true, hosts: [] } });
      const made = await page.request.post('/api/manage/oauth-apps', {
        headers: manage,
        data: {
          name: app, provider: 'oauth2', client_id: 'e2e-client', secret: 'e2e-client-secret',
          authorize_url: `${issuer}/authorize`, token_url: `${issuer}/token`, scopes: ['sheets.readonly', 'sheets'],
        },
      });
      expect(made.status(), await made.text()).toBe(201);
      expect(await made.text()).not.toContain('e2e-client-secret');

      await signIn(page);
      await page.goto('/connections');
      await page.getByRole('button', { name: 'New connection' }).click();
      const form = page.getByRole('form', { name: 'New connection' });
      await form.getByRole('radio', { name: 'An API' }).check();
      await form.getByLabel('Name').fill(name);
      // A name that never resolves: nothing is read in this spec.
      await form.getByLabel('Address', { exact: true }).fill('https://sheets.example.invalid/v4');
      await form.getByLabel('How it gets its token').selectOption(app);
      // Signing in, there is no header to paste.
      await expect(form.getByLabel(/^Token\b/)).toHaveCount(0);
      // It asks for the app's first scope unless told otherwise, under Advanced.
      await form.locator('summary', { hasText: 'Advanced' }).click();
      await expect(form.getByRole('checkbox', { name: 'sheets.readonly' })).toBeChecked();
      await expect(form.getByRole('checkbox', { name: 'sheets', exact: true })).not.toBeChecked();
      await form.getByRole('button', { name: `Sign in with ${app}` }).click();

      // To the provider and back, signed in as the account it vouched for.
      await expect(page).toHaveURL(/\/connections$/);
      await expect(page.getByText(`${name} is signed in`)).toHaveCount(1);
      const card = page.locator('section', { hasText: 'Yours' }).locator('li.list-row').filter({ hasText: name });
      await expect(card).toContainText('as nino@acme.test');
      await expect(card).toContainText('sheets.readonly');
      expect(asked.at(-1)?.scope).toBe('sheets.readonly');
      expect(asked.at(-1)?.challenge).toMatch(/^[A-Za-z0-9_-]{43}$/);

      // Removing the app it signed in through stops it, and says so.
      expect((await page.request.delete(`/api/manage/oauth-apps/${app}`, { headers: manage })).status()).toBe(204);
      await page.reload();
      await expect(card.locator('.status')).toHaveText('Needs sign-in');
      await card.locator('.list-row-main').click();
      await expect(card).toContainText('It stopped: the app it signed in through was removed');
    } finally {
      const left = await (await page.request.get('/api/connections')).json().catch(() => ({ own: [] }));
      for (const c of (left.own ?? []) as { id: string; name: string }[]) {
        if (c.name === name) await page.request.delete(`/api/connections/${c.id}`);
      }
      await page.request.delete(`/api/manage/oauth-apps/${app}`, { headers: manage });
      await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: policy.members, hosts: policy.hosts } });
    }
    assertClean();
  });
});
