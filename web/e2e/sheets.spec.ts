import { expect, test } from './fixtures/test';
import { signIn } from './helpers';

/* A sheet (docs/adr/0044): a data page's datasets of rows are drawn as grids
 * that sort and filter, side by side under tabs, and the JSON is there for
 * whoever wants it. */

test('a data page of rows is drawn as grids that sort, filter and share tabs', async ({ page }) => {
  await signIn(page);
  const regions = [
    { region: 'Tbilisi', sales: 1200 },
    { region: 'Batumi', sales: 640, note: '<img src=x onerror="document.title=\'pwned\'">' },
    { region: 'Kutaisi', sales: 90 },
  ];
  const res = await page.request.post('/api/dashboards', {
    data: {
      document: `output:e2e/sheets/q3-${Date.now()}`, title: 'Q3 figures', description: 'Sales by region for Q3.',
      data: { regions, months: [{ month: 'July', total: 600 }], settings: { currency: 'GEL' } },
    },
  });
  expect(res.status(), await res.text()).toBe(201);
  const { document } = (await res.json()) as { document: { address: string } };
  await page.goto(`/d/${document.address}`);

  const tabs = page.getByRole('tab');
  await expect(tabs).toHaveText(['regions', 'months']);
  const grid = page.getByRole('tabpanel', { name: 'regions' });
  const firstColumn = grid.locator('tbody tr td:first-child');
  await expect(firstColumn).toHaveText(['Tbilisi', 'Batumi', 'Kutaisi']);
  await expect(grid.locator('tbody')).toContainText('<img src=x');
  expect(await page.title()).not.toBe('pwned');

  // Sorting: up, then down; numbers as numbers.
  await grid.getByRole('button', { name: 'sales' }).click();
  await expect(firstColumn).toHaveText(['Kutaisi', 'Batumi', 'Tbilisi']);
  await grid.getByRole('button', { name: 'sales' }).click();
  await expect(firstColumn).toHaveText(['Tbilisi', 'Batumi', 'Kutaisi']);

  await grid.getByRole('searchbox').fill('bat');
  await expect(firstColumn).toHaveText(['Batumi']);
  await expect(grid.locator('.sheet-size')).toHaveText('1 of 3 rows · 3 columns');

  // Reading a cell does not start editing the page.
  await firstColumn.first().click();
  await expect(page.locator('.cm-editor')).toHaveCount(0);

  await tabs.nth(1).click();
  await expect(page.getByRole('tabpanel', { name: 'months' }).locator('tbody td')).toHaveText(['July', '600']);
  await expect(grid).toBeHidden();

  // The JSON, and a dataset that is not rows stays JSON.
  const months = page.getByRole('tabpanel', { name: 'months' });
  await months.getByRole('button', { name: 'JSON' }).click();
  await expect(months.locator('pre.sheet-json')).toContainText('"month":"July"');
  await expect(page.locator('.code pre').filter({ hasText: 'currency' })).toBeVisible();
});
