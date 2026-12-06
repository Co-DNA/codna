import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

// The keeper (adr/0063): a night's proposals need a model, so what the keeper
// holds is given here, and the pages are checked for how they show and settle
// it. The night itself, and who may see a proposal, are the Go tests'.

const proposal = {
  id: '01a22b00-0000-7000-8000-000000000001',
  document: { address: 'wiki:billing/refunds', title: 'Refunds' },
  source: { address: 'raw:2026/11/billing-sync', title: 'Billing sync, 12 November' },
  reason: 'From Billing sync, 12 November (raw:2026/11/billing-sync): the sync decided pro rata refunds.',
  diff: '--- before\n+++ after\n@@ -3,1 +3,3 @@\n In full within 30 days.\n+\n+Pro rata after 30 days.\n',
  base_version: 2,
  current_version: 2,
  can_apply: false,
  created_at: new Date().toISOString(),
};

/** What /api/chat/keeper says, held here for one page: what is asked of it,
 *  and what it answers once a proposal is settled. */
async function keeperHolds(page: Page, state: { on: boolean; proposals: unknown[]; note?: unknown }) {
  const asked: { url: string; body: unknown }[] = [];
  const view = () => ({
    keeper: { on: state.on, allowed: true, held: state.proposals.length, ...(state.note ? { note: state.note } : {}) },
    proposals: state.proposals,
  });
  await page.route('**/api/chat/keeper**', async (route) => {
    const req = route.request();
    if (req.method() === 'POST') {
      const body = req.postDataJSON() ?? {};
      asked.push({ url: new URL(req.url()).pathname, body });
      if (req.url().includes('/proposals/')) state.proposals = [];
      else if (req.url().endsWith('/dismiss')) state.note = undefined;
      else state.on = Boolean(body.on);
    }
    await route.fulfill({ json: view() });
  });
  return asked;
}

/** An inbox with nothing else in it, for one page: what waits on a person
 *  depends on the instance the tests run against, and a proposal opens by
 *  itself only when nothing else waits. */
async function nothingElseWaits(page: Page) {
  const empty: [string, Record<string, unknown>][] = [
    ['**/api/me/link-decisions', { decisions: [] }],
    ['**/api/me/link-suggestions', { suggestions: [] }],
    ['**/api/me/edit-suggestions', { suggestions: [] }],
    ['**/api/me/notifications', { notifications: [] }],
    ['**/api/me/questions?**', { questions: [] }],
  ];
  for (const [url, json] of empty) await page.route(url, (route) => route.fulfill({ json }));
}

test.describe('The keeper', () => {
  test('a proposal is shown to its person in the inbox, with its diff, and sent on', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const asked = await keeperHolds(page, { on: true, proposals: [proposal] });
    await signIn(page);
    await page.goto('/inbox');

    const held = page.getByRole('region', { name: /From your own material/ });
    await expect(held.getByText('Only you see them until you decide.')).toBeVisible();
    await expect(held.getByText('Your keeper', { exact: true })).toBeVisible();
    await expect(held.getByRole('link', { name: 'Refunds' })).toHaveAttribute('href', /billing\/refunds/);
    await expect(held.getByRole('link', { name: 'Billing sync, 12 November' })).toBeVisible();

    // Opened, it shows why and what would change. The first proposal is open
    // already when nothing else waits on this person, as the first suggested
    // change is; with other things waiting, it opens by its toggle.
    const toggle = held.getByRole('button', { name: /^(Show|Hide) the change$/ });
    await expect(toggle).toBeVisible();
    if ((await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    // The person cannot edit this page, so there is no Apply: they send it
    // on, or drop it.
    await expect(held.getByText(/the sync decided pro rata refunds/)).toBeVisible();
    await expect(held.getByText('Pro rata after 30 days.')).toBeVisible();
    await expect(held.getByRole('button', { name: 'Apply' })).toHaveCount(0);
    await expect(held.getByText(/Send on makes it a suggestion in your name/)).toBeVisible();

    await held.getByRole('button', { name: 'Send on' }).click();
    await expect(page.getByText(/Sent on: the editors of “Refunds” now have it as your suggestion/)).toBeVisible();
    await expect(page.getByRole('region', { name: /From your own material/ })).toHaveCount(0);
    expect(asked).toEqual([{ url: `/api/chat/keeper/proposals/${proposal.id}`, body: { decision: 'send' } }]);
    assertClean();
  });

  test('with nothing else waiting, the first proposal is open when the inbox comes', async ({ page }) => {
    await nothingElseWaits(page);
    await keeperHolds(page, { on: true, proposals: [proposal] });
    await signIn(page);
    await page.goto('/inbox');
    const held = page.getByRole('region', { name: /From your own material/ });
    await expect(held.getByRole('button', { name: 'Hide the change' })).toHaveAttribute('aria-expanded', 'true');
    await expect(held.getByText('Pro rata after 30 days.')).toBeVisible();
    await expect(held.getByRole('button', { name: 'Send on' })).toBeVisible();
  });

  test('a page the person can edit offers Apply first', async ({ page }) => {
    const asked = await keeperHolds(page, { on: true, proposals: [{ ...proposal, can_apply: true }] });
    await signIn(page);
    await page.goto('/inbox');
    const held = page.getByRole('region', { name: /From your own material/ });
    await expect(held.getByRole('button', { name: 'Apply' })).toBeVisible();
    await held.getByRole('button', { name: 'Drop' }).click();
    await expect(page.getByText('Dropped')).toBeVisible();
    expect(asked[0].body).toEqual({ decision: 'drop' });
  });

  test('the Chat page has its switch, and says what last night left', async ({ page }) => {
    const asked = await keeperHolds(page, {
      on: false,
      proposals: [],
      note: {
        at: new Date().toISOString(), proposed: 2,
        pages: [{ address: 'wiki:billing/refunds', title: 'Refunds' }],
        uncovered: [{ topic: 'The pro rata formula', source: { address: 'raw:2026/11/billing-sync', title: 'Billing sync, 12 November' } }],
      },
    });
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/chat');

    await expect(page.getByText(/Your keeper is off\. On, it reads the raw pages you bring in/)).toBeVisible();
    const note = page.getByRole('region', { name: 'What your keeper found last night' });
    await expect(note.getByText('Last night your keeper proposed 2 changes')).toBeVisible();
    await expect(note.getByText(/The pro rata formula, from/)).toBeVisible();

    await page.getByRole('button', { name: 'Turn it on' }).last().click();
    await expect(page.getByText(/Your keeper is on: each night it reads the raw pages you brought in/)).toBeVisible();
    await note.getByRole('button', { name: 'Dismiss' }).click();
    await expect(note).toHaveCount(0);
    expect(asked.map((a) => a.url)).toEqual(['/api/chat/keeper', '/api/chat/keeper/dismiss']);
    expect(asked[0].body).toEqual({ on: true });
    assertClean();
  });
});
