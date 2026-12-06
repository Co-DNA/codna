import { expect, test } from './fixtures/test';
import { documentAction, failOnConsoleErrors, signIn } from './helpers';

test.describe('Activity', () => {
  test('lists who changed what, shows any version, compares two, and brings one back', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const created = await page.request.post('/api/documents', {
      data: {
        space: 'wiki', path: 'e2e', slug: `hist-${stamp}`, title: `Runbook ${stamp}`,
        content: '# Runbook\n\nFirst text.\n',
      },
    });
    const { document } = await created.json();
    for (const [n, text] of [[2, 'Second text.'], [3, 'Third text.']] as const) {
      const res = await page.request.patch(`/api/documents/${document.id}`, {
        data: { content: `# Runbook\n\n${text}\n`, change_summary: `to v${n}`, expected_version: n - 1 },
      });
      expect(res.ok(), await res.text()).toBeTruthy();
    }

    await page.goto(`/d/wiki:e2e/hist-${stamp}`);
    await expect(page.locator('.prose')).toContainText('Third text.');
    await documentAction(page, 'Activity');
    const panel = page.getByRole('complementary', { name: 'Activity' });
    await expect(panel).toHaveAttribute('id', 'history-panel');
    const list = panel.locator('ol.strand');
    // Newest first, each a person's: a ring on the strand, their name, what
    // they did, what they said, and the version.
    await expect(list.locator('li.ver')).toHaveCount(3);
    await expect(list.locator('li.ver.ai')).toHaveCount(0);
    const v3 = list.locator('li.ver').first();
    await expect(v3).toContainText('You edited it');
    await expect(v3).toContainText('to v3');
    await expect(v3.locator('.vid')).toHaveText('v3');
    await expect(list.locator('li.ver').last()).toContainText('You created it');

    // One version's change, under its row.
    await v3.getByRole('button', { name: 'Diff v3 against v2' }).click();
    await expect(v3.locator('.wdiff del')).toHaveText('removed: Second');
    await expect(v3.locator('.wdiff ins')).toHaveText('added: Third');

    // Compare v1 with v3: the picker, not just the row's "against previous".
    await panel.getByLabel('Compare from').selectOption('1');
    await panel.getByLabel('Compare to').selectOption('3');
    await panel.getByRole('button', { name: 'Compare' }).click();
    const diff = panel.locator('.compared .wdiff');
    await expect(diff).toBeVisible();
    await expect(diff.locator('del')).toHaveText('removed: First');
    await expect(diff.locator('ins')).toHaveText('added: Third');

    // View v1 as it was, then bring it back as a new version.
    await panel.getByRole('button', { name: 'View v1' }).click();
    const old = panel.locator('.revision');
    await expect(old).toBeVisible();
    await expect(old.locator('.prose')).toContainText('First text.');
    await panel.getByRole('button', { name: 'Restore this version' }).click();
    await expect(page.getByRole('status').filter({ hasText: /Restored v1 as v4/ })).toBeVisible();
    await expect(page.locator('article .prose').first()).toContainText('First text.');
    // History reloaded: v4 is there, explained.
    await expect(list.locator('li.ver').first().locator('.vid')).toHaveText('v4');
    await expect(list.getByText('Reverted to v1')).toBeVisible();
    // Escape closes it.
    await panel.focus();
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);
    assertClean();
  });

  test('a row’s Restore brings back that version’s text, not an empty page', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: 'e2e', slug: `hist-row-${stamp}`, title: `Rota ${stamp}`, content: '# Rota\n\nFirst rota text.\n' },
    });
    const { document } = await created.json();
    const res = await page.request.patch(`/api/documents/${document.id}`, {
      data: { content: '# Rota\n\nSecond rota text.\n', change_summary: 'to v2', expected_version: 1 },
    });
    expect(res.ok(), await res.text()).toBeTruthy();

    await page.goto(`/d/wiki:e2e/hist-row-${stamp}`);
    await expect(page.locator('.prose')).toContainText('Second rota text.');
    await documentAction(page, 'Activity');
    const panel = page.getByRole('complementary', { name: 'Activity' });
    // Restored from its row, without viewing it first.
    await panel.getByRole('button', { name: 'Restore v1' }).click();
    await expect(page.getByRole('status').filter({ hasText: /Restored v1 as v3/ })).toBeVisible();
    await expect(page.locator('article .prose').first()).toContainText('First rota text.');
    const saved = (await (await page.request.get(`/api/documents/${document.id}`)).json()).document;
    expect(saved.version).toBe(3);
    expect(saved.content).toBe('# Rota\n\nFirst rota text.\n');
    assertClean();
  });

  test('restoring from the keyboard keeps focus in Activity, so Escape still closes it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: 'e2e', slug: `hist-keys-${stamp}`, title: `Keys ${stamp}`, content: '# Keys\n\nFirst keys text.\n' },
    });
    const { document } = await created.json();
    const res = await page.request.patch(`/api/documents/${document.id}`, {
      data: { content: '# Keys\n\nSecond keys text.\n', change_summary: 'to v2', expected_version: 1 },
    });
    expect(res.ok(), await res.text()).toBeTruthy();

    await page.goto(`/d/wiki:e2e/hist-keys-${stamp}`);
    await expect(page.locator('.prose')).toContainText('Second keys text.');
    await documentAction(page, 'Activity');
    const panel = page.getByRole('complementary', { name: 'Activity' });
    const list = panel.locator('ol.strand');

    // A row's Restore, by Enter: the version it made takes focus, in the panel.
    await panel.getByRole('button', { name: 'Restore v1' }).focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('status').filter({ hasText: /Restored v1 as v3/ })).toBeVisible();
    await expect(list.locator('li.ver').first().locator('.vid')).toHaveText('v3');
    await expect(list.locator('li[data-version="3"]')).toBeFocused();
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);

    // "Restore this version", under the text it shows, which closes with it.
    await documentAction(page, 'Activity');
    await panel.getByRole('button', { name: 'View v2' }).focus();
    await page.keyboard.press('Enter');
    await expect(panel.locator('.revision .prose')).toContainText('Second keys text.');
    await panel.getByRole('button', { name: 'Restore this version' }).focus();
    await page.keyboard.press('Enter');
    await expect(page.getByRole('status').filter({ hasText: /Restored v2 as v4/ })).toBeVisible();
    await expect(list.locator('li[data-version="4"]')).toBeFocused();
    await expect(page.locator('article .prose').first()).toContainText('Second keys text.');
    await page.keyboard.press('Escape');
    await expect(panel).toHaveCount(0);
    assertClean();
  });

  test('a version made from a suggested change is an AI’s, with the call that suggested it', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: 'e2e', slug: `hist-ai-${stamp}`, title: `Refunds ${stamp}`, content: '# Refunds\n\nThree months.\n' },
    });
    const { document } = await created.json();
    // As a routine does: suggested as the person who made it, then accepted.
    const suggested = await page.request.post(`/api/documents/${document.id}/edit-suggestions`, {
      data: { edits: [{ op: 'replace', old: 'Three months.', new: '90 days.' }], reason: 'The sync agreed 90 days.' },
    });
    expect(suggested.ok(), await suggested.text()).toBeTruthy();
    const accepted = await page.request.post(`/api/edit-suggestions/${(await suggested.json()).suggestion.id}/accept`);
    expect(accepted.ok(), await accepted.text()).toBeTruthy();

    await page.goto(`/d/wiki:e2e/hist-ai-${stamp}`);
    await page.locator('.topbar').getByRole('button', { name: /^Updated/ }).click();
    const panel = page.getByRole('complementary', { name: 'Activity' });
    const v2 = panel.locator('li.ver').first();
    await expect(v2).toHaveClass(/\bai\b/);
    await expect(v2).toContainText('Your AI tool edited it');
    await expect(v2.locator('.ai-note')).toHaveText('The sync agreed 90 days.');
    await expect(v2).toContainText('You accepted it.');
    await expect(v2.locator('.call')).toHaveText(
      `suggest_edit({ document: "wiki:e2e/hist-ai-${stamp}", edits: [{ op: "replace", old: "Three months." }] })`,
    );
    await expect(panel.locator('li.ver').last()).not.toHaveClass(/\bai\b/);
  });

  test('Reads says what AI tools read the page, and that nothing has yet', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: 'e2e', slug: `reads-${stamp}`, title: `Reads ${stamp}`, content: 'Nobody read this.\n' },
    });
    expect(created.ok(), await created.text()).toBeTruthy();

    await page.goto(`/d/wiki:e2e/reads-${stamp}`);
    await expect(page.locator('.prose')).toContainText('Nobody read this.');
    await documentAction(page, 'Activity');
    const panel = page.getByRole('complementary', { name: 'Activity' });
    const versions = panel.getByRole('tab', { name: 'Versions' });
    const reads = panel.getByRole('tab', { name: 'Reads' });
    await expect(versions).toHaveAttribute('aria-selected', 'true');

    // Reads, opened from the keyboard as a tab list is: the arrow moves to it.
    await versions.focus();
    await page.keyboard.press('ArrowRight');
    await expect(reads).toBeFocused();
    await expect(reads).toHaveAttribute('aria-selected', 'true');
    const tab = panel.getByRole('tabpanel', { name: 'Reads' });
    await expect(tab).toContainText('No AI tool has read it in the last 30 days.');
    // Reading it here is not counted, and colleagues are not named unless the instance says so.
    await expect(tab).toContainText("Reading it here isn't counted.");
    await expect(tab).toContainText("Colleagues aren't named.");
    await expect(panel.locator('ol.strand')).toBeHidden();

    await versions.click();
    await expect(panel.locator('ol.strand')).toBeVisible();
    assertClean();
  });
});
