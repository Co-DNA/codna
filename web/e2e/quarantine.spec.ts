import { expect, test } from './fixtures/test';
import { documentAction, failOnConsoleErrors, signIn } from './helpers';

test('a document shows its id to report it by, and its owner sees a quarantine and why', async ({ page }) => {
  const assertClean = failOnConsoleErrors(page);
  await signIn(page);
  const stamp = Date.now();
  const created = await page.request.post('/api/documents', {
    data: { space: 'wiki', path: 'e2e', title: `Held ${stamp}`, slug: `held-${stamp}`, content: '# Held\n' },
  });
  expect(created.ok()).toBeTruthy();
  const id = (await created.json()).document.id;

  await page.goto(`/d/wiki:e2e/held-${stamp}`);
  // The id is in Page info, from More.
  await documentAction(page, 'Page info');
  const info = page.getByRole('dialog', { name: 'Page info' });
  await expect(info.locator('dd code', { hasText: id })).toBeVisible();
  await info.getByRole('button', { name: 'Close' }).click();

  // Quarantined the way management does it: with a management token, by id,
  // never having read the document.
  const held = await page.request.post(`/api/manage/documents/${id}/quarantine`, {
    headers: { Authorization: `Bearer ${process.env.CODNA_E2E_TOKEN}` },
    data: { reason: 'it holds a password' },
  });
  expect(held.ok(), `quarantine: ${held.status()}`).toBeTruthy();

  await page.reload();
  await expect(page.getByRole('status').filter({ hasText: 'quarantined this document' })).toContainText('it holds a password');
  await expect(page.getByRole('button', { name: 'Share', exact: true })).toHaveCount(0);

  await page.goto('/inbox');
  await expect(page.getByText(`quarantined Held ${stamp}`)).toBeVisible();
  assertClean();
});
