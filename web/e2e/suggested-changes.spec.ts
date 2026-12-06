import type { Browser, Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

/** The owner writes a page and lets Dana read it; Dana, who cannot edit it,
 *  suggests changes to it over the API an agent's tools share (adr/0024). */
async function pageDanaReads(page: Page, browser: Browser) {
  const stamp = Date.now();
  await signIn(page);
  const created = await page.request.post('/api/documents', {
    data: {
      space: 'wiki', path: `e2e/suggest-${stamp}`, slug: 'runbook', title: `Runbook ${stamp}`,
      content: '# Runbook\n\nStep one.\n\nStep two.\n',
    },
  });
  expect(created.ok(), await created.text()).toBeTruthy();
  const doc = (await created.json()).document as { id: string; address: string; title: string };
  const shared = await page.request.post('/api/share', {
    data: { documents: [doc.address], recipient: DANA.email, permission: 'read' },
  });
  expect(shared.ok(), await shared.text()).toBeTruthy();

  const ctx = await browser.newContext();
  const dana = await ctx.newPage();
  await signInAs(dana, DANA);
  const suggest = async (old: string, replacement: string, reason: string) => {
    const res = await dana.request.post(`/api/documents/${doc.id}/edit-suggestions`, {
      data: { edits: [{ op: 'replace', old, new: replacement }], reason },
    });
    expect(res.ok(), await res.text()).toBeTruthy();
  };
  return { doc, dana, suggest, close: () => ctx.close() };
}

/** The inbox's row for a change to the page, opened: a row is one line
 *  until its toggle shows the rest (the first waiting is open already). */
async function changeTo(page: Page, title: string) {
  const row = page.locator('li.review').filter({ hasText: title });
  await expect(row).toBeVisible();
  const toggle = row.getByRole('button', { name: 'Show the change' });
  if (await toggle.count()) await toggle.click();
  await expect(row.getByRole('button', { name: 'Hide the change' })).toBeVisible();
  return row;
}

test.describe('Suggested changes', () => {
  test('are accepted from the inbox in one step, with the diff to judge them by', async ({ page, browser }) => {
    const { doc, suggest, close } = await pageDanaReads(page, browser);
    const assertClean = failOnConsoleErrors(page);
    await suggest('Step one.', 'Step one, done carefully.', 'Step one is where people slip.');

    await page.goto('/inbox');
    const card = await changeTo(page, doc.title);
    await expect(card).toContainText("Dana's AI tool suggested an edit to");
    // The AI's reason in its own words, then the words it changes.
    await expect(card.locator('.ai-note')).toHaveText('Step one is where people slip.');
    await expect(card.locator('.wdiff del')).toHaveCount(0);
    await expect(card.locator('.wdiff ins')).toHaveText('added: , done carefully');
    // And the call that made it.
    await expect(card.locator('.toolcall')).toHaveText(
      `suggest_edit({ document: "${doc.address}", edits: [{ op: "replace", old: "Step one." }] })`,
    );

    await card.getByRole('button', { name: 'Accept' }).click();
    await expect(page.getByRole('status').filter({ hasText: 'is now v2' })).toBeVisible();
    await expect(card).toHaveCount(0);

    // One ordinary revision, whose history names who suggested it and why.
    const got = await page.request.get(`/api/documents/${doc.id}/history`);
    expect(got.ok(), await got.text()).toBeTruthy();
    const latest = ((await got.json()).revisions as { version: number; change_summary: string }[])[0];
    expect(latest.version).toBe(2);
    expect(latest.change_summary).toBe('Suggested by Dana: Step one is where people slip.');
    await page.goto(`/d/${doc.address}`);
    await expect(page.locator('.prose')).toContainText('Step one, done carefully.');
    assertClean();
    await close();
  });

  test('the page tells its editors as they arrive, and a rejection takes a reason', async ({ page, browser }) => {
    const { doc, dana, suggest, close } = await pageDanaReads(page, browser);
    const assertClean = failOnConsoleErrors(page);
    await page.goto(`/d/${doc.address}`);
    await expect(page.getByRole('heading', { level: 1, name: doc.title })).toBeVisible();

    // Suggested while the page is open: the pill in the top bar comes
    // without a reload.
    await suggest('Step two.', 'Step 2.', 'Digits read faster.');
    const pill = page.locator('.topbar').getByRole('button', { name: '1 suggested edit' });
    await expect(pill).toBeVisible({ timeout: 10_000 });

    await pill.click();
    const panel = page.locator('#suggestions-panel');
    const card = panel.locator('li').filter({ hasText: 'Digits read faster.' });
    await expect(card.locator('.wdiff del')).toHaveText('removed: two');
    await expect(card.locator('.wdiff ins')).toHaveText('added: 2');
    await expect(card).toContainText("Dana's AI tool suggested this edit");
    // On the page itself the card need not name the page.
    await expect(card.getByRole('link', { name: doc.title })).toHaveCount(0);

    await card.getByRole('button', { name: 'Reject…' }).click();
    await expect(card.getByLabel('Why reject it')).toBeFocused();
    await card.getByLabel('Why reject it').fill('We spell numbers out.');
    await card.getByRole('button', { name: 'Reject', exact: true }).click();
    await expect(page.getByRole('status').filter({ hasText: 'Rejected; Dana is told' })).toBeVisible();
    await expect(panel).toHaveCount(0);
    await expect(pill).toHaveCount(0);

    // Dana reads why, and cannot suggest the same change again.
    await dana.goto('/inbox');
    const told = dana.locator('.feed li')
      .filter({ hasText: 'rejected the change you suggested to' })
      .filter({ hasText: doc.title });
    await expect(told).toContainText('We spell numbers out.');
    const again = await dana.request.post(`/api/documents/${doc.id}/edit-suggestions`, {
      data: { edits: [{ op: 'replace', old: 'Step two.', new: 'Step 2.' }], reason: 'Really.' },
    });
    expect(again.status()).toBe(409);
    assertClean();
    await close();
  });

  test('deciding a change one suggested oneself tells nobody', async ({ page, browser }) => {
    const { doc, close } = await pageDanaReads(page, browser);
    // As a routine does: it suggests as the person who made it.
    const res = await page.request.post(`/api/documents/${doc.id}/edit-suggestions`, {
      data: { edits: [{ op: 'replace', old: 'Step two.', new: 'Step two, last.' }], reason: 'From my routine.' },
    });
    expect(res.ok(), await res.text()).toBeTruthy();

    await page.goto('/inbox');
    // Reject… on the row opens it at the reason.
    const card = page.locator('li.review').filter({ hasText: doc.title });
    await expect(card).toContainText('Your AI tool suggested an edit to');
    await card.getByRole('button', { name: 'Reject…' }).click();
    await expect(card.getByLabel('Why reject it')).toBeFocused();
    await expect(card.locator('.ai-note')).toHaveText('From my routine.');
    await expect(card).not.toContainText('is told');
    await card.getByRole('button', { name: 'Reject', exact: true }).click();
    const toast = page.locator('.toasts').getByRole('status').filter({ hasText: 'Rejected' });
    await expect(toast).toBeVisible();
    await expect(toast).not.toContainText('is told');
    await close();
  });

  test('what an AI wrote is marked in the header until a person edits it, and leads to the change', async ({ page, browser }) => {
    const { doc, close } = await pageDanaReads(page, browser);
    const assertClean = failOnConsoleErrors(page);
    // As a routine does: suggested as the person who made it, then accepted.
    const res = await page.request.post(`/api/documents/${doc.id}/edit-suggestions`, {
      data: { edits: [{ op: 'replace', old: 'Step two.', new: 'Step two, then check the logs.' }], reason: 'The runbook skipped the check.' },
    });
    expect(res.ok(), await res.text()).toBeTruthy();
    const accepted = await page.request.post(`/api/edit-suggestions/${(await res.json()).suggestion.id}/accept`);
    expect(accepted.ok(), await accepted.text()).toBeTruthy();

    await page.goto(`/d/${doc.address}`);
    // One icon in the header, and no bar beside the text.
    const line = page.locator('.meta').getByRole('button', { name: /^Changed by your AI tool, accepted / });
    await expect(line).toHaveCount(1);
    await expect(line).toHaveAttribute('aria-expanded', 'false');
    await expect(page.locator('.strands')).toHaveCount(0);
    const para = page.locator('.prose p', { hasText: 'Step two, then check the logs.' });

    // Opened, it tints the one paragraph the AI changed.
    await line.click();
    await expect(line).toHaveAttribute('aria-expanded', 'true');
    const band = page.locator('.strands .band');
    await expect(band).toHaveCount(1);
    const [bb, pb] = [await band.boundingBox(), await para.boundingBox()];
    expect(Math.abs(bb!.y - pb!.y)).toBeLessThan(2);
    const card = page.locator(`#${await line.getAttribute('aria-controls')}`);
    await expect(card).toContainText('Your AI tool changed parts of this page');
    await expect(card).toContainText(/You accepted it on .+, version 2/);
    await expect(card.locator('.ai-note')).toHaveText('The runbook skipped the check.');
    await page.keyboard.press('Escape');
    await expect(card).toHaveCount(0);
    await expect(line).toBeFocused();

    // To the change, in Activity.
    await line.click();
    await page.getByRole('button', { name: 'See the change' }).click();
    const v2 = page.getByRole('complementary', { name: 'Activity' }).locator('li.ver[data-version="2"]');
    await expect(v2.locator('.wdiff ins')).toContainText('then check the logs');

    // A person's edit to it ends the mark.
    const edited = await page.request.post(`/api/documents/${doc.id}/edit`, {
      data: { edits: [{ op: 'replace', old: 'Step two, then check the logs.', new: 'Step two, then read the logs.' }] },
    });
    expect(edited.ok(), await edited.text()).toBeTruthy();
    await page.goto(`/d/${doc.address}`);
    await expect(page.locator('.prose')).toContainText('then read the logs');
    await expect(page.getByRole('button', { name: /^Changed by / })).toHaveCount(0);
    assertClean();
    await close();
  });

  test('the tint marks the tables and code an AI wrote, and never runs across a person’s', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const created = await page.request.post('/api/documents', {
      data: {
        space: 'wiki', path: 'e2e', slug: `strand-blocks-${stamp}`, title: `Strand blocks ${stamp}`,
        content: ['Para one.', '', '| Who | What |', '|-----|------|', '| Ana | Ops |', '', 'Para two.', '', '```js', 'let a = 1;', '```', '', 'Para three.', ''].join('\n'),
      },
    });
    expect(created.ok(), await created.text()).toBeTruthy();
    const doc = (await created.json()).document as { id: string; address: string };
    const accept = async (edits: object[]) => {
      const res = await page.request.post(`/api/documents/${doc.id}/edit-suggestions`, { data: { edits, reason: 'Tidied.' } });
      expect(res.ok(), await res.text()).toBeTruthy();
      const accepted = await page.request.post(`/api/edit-suggestions/${(await res.json()).suggestion.id}/accept`);
      expect(accepted.ok(), await accepted.text()).toBeTruthy();
    };
    // v2: an AI rewrites the three paragraphs around a person's table and code.
    await accept(['one', 'two', 'three'].map((n) => ({ op: 'replace', old: `Para ${n}.`, new: `Para ${n}, as the AI put it.` })));
    // v3: it writes a table and a code block of its own.
    await accept([{ op: 'append', text: '| Step | Owner |\n|------|-------|\n| Deploy | Ops |\n\n```sh\nmake deploy\n```' }]);

    await page.goto(`/d/${doc.address}`);
    const prose = page.locator('.prose');
    await expect(prose).toContainText('make deploy');
    const box = async (l: import('@playwright/test').Locator) => (await l.boundingBox())!;
    // One icon for the two versions; opened, a band behind each paragraph
    // and one behind the AI's own table and code, none on the person's.
    const icon = page.locator('.meta').getByRole('button', { name: 'Parts written by AI, in 2 changes' });
    await icon.click();
    const card = page.locator(`#${await icon.getAttribute('aria-controls')}`);
    await expect(card.getByRole('button', { name: 'See the change' })).toHaveCount(2);
    const bands = page.locator('.strands .band');
    await expect(bands).toHaveCount(4);
    const theirs = [await box(prose.locator('.table-scroll').first()), await box(prose.locator('.code').first())];
    for (let i = 0; i < 3; i++) {
      const band = await box(bands.nth(i));
      const para = await box(prose.locator('p', { hasText: ['one', 'two', 'three'][i] + ', as the AI put it.' }));
      expect(Math.abs(band.y - para.y), `band ${i + 1}'s top`).toBeLessThan(2);
      expect(Math.abs(band.height - para.height), `band ${i + 1}'s height`).toBeLessThan(2);
      for (const t of theirs) expect(band.y + band.height <= t.y || band.y >= t.y + t.height, `band ${i + 1} on a person's block`).toBe(true);
    }
    const [run, table, code] = [await box(bands.nth(3)), await box(prose.locator('.table-scroll').last()), await box(prose.locator('.code').last())];
    expect(Math.abs(run.y - table.y)).toBeLessThan(2);
    expect(Math.abs(run.y + run.height - (code.y + code.height))).toBeLessThan(2);

    // Escape closes the card, the tint with it, and focus goes back.
    await page.keyboard.press('Escape');
    await expect(card).toHaveCount(0);
    await expect(bands).toHaveCount(0);
    await expect(icon).toBeFocused();
    await page.keyboard.press('Enter');
    await expect(card).toBeVisible();
    await page.keyboard.press('Tab');
    await expect(card.getByRole('button', { name: 'See the change' }).first()).toBeFocused();
    assertClean();
  });

  test('a change whose text has gone can only be rejected', async ({ page, browser }) => {
    const { doc, suggest, close } = await pageDanaReads(page, browser);
    await suggest('Step one.', 'Step one, first.', 'It comes first.');
    const edited = await page.request.post(`/api/documents/${doc.id}/edit`, {
      data: { edits: [{ op: 'replace', old: 'Step one.', new: 'Begin here.' }] },
    });
    expect(edited.ok(), await edited.text()).toBeTruthy();

    await page.goto('/inbox');
    const row = page.locator('li.review').filter({ hasText: doc.title });
    // The row offers no Accept either.
    await expect(row.getByRole('button', { name: 'Reject…' })).toBeAttached();
    await expect(row.getByRole('button', { name: 'Accept' })).toHaveCount(0);
    const card = await changeTo(page, doc.title);
    await expect(card).toContainText('it no longer applies, so it can only be rejected');
    await expect(card).toContainText('(v1, now v2)');
    await expect(card.getByRole('button', { name: 'Accept' })).toHaveCount(0);
    await expect(card.getByRole('button', { name: 'Reject…' })).toBeVisible();
    await close();
  });
});
