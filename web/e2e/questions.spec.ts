import type { Browser, Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, OWNER, failOnConsoleErrors, signIn, signInAs } from './helpers';

/** The owner asks Dana a question over the API an AI tool's question comes
 *  through (adr/0045), and Dana is signed in, in a context of her own. */
async function askDana(page: Page, browser: Browser, extra: Record<string, unknown> = {}) {
  const stamp = Date.now();
  await signIn(page);
  const put = await page.request.post('/api/questions', {
    data: {
      to: [DANA.email],
      text: `A customer was charged twice (${stamp}). Send this reply?`,
      draft: 'Dear customer, we are sorry for the double charge.',
      answers: [
        { label: 'Send it', changes: true },
        { label: "Don't send", comment: true },
      ],
      data: { ticket: stamp },
      ...extra,
    },
  });
  expect(put.ok(), await put.text()).toBeTruthy();
  const question = (await put.json()).question as { id: string; text: string };
  const ctx = await browser.newContext();
  const dana = await ctx.newPage();
  await signInAs(dana, DANA);
  return { question, stamp, dana, close: () => ctx.close() };
}

test.describe('Questions', () => {
  test('are answered once, from their page, with the draft as the person corrected it', async ({ page, browser }) => {
    const { question, stamp, dana, close } = await askDana(page, browser);
    const assertClean = failOnConsoleErrors(dana);

    // It waits in Dana's inbox, as a row that opens the question.
    await dana.goto('/inbox');
    const row = dana.locator('li.question-row').filter({ hasText: String(stamp) });
    await expect(row).toContainText('asked you:');
    await row.getByRole('link', { name: new RegExp(String(stamp)) }).click();
    await expect(dana).toHaveURL(new RegExp(`/questions/${question.id}$`));
    await expect(dana.getByRole('heading', { level: 1 })).toHaveText(/^A question from /);
    await expect(dana.getByLabel('What is being decided')).toContainText(String(stamp));

    // An answer that needs a comment cannot go without one.
    const send = dana.getByRole('button', { name: 'Send answer' });
    await expect(send).toBeDisabled();
    await dana.getByRole('radio', { name: /Don't send/ }).check();
    await expect(send).toBeDisabled();
    await expect(dana.getByText('“Don\'t send” needs a comment: say why.')).toBeVisible();

    // Dana corrects the draft and sends it.
    await dana.getByLabel('The draft').fill('Dear customer, we are very sorry, and have refunded you.');
    await dana.getByRole('radio', { name: /Send it/ }).check();
    await expect(dana.getByText('with your changes')).toBeVisible();
    await send.click();
    await expect(dana.getByRole('status').filter({ hasText: 'You answered “Send it”' })).toBeVisible();
    await expect(dana.getByRole('button', { name: 'Send answer' })).toHaveCount(0);
    await expect(dana.getByRole('heading', { name: 'The draft, as you corrected it' })).toBeVisible();

    // Back in the inbox, nothing waits for it.
    await dana.goto('/inbox');
    await expect(dana.locator('li.question-row').filter({ hasText: String(stamp) })).toHaveCount(0);
    assertClean();

    // The owner reads the answer, what changed, and what went back.
    await page.goto(`/questions/${question.id}`);
    await expect(page.getByRole('status').filter({ hasText: 'answered “Send it”' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'The draft, as they corrected it' })).toBeVisible();
    await page.getByText('What they changed').click();
    await expect(page.locator('.wdiff ins').first()).toContainText('very');
    await page.getByText('What goes back to whoever asked').click();
    const reply = page.locator('pre.reply');
    await expect(reply).toContainText('"answer": "Send it"');
    await expect(reply).toContainText(`"ticket": ${stamp}`);
    await expect(reply).toContainText('"changed": true');
    await close();
  });

  test('can be withdrawn by whoever asked, and then nobody answers them', async ({ page, browser }) => {
    const { question, stamp, dana, close } = await askDana(page, browser);

    // The owner sees it under "You asked", and withdraws it from its page.
    await page.goto('/inbox');
    const mine = page.locator('section[aria-labelledby="asked-h"] li.question-row').filter({ hasText: String(stamp) });
    await expect(mine).toContainText(`asked ${DANA.email}`);
    await page.goto(`/questions/${question.id}`);
    await expect(page.getByRole('status').filter({ hasText: `It waits for ${DANA.email} to answer it` })).toBeVisible();
    await page.getByRole('button', { name: 'Withdraw the question' }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Withdraw' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Admin withdrew it' })).toBeVisible();

    // Dana's page, open meanwhile or not, no longer offers an answer.
    await dana.goto(`/questions/${question.id}`);
    await expect(dana.getByRole('status').filter({ hasText: 'withdrew it' })).toBeVisible();
    await expect(dana.getByRole('button', { name: 'Send answer' })).toHaveCount(0);
    await close();
  });

  test('load nothing from another site: an image in the text is a link', async ({ page, browser }) => {
    // What a page the agent read could make it write into its question: an
    // image whose address carries what it read. Drawn as an image, opening
    // the question would fetch it, with no click.
    const stamp = Date.now();
    const { question, dana, close } = await askDana(page, browser, {
      text: `Approve the refund (${stamp})?\n\n![receipt](https://elsewhere.example/r.png?who=dana)\n\n<div style="background:url(https://elsewhere.example/bg)">Thanks.</div>\n`,
    });
    const assertClean = failOnConsoleErrors(dana);
    const asked: string[] = [];
    dana.on('request', (r) => {
      if (r.url().includes('elsewhere.example')) asked.push(r.url());
    });
    await dana.goto(`/questions/${question.id}`);
    const text = dana.getByRole('region', { name: 'What is being decided' });
    await expect(text.getByText(`Approve the refund (${stamp})?`)).toBeVisible();
    const link = text.locator('a.img-remote');
    await expect(link).toHaveText('receipt (elsewhere.example)');
    await expect(text.locator('img')).toHaveCount(0);
    await expect(text.locator('[style]')).toHaveCount(0);
    expect(asked).toEqual([]);
    assertClean();
    await close();
  });

  test('cannot be read by someone they were not put to', async ({ page, browser }) => {
    const { question, dana, close } = await askDana(page, browser, { to: [OWNER.email] });
    await dana.goto(`/questions/${question.id}`);
    await expect(dana.getByRole('alert')).toHaveText("This question doesn't exist, or it wasn't put to you.");
    await close();
  });
});
