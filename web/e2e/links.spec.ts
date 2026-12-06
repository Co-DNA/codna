import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

test.describe('Suggested links', () => {
  test('a proposed link is accepted from the inbox and lands in the document', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    const stamp = Date.now();
    const make = async (slug: string, title: string) => {
      const res = await page.request.post('/api/documents', {
        data: { space: 'wiki', path: 'e2e', slug: `${slug}-${stamp}`, title, content: `# ${title}\n` },
      });
      expect(res.ok()).toBeTruthy();
      return (await res.json()).document;
    };
    const source = await make('deploy', `Deploy ${stamp}`);
    const target = await make('rollback', `Rollback ${stamp}`);

    // Proposed the way an agent would, then decided the way a person would.
    const proposed = await page.request.post(`/api/documents/${source.id}/link-suggestions`, {
      data: { target: target.id, rationale: 'a failed deploy is the usual reason to roll back' },
    });
    expect(proposed.ok()).toBeTruthy();

    await page.goto('/inbox');
    const card = page.locator('li.proposal').filter({ hasText: `Rollback ${stamp}` });
    await expect(card).toBeVisible();
    await expect(card.getByText('a failed deploy is the usual reason to roll back')).toBeVisible();

    await card.getByRole('button', { name: 'Add the link' }).click();
    await expect(card).toHaveCount(0);

    // The link is now ordinary text in the document, which is the point: the
    // body stays the truth about what links to what.
    await page.goto(`/d/wiki:e2e/deploy-${stamp}`);
    await expect(page.locator('.prose h2', { hasText: 'Related' })).toBeVisible();
    const link = page.locator('.prose a', { hasText: `Rollback ${stamp}` });
    await expect(link).toHaveAttribute('href', `/d/wiki:e2e/rollback-${stamp}`);
    assertClean();
  });
});
