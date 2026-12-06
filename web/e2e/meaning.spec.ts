import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

// Search by meaning (adr/0064): what the model finds needs a key and an
// instance switched on, so the answer is given here, and the pages are
// checked for how they show it. Finding by meaning itself is the Go tests'.

test.describe('Search by meaning', () => {
  test('a page found by its meaning says so, and shows the passage as plain text', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const asked: string[] = [];
    await page.route('**/api/search?**', async (route) => {
      const url = new URL(route.request().url());
      asked.push(url.search);
      // The search box that looks as someone types asks by words alone.
      if (url.searchParams.get('words') === 'true') return route.fulfill({ json: { hits: [], found: 0, page: 1, took_ms: 1, facets: { spaces: [], tags: [] } } });
      await route.fulfill({
        json: {
          hits: [
            { id: 'w1', address: 'wiki:billing/refunds', title: 'Refunds', space: 'wiki', tags: [], snippet: 'How <mark>refunds</mark> work.', score: 1 },
            {
              id: 'm1', address: 'wiki:billing/pro-rata', title: 'Pro rata reimbursement', space: 'wiki', tags: [], score: 0, by_meaning: true,
              snippet: 'Annual plans > Paid back for the unused months, see <b>the table</b> & ask.',
            },
          ],
          found: 2, page: 1, took_ms: 3, facets: { spaces: [], tags: [] },
        },
      });
    });
    await signIn(page);
    await page.goto('/search?q=refunds');

    const byWords = page.getByRole('link', { name: /Refunds/ }).first();
    await expect(byWords).toBeVisible();
    await expect(byWords.locator('mark')).toHaveText('refunds');
    await expect(byWords.getByText('by meaning')).toHaveCount(0);

    // Found by meaning: labelled, and the passage is the page's own text,
    // shown as it is and never as markup.
    const byMeaning = page.getByRole('link', { name: /Pro rata reimbursement/ });
    await expect(byMeaning.getByText('by meaning')).toBeVisible();
    await expect(byMeaning.getByText('Annual plans > Paid back for the unused months, see <b>the table</b> & ask.')).toBeVisible();
    await expect(byMeaning.locator('b')).toHaveCount(0);

    // The page's own search asked both ways: it did not ask for words alone.
    expect(asked.some((q) => q.includes('q=refunds') && !q.includes('words=true'))).toBe(true);
    assertClean();
  });
});
