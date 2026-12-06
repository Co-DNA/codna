import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

/** Registers an automation the way an agent would, through the API. */
async function register(page: Page, data: Record<string, unknown>): Promise<{ id: string; name: string }> {
  const res = await page.request.post('/api/automations', { data });
  expect(res.ok()).toBeTruthy();
  return (await res.json()).automation;
}

async function createDoc(page: Page, title: string, tags: string[]): Promise<{ id: string; tags: string[] }> {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path: 'e2e', title, content: `# ${title}\n`, tags },
  });
  expect(res.ok()).toBeTruthy();
  return (await res.json()).document;
}

test.describe('Writing an automation by hand', () => {
  test('the form checks before it sends, registers switched off, and edits with the kind fixed', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const name = `by hand ${stamp}`;

    await page.goto('/automations');
    await page.getByRole('link', { name: 'New automation' }).click();
    await expect(page).toHaveURL(/\/automations\/new$/);

    await page.getByLabel('Name').fill(name);
    await page.getByLabel('Description').fill('Logs when a document is created.');
    // No trigger yet: refused here, beside the field, before any request.
    await page.getByRole('button', { name: 'Register' }).click();
    await expect(page.getByRole('alert')).toContainText(/at least one trigger/);
    await page.getByLabel('document.created').check();

    // The script goes through the same editor as documents, in JavaScript.
    const editor = page.locator('.cm-content');
    await editor.click();
    await page.keyboard.press('ControlOrMeta+a');
    await page.keyboard.type("export default function ({ actions }) { actions.log('by hand') }");

    await expect(page.getByLabel('Enabled')).not.toBeChecked();
    await page.getByRole('button', { name: 'Register' }).click();
    // Registered switched off, onto its own page, where it is tried first.
    await expect(page).toHaveURL(/\/automations\/[0-9a-f-]+$/);
    await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
    await expect(page.getByRole('switch', { name: `Run ${name}` })).toHaveAttribute('aria-checked', 'false');
    await expect(page.getByText('document.created')).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Try it' })).toBeVisible();

    await page.getByRole('link', { name: 'Edit', exact: true }).click();
    await expect(page).toHaveURL(/\/automations\/[0-9a-f-]+\/edit$/);
    await expect(page.getByLabel('Kind')).toBeDisabled();
    await expect(page.getByLabel('Name')).toHaveValue(name);
    await page.getByLabel('Description').fill('Now with a better description.');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page).toHaveURL(/\/automations\/[0-9a-f-]+$/);
    await expect(page.getByText('Now with a better description.')).toBeVisible();

    // And on the list, its name leads back to it.
    await page.getByRole('link', { name: 'Automations', exact: true }).first().click();
    const card = page.locator('li.list-row').filter({ hasText: name });
    await expect(card).toContainText('Now with a better description.');
    await card.getByRole('link', { name }).click();
    await expect(page.getByRole('heading', { level: 1, name })).toBeVisible();
    assertClean();
  });

  test('a script that cannot run is refused when it is registered, beside the script', async ({ page }) => {
    await signIn(page);
    await page.goto('/automations/new');
    await page.getByLabel('Name').fill(`broken ${Date.now()}`);
    await page.getByLabel('document.created').check();

    // The editor closes brackets as they are typed, so this ends as typed:
    // a sum with nothing after the plus.
    const editor = page.locator('.cm-content');
    await editor.click();
    await page.keyboard.press('ControlOrMeta+a');
    await page.keyboard.type('export default function () { return 1 + }');
    await page.getByRole('button', { name: 'Register' }).click();

    // Said where the script is, with the line, and nothing registered.
    await expect(page.locator('.script').getByRole('alert')).toContainText(/cannot run: SyntaxError.*\(line 1\)/);
    await expect(page).toHaveURL(/\/automations\/new$/);
  });

  test('a run shows its log and the action it was refused', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-runlog-${stamp}`;
    const auto = await register(page, {
      name: `logs and refusals ${stamp}`, kind: 'event', enabled: true, triggers: ['document.created'],
      scope: { tags: [tag] },
      script: "export default function ({ actions }) { actions.log('hello from the run'); actions.share('nobody@nowhere.test', 'read') }",
    });
    await createDoc(page, `Runlog ${stamp}`, [tag]);

    // The run happens off the outbox, so it is not there the instant the
    // document is written.
    const runs = page.locator('#runs');
    await expect(async () => {
      await page.goto(`/automations/${auto.id}`);
      await expect(runs.getByText(/action\(s\) refused/)).toBeVisible({ timeout: 1500 });
    }).toPass({ timeout: 15000 });

    await runs.getByRole('button', { name: 'Details' }).first().click();
    await expect(runs.locator('.logs')).toContainText('hello from the run');
    const inner = runs.locator('table.inner');
    await expect(inner).toContainText('share');
    await expect(inner).toContainText('nobody@nowhere.test');
    await expect(inner.locator('tr').filter({ hasText: 'share' })).toContainText('no');
  });
});

test.describe('Automations, read and refused', () => {
  test('an automation can be read, switched off, and its runs inspected', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    // Registered through the API the way an agent would, then examined in the
    // UI the way its owner would. The page exists for the second half.
    const name = `tag runbooks ${Date.now()}`;
    await register(page, {
      name, kind: 'event', enabled: true, triggers: ['document.updated'],
      scope: { tags: ['e2e-runbook'] },
      script: "export default function ({ actions }) { actions.addTag('reviewed') }",
    });

    await page.locator('aside').getByRole('navigation', { name: 'Main' }).getByRole('link', { name: /Automations/ }).click();
    await expect(page).toHaveURL(/\/automations$/);

    const card = page.locator('li.list-row').filter({ hasText: name });
    await expect(card).toBeVisible();
    await expect(card.getByText('document.updated')).toBeVisible();

    // The script is readable in full on its page: letting an agent write one
    // is only reasonable if its owner can see what it says.
    await card.getByRole('link', { name }).click();
    await expect(page.locator('pre.script')).toContainText("actions.addTag('reviewed')");
    await expect(page.getByText('It has not run yet.')).toBeVisible();

    const running = page.getByRole('switch', { name: `Run ${name}` });
    await expect(running).toHaveAttribute('aria-checked', 'true');
    await running.click();
    await expect(running).toHaveAttribute('aria-checked', 'false');
    await expect(page.getByRole('status').filter({ hasText: `${name} disabled` })).toBeVisible();

    // Deleting is on the edit page, away from the switch.
    await expect(page.getByRole('button', { name: /Delete/ })).toHaveCount(0);
    await page.getByRole('link', { name: 'Edit', exact: true }).click();
    await page.getByRole('button', { name: 'Delete automation' }).click();
    await page.getByRole('dialog', { name: /Delete/ }).getByRole('button', { name: 'Delete' }).click();
    await expect(page).toHaveURL(/\/automations$/);
    await expect(page.locator('li.list-row').filter({ hasText: name })).toHaveCount(0);
    assertClean();
  });

  test('a run that was refused says why', async ({ page }) => {
    await signIn(page);

    // Scoped to a tag nothing else uses, so this automation fires only for
    // the document created below.
    const stamp = Date.now();
    const tag = `e2e-refused-${stamp}`;
    const auto = await register(page, {
      name: `share with a stranger ${stamp}`, kind: 'event', enabled: true, triggers: ['document.created'],
      scope: { tags: [tag] },
      // Nobody by that address exists, so the share is refused -- the
      // commonest reason a script "does nothing".
      script: "export default function ({ actions }) { actions.share('nobody@nowhere.test', 'read') }",
    });
    await createDoc(page, `Refused ${stamp}`, [tag]);

    const runs = page.locator('#runs');
    await expect(async () => {
      await page.goto(`/automations/${auto.id}`);
      await expect(runs.getByText(/action\(s\) refused/)).toBeVisible({ timeout: 1500 });
    }).toPass({ timeout: 15000 });

    // The reason names what was refused. Scoped to the runs table: the script
    // above it contains the same address.
    await expect(runs.locator('table')).toContainText('nobody@nowhere.test');
  });

  test('one switched off for failing says why, and the inbox goes straight to it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-broken-${stamp}`;
    const name = `keeps failing ${stamp}`;
    const auto = await register(page, {
      name, kind: 'event', enabled: true, triggers: ['document.created'],
      scope: { tags: [tag] },
      script: "export default function () { throw new Error('the vendor list is gone') }",
    });

    // Five failed runs in a row switch it off.
    for (let i = 0; i < 5; i++) await createDoc(page, `Broken ${stamp} ${i}`, [tag]);

    await page.goto('/inbox');
    const note = page.locator('.feed li').filter({ hasText: `"${name}" was switched off` });
    await expect(async () => {
      await page.reload();
      await expect(note).toBeVisible({ timeout: 1500 });
    }).toPass({ timeout: 20000 });
    await expect(note).toContainText('the vendor list is gone');

    await note.getByRole('link', { name }).click();
    await expect(page).toHaveURL(new RegExp(`/automations/${auto.id}$`));
    await expect(page.getByRole('switch', { name: `Run ${name}` })).toHaveAttribute('aria-checked', 'false');
    // Why, where "Off" is, and its runs on the same page.
    await expect(page.locator('.switched-off')).toContainText('Switched off after 5 runs in a row failed');
    await expect(page.locator('.switched-off')).toContainText('the vendor list is gone');
    await expect(page.locator('#runs table')).toContainText('the vendor list is gone');

    // A link sent before automations had pages still arrives there.
    await page.goto(`/automations?open=${auto.id}`);
    await expect(page).toHaveURL(new RegExp(`/automations/${auto.id}$`));

    // The list says it too, and leads to the runs.
    await page.goto('/automations');
    const card = page.locator('li.list-row').filter({ hasText: name });
    await expect(card.locator('.switched-off')).toContainText('Switched off after 5 runs');
    await card.getByRole('link', { name: 'See the runs' }).click();
    await expect(page).toHaveURL(new RegExp(`/automations/${auto.id}#runs$`));

    // Switched back on, the reason goes: it was about runs before that.
    await page.getByRole('switch', { name: `Run ${name}` }).click();
    await expect(page.getByRole('switch', { name: `Run ${name}` })).toHaveAttribute('aria-checked', 'true');
    await expect(page.locator('.switched-off')).toHaveCount(0);
    assertClean();
  });
});

test.describe('Trying an automation before it acts', () => {
  test('on a page picked, it says what it would do, and does nothing', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-try-${stamp}`;
    // Switched off, as an agent registers one: trying it is the point.
    const auto = await register(page, {
      name: `tries a page ${stamp}`, kind: 'event', enabled: false, triggers: ['document.created', 'document.updated'],
      scope: { tags: [tag] },
      script: "export default function ({ doc, actions }) { actions.addTag('reviewed'); actions.log('saw ' + doc.title) }",
    });
    const target = await createDoc(page, `Try target ${stamp}`, [tag]);

    await page.goto(`/automations/${auto.id}`);
    // Told which of its triggers fired.
    await page.getByLabel('As if').selectOption('document.updated');
    await page.getByRole('button', { name: 'Try it on a page…' }).click();
    const picker = page.getByRole('dialog', { name: 'Try it on a page' });
    await picker.getByRole('combobox', { name: 'Find a page to try it on' }).fill(`Try target ${stamp}`);
    await picker.getByRole('option', { name: new RegExp(`Try target ${stamp}`) }).first().click();

    const tried = page.locator('.try');
    await expect(tried.locator('.summary')).toHaveText(
      `Tried on “Try target ${stamp}” as document.updated: 1 action it would do.`,
    );
    await expect(tried.getByRole('link', { name: `Try target ${stamp}` })).toBeVisible();
    await expect(tried.locator('.outcomes')).toContainText('would do');
    await expect(tried.locator('.outcomes')).toContainText('tag reviewed');
    await tried.locator('summary', { hasText: 'Log' }).click();
    await expect(tried.locator('.logs')).toContainText(`saw Try target ${stamp}`);

    // Nothing was recorded, and nothing changed.
    await expect(page.getByText('It has not run yet.')).toBeVisible();
    const doc = await page.request.get(`/api/documents/${target.id}`);
    expect(doc.ok()).toBeTruthy();
    expect((await doc.json()).document.tags).not.toContain('reviewed');
    assertClean();
  });

  test('on everything in its scope, each action says what would happen to it', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-tryall-${stamp}`;
    const auto = await register(page, {
      name: `tries its scope ${stamp}`, kind: 'event', enabled: false, triggers: ['document.created'],
      scope: { tags: [tag] },
      script: "export default function ({ actions }) { actions.addTag('reviewed'); actions.notify('nobody@nowhere.test', 'have a look') }",
    });
    await createDoc(page, `Unreviewed ${stamp}`, [tag]);
    await createDoc(page, `Reviewed ${stamp}`, [tag, 'reviewed']);

    await page.goto(`/automations/${auto.id}`);
    await page.getByRole('button', { name: 'Try it on every page in its scope' }).click();

    const tried = page.locator('.try');
    await expect(tried.locator('.summary')).toHaveText(
      'Tried on 2 pages in its scope as document.created: 1 action it would do, 1 already so, 2 refused.',
    );
    const reviewed = tried.locator('.outcomes > li').filter({ hasText: `Reviewed ${stamp}` }).filter({ hasNotText: 'Unreviewed' });
    await expect(reviewed).toContainText('already so');
    await expect(reviewed).toContainText('already tagged reviewed');
    const unreviewed = tried.locator('.outcomes > li').filter({ hasText: `Unreviewed ${stamp}` });
    await expect(unreviewed).toContainText('would do');
    await expect(unreviewed).toContainText('refused');
    await expect(unreviewed).toContainText('nobody@nowhere.test');
  });

  test('what it would change is then done for real, there alone, after saying what it will do', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-catchup-${stamp}`;
    // Switched off, so creating the pages below does not run it: catching
    // up on what was already there is what this is for.
    const auto = await register(page, {
      name: `catches up ${stamp}`, kind: 'event', enabled: false, triggers: ['document.created'],
      scope: { tags: [tag] },
      script: "export default function ({ actions }) { actions.addTag('reviewed') }",
    });
    const first = await createDoc(page, `Catch up one ${stamp}`, [tag]);
    const second = await createDoc(page, `Catch up two ${stamp}`, [tag]);
    const done = await createDoc(page, `Caught up ${stamp}`, [tag, 'reviewed']);

    await page.goto(`/automations/${auto.id}`);
    await page.getByRole('button', { name: 'Try it on every page in its scope' }).click();
    const tried = page.locator('.try');
    await expect(tried.locator('.summary')).toHaveText(
      'Tried on 3 pages in its scope as document.created: 2 actions it would do, 1 already so.',
    );

    // Said before it is done: what, how often, and what is left out.
    await tried.getByRole('button', { name: 'Run it on the 2 pages it would change…' }).click();
    const confirm = page.getByRole('dialog', { name: `Run “catches up ${stamp}” on 2 pages?` });
    await expect(confirm).toContainText('On these 2 pages, as document.created, it will:');
    await expect(confirm).toContainText('• Tag “reviewed”: 2 pages');
    await expect(confirm).toContainText('leaves out the 1 other page tried');
    await confirm.getByRole('button', { name: 'Run it on 2 pages' }).click();

    await expect(tried.locator('.summary')).toHaveText('Ran on 2 pages as document.created: 2 actions done.');
    await expect(page.getByRole('status').filter({ hasText: `Ran catches up ${stamp} on 2 pages` })).toBeVisible();
    await expect(tried.getByRole('button', { name: /Run it on/ })).toHaveCount(0);
    // Each a run of its own, recorded.
    await expect(page.locator('#runs tbody > tr')).toHaveCount(2);

    for (const doc of [first, second, done]) {
      const res = await page.request.get(`/api/documents/${doc.id}`);
      expect((await res.json()).document.tags).toContain('reviewed');
    }
    // The page that was already so was not run on.
    const runs = await (await page.request.get(`/api/automations/${auto.id}/runs`)).json();
    expect(runs.runs).toHaveLength(2);
    assertClean();
  });

  test('a scheduled one is tried as a tick', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    const tag = `e2e-trytick-${stamp}`;
    await createDoc(page, `Ticked ${stamp}`, [tag]);
    const auto = await register(page, {
      name: `tries a tick ${stamp}`, kind: 'schedule', enabled: false, schedule: '0 9 * * 1', timezone: 'Asia/Tbilisi',
      script: `export default function ({ codna, actions }) { actions.log('found ' + codna.find({ tags: ['${tag}'] }).length) }`,
    });

    await page.goto(`/automations/${auto.id}`);
    await expect(page.getByRole('button', { name: 'Try it on a page…' })).toHaveCount(0);
    await page.getByRole('button', { name: 'Try a tick' }).click();
    const tried = page.locator('.try');
    await expect(tried.locator('.summary')).toHaveText('Tried as a tick: it proposes nothing.');
    await tried.locator('summary', { hasText: 'Log' }).click();
    await expect(tried.locator('.logs')).toContainText('found 1');
  });

  test('a post is tried to a connection management made, and shows what it would send', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const token = process.env.CODNA_E2E_TOKEN;
    expect(token, 'CODNA_E2E_TOKEN must hold a management token (see `make e2e`)').toBeTruthy();
    const manage = { Authorization: `Bearer ${token}` };

    // Management switches connections on and makes one; a person cannot.
    const before = await (await page.request.get('/api/manage/automations/capabilities', { headers: manage })).json();
    expect((await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: true } })).ok()).toBeTruthy();
    const name = `e2e-hook-${stamp}`;
    const made = await page.request.post('/api/manage/connections', {
      headers: manage,
      // A name that never resolves: this spec only tries, and nothing leaves.
      data: { name, kind: 'slack', url: 'https://hooks.example.invalid/x', description: 'The e2e channel', example: '"hello"' },
    });
    expect(made.ok(), `make connection: ${made.status()}`).toBeTruthy();
    expect((await page.request.post('/api/manage/connections', { data: { name: 'mine', url: 'https://example.com' } })).status()).toBe(403);

    try {
      // Someone writing a script is shown what they may post to, and how.
      await page.goto('/automations/new');
      await page.getByText('What the script is called with, and what it may do').click();
      await expect(page.locator('.contract')).toContainText(`actions.post('${name}', "hello")`);
      await expect(page.locator('.contract')).toContainText('posts to hooks.example.invalid');

      const tag = `e2e-post-${stamp}`;
      const auto = await register(page, {
        name: `posts ${stamp}`, kind: 'event', enabled: false, triggers: ['document.created'],
        scope: { tags: [tag] },
        script: `export default function ({ doc, actions }) { actions.post('${name}', doc.title + ' arrived') }`,
      });
      await createDoc(page, `Posted ${stamp}`, [tag]);

      await page.goto(`/automations/${auto.id}`);
      await page.getByRole('button', { name: 'Try it on every page in its scope' }).click();
      const tried = page.locator('.try');
      await expect(tried.locator('.summary')).toHaveText('Tried on 1 page in its scope as document.created: 1 action it would do.');
      await expect(tried.locator('.outcomes')).toContainText(`would do post to ${name}`);
      await tried.locator('summary', { hasText: 'What it sends' }).click();
      await expect(tried.locator('.outcomes pre')).toContainText(`"text": "Posted ${stamp} arrived"`);
    } finally {
      await page.request.delete(`/api/manage/connections/${name}`, { headers: manage });
      await page.request.put('/api/manage/automations/capabilities', {
        headers: manage, data: { connections: before.capabilities.connections },
      });
    }
    assertClean();
  });
});

/** What an automation keeps between runs (adr/0029): shown on its page after
 *  a run remembers something, and forgotten when its owner asks. */
test.describe('What an automation keeps', () => {
  test('a run remembers, the page shows it, and its owner forgets it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const made = await page.request.post('/api/automations', {
      data: {
        name: `keeps ${stamp}`, kind: 'schedule', enabled: false, schedule: '0 9 * * *', timezone: 'UTC',
        script: "export default function ({ state, actions }) { actions.remember('cursor', (state.cursor || 0) + 5); actions.add('runs', 1) }",
      },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    const id = (await made.json()).automation.id;
    try {
      // Tried, it says what it would remember, and keeps nothing.
      await page.goto(`/automations/${id}`);
      await page.getByRole('button', { name: 'Try a tick' }).click();
      await expect(page.locator('.try')).toContainText('remember cursor = 5');
      await expect(page.getByRole('heading', { name: 'What it keeps' })).toHaveCount(0);

      for (let i = 0; i < 2; i++) expect((await page.request.post(`/api/automations/${id}/run`, { data: {} })).ok()).toBeTruthy();
      await page.reload();
      const kept = page.locator('section', { has: page.getByRole('heading', { name: 'What it keeps' }) });
      await expect(kept).toContainText('cursor');
      await expect(kept.locator('li', { hasText: 'cursor' })).toContainText('10');
      await expect(kept.locator('li', { hasText: 'runs' })).toContainText('2');

      await kept.getByRole('button', { name: 'Forget cursor' }).click();
      await page.getByRole('dialog').getByRole('button', { name: 'Forget' }).click();
      await expect(kept.locator('li', { hasText: 'cursor' })).toHaveCount(0);
      await kept.getByRole('button', { name: 'Forget everything' }).click();
      await page.getByRole('dialog').getByRole('button', { name: 'Forget' }).click();
      await expect(page.getByRole('heading', { name: 'What it keeps' })).toHaveCount(0);
      assertClean();
    } finally {
      await page.request.delete(`/api/automations/${id}`);
    }
  });
});

/** A step can run later (adr/0031): what waits shows on the automation's
 *  page, switching it off warns, it can be tried now, and cancelled. */
test.describe('What waits to run later', () => {
  test('a run asks for later, the page lists it, warns before switching off, and cancels it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    const made = await page.request.post('/api/automations', {
      data: {
        name: `later ${stamp}`, kind: 'schedule', enabled: true, schedule: '0 3 1 1 *', timezone: 'UTC',
        script: "export default function ({ event, actions }) { if (event.type === 'later') { actions.log('checked ' + event.then.who); return } actions.later('2h', { who: 'nino' }, { key: 'check-in' }) }",
      },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    const id = (await made.json()).automation.id;
    try {
      expect((await page.request.post(`/api/automations/${id}/run`, { data: {} })).ok()).toBeTruthy();
      await page.goto(`/automations/${id}`);
      const waiting = page.locator('section', { has: page.getByRole('heading', { name: 'Waiting' }) });
      await expect(waiting).toContainText('check-in');
      await expect(waiting).toContainText('{"who":"nino"}');

      // Tried now, as if its time had come.
      await page.getByRole('button', { name: 'Try it later…' }).click();
      await page.getByLabel(/What the step would be handed back/).fill('{ "who": "nino" }');
      await page.getByRole('button', { name: 'Try the later step' }).click();
      await page.locator('.try summary', { hasText: 'Log' }).click();
      await expect(page.locator('.try .logs')).toContainText('checked nino');

      // Off means dropped, and the switch says so first.
      await page.getByRole('switch', { name: `Run later ${stamp}` }).click();
      const warn = page.getByRole('dialog');
      await expect(warn).toContainText('1 step waits to run later');
      await warn.getByRole('button', { name: 'Cancel' }).first().click();

      await waiting.getByRole('button', { name: /Cancel the step due/ }).click();
      await page.getByRole('dialog').getByRole('button', { name: 'Cancel it' }).click();
      await expect(waiting).toContainText('Nothing waits now.');
      assertClean();
    } finally {
      await page.request.delete(`/api/automations/${id}`);
    }
  });
});
