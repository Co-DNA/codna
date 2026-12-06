import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

/** Comments beside a page (adr/0048): a reader comments on a passage they
 *  select, the owner sees it marked in the text and beside it live, answers
 *  and resolves it; in the editor the mark follows the text as it is typed. */

async function runbook(page: Page, stamp: number) {
  const res = await page.request.post('/api/documents', {
    data: {
      space: 'wiki', path: `e2e/comments-${stamp}`, slug: 'runbook', title: `Runbook ${stamp}`,
      content: `# Runbook ${stamp}\n\nThe cut-over happens **after** the DNS change.\n\nCheck the DNS change twice.\n`,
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

/** Selects text in the first paragraph, from one phrase to the end of another. */
async function select(page: Page, from: string, to: string) {
  await page.evaluate(({ from, to }) => {
    const p = document.querySelector('.prose p')!;
    const walk = document.createTreeWalker(p, NodeFilter.SHOW_TEXT);
    const nodes: Text[] = [];
    for (let n = walk.nextNode(); n; n = walk.nextNode()) nodes.push(n as Text);
    const start = nodes.find((n) => n.data.includes(from))!;
    const end = nodes.find((n) => n.data.includes(to))!;
    const r = document.createRange();
    r.setStart(start, start.data.indexOf(from));
    r.setEnd(end, end.data.indexOf(to) + to.length);
    getSelection()!.removeAllRanges();
    getSelection()!.addRange(r);
    p.dispatchEvent(new MouseEvent('mouseup', { bubbles: true }));
  }, { from, to });
}

test.describe('Comments', () => {
  test.use({ viewport: { width: 1440, height: 900 } });

  test('a reader comments on a passage; the owner sees it live, replies and resolves it', async ({ page, browser }) => {
    const stamp = Date.now();
    await signIn(page);
    const doc = await runbook(page, stamp);
    const assertOwner = failOnConsoleErrors(page);
    await page.goto(`/d/${doc.address}`);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(`Runbook ${stamp}`);

    const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    const assertDana = failOnConsoleErrors(dana);
    await dana.goto(`/d/${doc.address}`);
    await expect(dana.locator('.prose p').first()).toContainText('The cut-over happens');

    // Dana selects across the bold word and comments. Comment is offered
    // once the page's comments have loaded, so the selection is made again
    // until it is.
    const offer = dana.getByRole('button', { name: 'Comment', exact: true });
    await expect(async () => {
      await select(dana, 'happens', 'DNS change');
      await expect(offer).toBeVisible({ timeout: 1000 });
    }).toPass();
    await offer.click();
    const panel = dana.locator('#comments-panel');
    await expect(panel.locator('.draft .quote')).toHaveText('happens after the DNS change');
    await panel.getByLabel('New comment').fill('Is it not before?');
    await panel.getByRole('button', { name: 'Comment', exact: true }).click();
    await expect(dana.locator('.prose mark.comment-mark')).toHaveText(['happens ', 'after', ' the DNS change']);

    // The owner, reading the page, hears of it: the count, and the mark.
    const comments = page.getByRole('button', { name: 'Comments, 1 open' });
    await expect(comments).toBeVisible();
    await expect(page.locator('.prose mark.comment-mark').first()).toBeVisible();
    // Clicking the mark opens the thread rather than the editor.
    await page.locator('.prose mark.comment-mark').first().click();
    const mine = page.locator('#comments-panel');
    await expect(mine.getByText('Is it not before?')).toBeVisible();
    await expect(page.locator('.cm-editor')).toHaveCount(0);

    await mine.getByLabel('Reply').fill('Fixed, thank you.');
    await mine.getByRole('button', { name: 'Reply and resolve' }).click();
    await expect(mine.getByText('Every thread is resolved.')).toBeVisible();
    await expect(page.locator('.prose mark.comment-mark')).toHaveCount(0);
    // Read again from the start, only the open threads are loaded, and the
    // resolved one is still offered rather than "No comments yet".
    await page.reload();
    await page.getByRole('button', { name: /^Comments/ }).click();
    await expect(mine.getByText('Every thread is resolved.')).toBeVisible();
    await mine.getByRole('button', { name: 'Show 1 resolved' }).click();
    await expect(mine.getByText('Fixed, thank you.')).toBeVisible();

    // Dana is told in her inbox, with a link that opens the page at it.
    await dana.goto('/inbox');
    await expect(dana.getByText(/replied to your comment on Runbook/).first()).toBeVisible();
    assertOwner();
    assertDana();
    await ctx.close();
  });

  test('in the editor, a mark follows the text, and a comment on new text saves first', async ({ page }) => {
    const stamp = Date.now();
    await signIn(page);
    const doc = await runbook(page, stamp);
    const opened = await page.request.post(`/api/documents/${doc.id}/comments`, {
      data: { quote: 'Check the DNS change twice.', body: 'Who checks?' },
    });
    expect(opened.ok(), await opened.text()).toBeTruthy();
    const assertClean = failOnConsoleErrors(page);
    await page.goto(`/d/${doc.address}`);
    await page.getByRole('button', { name: 'Edit' }).click();
    const mark = page.locator('.cm-editor .cm-comment-mark');
    await expect(mark).toHaveText('Check the DNS change twice.');

    // Typing above it moves it; writing after it leaves it; changing it
    // takes it off, and says so.
    await page.locator('.cm-content').getByText('The cut-over happens').click();
    await page.keyboard.press('Home');
    await page.keyboard.type('Plan: ');
    await expect(mark).toHaveText('Check the DNS change twice.');
    await mark.click();
    await page.keyboard.press('End');
    await page.keyboard.type(' Then again.');
    await expect(mark).toHaveText('Check the DNS change twice.');
    await mark.getByText('twice').dblclick();
    await page.keyboard.type('once');
    await expect(mark).toHaveCount(0);
    await expect(page.locator('#comments-panel').getByText('Not in your text now')).toBeVisible();

    // A comment on text not saved yet saves the page first.
    // "again." -- the full stop is a word of its own to the editor. The
    // selection is made again until Comment is offered for it.
    const offer = page.getByRole('button', { name: 'Comment', exact: true });
    await expect(async () => {
      await page.keyboard.press('End');
      await page.keyboard.press('Shift+Alt+ArrowLeft');
      await page.keyboard.press('Shift+Alt+ArrowLeft');
      await expect(offer).toBeVisible({ timeout: 1000 });
    }).toPass();
    await offer.click();
    const panel = page.locator('#comments-panel');
    await panel.getByLabel('New comment').fill('Why again?');
    await panel.getByRole('button', { name: 'Comment', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    // The new thread, not the detached one already in the panel.
    await expect(panel.locator('.thread .quote', { hasText: 'again' })).toBeVisible();
    const list = await (await page.request.get(`/api/documents/${doc.id}/comments`)).json();
    expect(list.threads.some((t: { quote: string }) => t.quote?.includes('again'))).toBeTruthy();
    // The comments panel was opened by the comment itself.
    await expect(page.locator('#comments-panel')).toBeVisible();
    assertClean();
  });
});
