import { expect, test } from './fixtures/test';

// Sign-in through the identity provider, against the dev Dex
// (`docker compose --profile dev up -d`) and a CoDNA started with
// CODNA_OIDC_WEB_CLIENT_ID=codna-web. Dex accepts only
// http://localhost:8080/auth/callback for that client, and cookies are per
// host, so this runs against localhost rather than 127.0.0.1:
//
//   CODNA_SSO_E2E=1 CODNA_URL=http://localhost:8080 npx playwright test sso
test.skip(!process.env.CODNA_SSO_E2E, 'set CODNA_SSO_E2E=1 with the dev Dex running');

// deploy/dev/dex.yaml
const DEX_USER = { email: 'admin@codna.local', password: 'codna-dev-password' };

test('Continue with sign-in signs in through Dex', async ({ page }) => {
  await page.goto('/login');
  await page.getByRole('link', { name: /^Continue with .*sign-in$/ }).click();

  // Dex's own password form, on Dex's origin.
  await expect(page).toHaveURL(/localhost:5556/);
  await page.locator('input[name="login"]').fill(DEX_USER.email);
  await page.locator('input[name="password"]').fill(DEX_USER.password);
  await page.locator('button[type="submit"]').click();

  await expect(page.locator('aside button.account')).toBeVisible();
  const me = await page.request.get('/api/auth/me');
  expect(me.status()).toBe(200);
  expect((await me.json()).user.email).toBe(DEX_USER.email);
});

test('a sign-in that came back without a session explains why', async ({ page }) => {
  await page.goto('/login?sso_error=no_account');
  await expect(page.getByRole('alert')).toContainText('no account here');
  await expect(page.getByRole('link', { name: /^Continue with .*sign-in$/ })).toBeVisible();
});
