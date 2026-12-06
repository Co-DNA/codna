import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, documentAction, failOnConsoleErrors, signIn, signInAs } from './helpers';

/** A wiki page's check (adr/0056): its owner marks it checked from the page's
 *  menu and the line under the title says so; a reader marks it outdated with
 *  a reason, and takes their mark off again; the owner's inbox says so. */

async function runbook(page: Page, stamp: number) {
  const res = await page.request.post('/api/documents', {
    data: {
      space: 'wiki', path: `e2e/checks-${stamp}`, slug: 'runbook', title: `Deploy runbook ${stamp}`,
      content: `# Deploy runbook ${stamp}\n\nRun deploy.sh on app01.\n`,
    },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  const doc = (await res.json()).document as { id: string; address: string };
  const shared = await page.request.post('/api/share', {
    data: { documents: [doc.address], recipient: DANA.email, permission: 'read' },
  });
  expect(shared.ok(), await shared.text()).toBeTruthy();
  return doc;
}

test.describe('Checks', () => {
  test('the owner checks a page; a reader marks it outdated, then takes the mark off', async ({ page, browser }) => {
    const stamp = Date.now();
    await signIn(page);
    const doc = await runbook(page, stamp);
    const assertOwner = failOnConsoleErrors(page);
    await page.goto(`/d/${doc.address}`);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Deploy runbook ${stamp}`);

    // Unchecked: nothing under the title.
    await expect(page.getByRole('note', { name: 'Check' })).toHaveCount(0);

    await documentAction(page, 'Mark checked…');
    const dialog = page.getByRole('dialog', { name: /Mark “Deploy runbook .*” checked/ });
    await expect(dialog).toBeVisible();
    await dialog.getByRole('radio', { name: '30 days' }).check();
    await dialog.getByRole('button', { name: 'Mark checked' }).click();
    await expect(dialog).toBeHidden();
    const line = page.getByRole('note', { name: 'Check' });
    await expect(line).toContainText('Checked by');
    await expect(line).toContainText('until');

    // Dana, a reader, marks it outdated.
    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    const assertDana = failOnConsoleErrors(dana);
    await dana.goto(`/d/${doc.address}`);
    await expect(dana.getByRole('note', { name: 'Check' })).toContainText('Checked by');
    await documentAction(dana, 'Mark outdated…');
    const why = dana.getByRole('dialog', { name: /outdated/ });
    await why.getByLabel('What is wrong').fill('Deploys go to codna03 since 20 November.');
    await why.getByRole('button', { name: 'Mark outdated' }).click();
    const danaLine = dana.getByRole('note', { name: 'Check' });
    await expect(danaLine).toContainText('Marked outdated by');
    await expect(danaLine).toContainText('codna03');

    // Her marks list, newest first.
    await danaLine.getByRole('button', { name: 'Marks' }).click();
    const marks = dana.getByRole('list', { name: 'Marks, newest first' });
    await expect(marks.getByRole('listitem').first()).toContainText('marked it outdated');
    await expect(marks.getByRole('listitem').nth(1)).toContainText('checked it until');

    // The owner hears of it.
    await page.goto('/inbox');
    await expect(page.getByText(`marked Deploy runbook ${stamp} outdated: “Deploys go to codna03`)).toBeVisible();

    // Dana takes her own mark off: the page is checked again.
    await danaLine.getByRole('button', { name: 'Take the mark off' }).click();
    await expect(danaLine).toContainText('Checked by');

    assertOwner();
    assertDana();
    await ctx.close();
  });
});

/** A check until a date says that date to the person who picked it, wherever
 *  they are, and to a reader elsewhere: Tbilisi is +04:00, and a check until
 *  a day there used to read as the next day. */
test.describe('A check until a date, made in Tbilisi', () => {
  test.use({ timezoneId: 'Asia/Tbilisi' });

  test('says the day picked, here and in Tokyo', async ({ page, browser }) => {
    const stamp = Date.now();
    await signIn(page);
    const doc = await runbook(page, stamp);
    const assertOwner = failOnConsoleErrors(page);
    await page.goto(`/d/${doc.address}`);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Deploy runbook ${stamp}`);

    // A day two months ahead, as a person in Tbilisi counts days, and how
    // this browser writes it.
    const { picked, written } = await page.evaluate(() => {
      const d = new Date();
      d.setDate(d.getDate() + 60);
      const pad = (n: number) => String(n).padStart(2, '0');
      const picked = `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
      const written = new Date(`${picked}T12:00:00Z`).toLocaleDateString(undefined, {
        day: 'numeric', month: 'short', year: 'numeric', timeZone: 'UTC',
      });
      return { picked, written };
    });

    await documentAction(page, 'Mark checked…');
    const dialog = page.getByRole('dialog', { name: /Mark “Deploy runbook .*” checked/ });
    await dialog.getByRole('radio', { name: 'Until a date' }).check();
    await dialog.getByLabel('Until', { exact: true }).fill(picked);
    await dialog.getByRole('button', { name: 'Mark checked' }).click();
    await expect(dialog).toBeHidden();
    const line = page.getByRole('note', { name: 'Check' });
    await expect(line).toContainText(`until ${written}`);
    await page.reload();
    await expect(line).toContainText(`until ${written}`);

    // It runs to the end of that day in Tbilisi, and says so.
    const res = await page.request.get(`/api/documents/${doc.id}/check`);
    const check = (await res.json()).check as { until: string; until_zone: string };
    expect(check.until_zone).toBe('Asia/Tbilisi');
    expect(new Date(check.until).toISOString()).toBe(new Date(`${picked}T23:59:59+04:00`).toISOString());

    // Dana reads it in Tokyo, where the check runs out at 05:00 the next
    // morning: the day is still Tbilisi's, as it was picked.
    const ctx = await browser.newContext({ timezoneId: 'Asia/Tokyo' });
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    const assertDana = failOnConsoleErrors(dana);
    await dana.goto(`/d/${doc.address}`);
    await expect(dana.getByRole('note', { name: 'Check' })).toContainText(`until ${written}`);

    assertOwner();
    assertDana();
    await ctx.close();
  });
});
