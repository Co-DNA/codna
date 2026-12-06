import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

/** A script writes its report page itself (adr/0026): tried, it says what it
 *  would write; run, the page is there, its history naming the automation. */
test('a script writes a page in output, and its history names it', async ({ page }) => {
  const assertClean = failOnConsoleErrors(page);
  await signIn(page);
  const stamp = Date.now();
  const into = `output:e2e/report-${stamp}`;
  const made = await page.request.post('/api/automations', {
    data: {
      name: `Writes ${stamp}`, kind: 'schedule', enabled: false, schedule: '0 9 * * *', timezone: 'Asia/Tbilisi',
      script: `export default function ({ actions }) {
  actions.write({ into: '${into}', title: 'Report ${stamp}', content: '# Report\\n\\nClicks: 150\\n' })
}`,
    },
  });
  expect(made.ok(), await made.text()).toBeTruthy();
  const auto = (await made.json()).automation as { id: string };

  try {
    await page.goto(`/automations/${auto.id}`);
    await page.getByRole('button', { name: 'Try a tick' }).click();
    await expect(page.locator('.try .outcomes')).toContainText(`would do write ${into} “Report ${stamp}”`);

    const ran = await page.request.post(`/api/automations/${auto.id}/run`, { data: {} });
    expect(ran.ok(), await ran.text()).toBeTruthy();
    await page.goto(`/d/${into}`);
    await expect(page.getByRole('heading', { level: 1, name: `Report ${stamp}` })).toBeVisible();
    await expect(page.locator('.prose')).toContainText('Clicks: 150');
    const found = await page.request.get(`/api/documents/by-address?address=${encodeURIComponent(into)}`);
    expect(found.ok(), await found.text()).toBeTruthy();
    const id = (await found.json()).document.id;
    const history = await (await page.request.get(`/api/documents/${id}/history`)).json();
    expect(history.revisions[0].change_summary).toBe(`Written by the automation “Writes ${stamp}”`);
  } finally {
    await page.request.delete(`/api/automations/${auto.id}`);
  }
  assertClean();
});
