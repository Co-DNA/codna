import { expect, test } from './fixtures/test';
import { DANA, signIn, signInAs } from './helpers';

/* A dashboard keeps what people change in it (docs/adr/0042): a drawing asks
 * the page around it to remember a value, the page asks the API as the
 * person looking, and the change is there after a reload, for the next
 * person, and in the drawings already open. */

const TASKS = `<!doctype html>
<html><head><title>Tasks</title></head><body>
<ul id="tasks"></ul>
<p id="votes"></p>
<button id="vote">Vote</button>
<p id="said"></p>
<p id="may"></p>
<script>
  const list = document.getElementById('tasks');
  function draw() {
    const state = codna.state;
    list.replaceChildren();
    for (const task of codna.data('tasks')) {
      const li = document.createElement('li');
      const box = document.createElement('input');
      box.type = 'checkbox';
      box.id = 'task-' + task.id;
      box.checked = state['done.' + task.id] === true;
      box.disabled = !codna.page.editable;
      box.addEventListener('change', () => {
        codna.remember('done.' + task.id, box.checked ? true : null).then(
          () => { document.getElementById('said').textContent = 'kept ' + task.id; },
          (err) => { document.getElementById('said').textContent = 'refused: ' + err.message; box.checked = !box.checked; },
        );
      });
      const label = document.createElement('label');
      label.htmlFor = box.id;
      label.textContent = task.title + (codna.changed['done.' + task.id] ? ' (' + codna.changed['done.' + task.id].by + ')' : '');
      li.append(box, label);
      list.append(li);
    }
    document.getElementById('votes').textContent = 'votes ' + (state.votes || 0);
    document.getElementById('may').textContent = codna.page.editable ? 'may change' : 'read only';
  }
  document.getElementById('vote').addEventListener('click', () => codna.add('votes', 1).then(
    (n) => { document.getElementById('said').textContent = 'votes now ' + n; },
    (err) => { document.getElementById('said').textContent = 'refused: ' + err.message; },
  ));
  window.addEventListener('codna:state', draw);
  draw();
</script>
</body></html>`;

async function publish(page: import('@playwright/test').Page, slug: string) {
  const res = await page.request.post('/api/dashboards', {
    data: {
      document: `wiki:e2e/dashboards/${slug}`, title: 'Tasks',
      description: 'The tasks of the week.',
      html: TASKS,
      data: { tasks: [{ id: 1, title: 'Write the report' }, { id: 2, title: 'Send the invoice' }] },
    },
  });
  expect(res.status(), await res.text()).toBe(201);
  return ((await res.json()) as { document: { id: string; address: string; version: number } }).document;
}

test('a tick made in a dashboard is kept, with who made it, and is no version of the page', async ({ page }) => {
  await signIn(page);
  const doc = await publish(page, `tasks-${Date.now()}`);

  await page.goto(`/d/${doc.address}`);
  const frame = page.frameLocator('figure.dashboard iframe');
  await expect(frame.locator('#may')).toHaveText('may change');
  await expect(frame.locator('#task-1')).not.toBeChecked();
  // Nothing kept yet, so nothing to show of it.
  await expect(page.locator('details.kept-state')).toHaveCount(0);

  await frame.locator('#task-1').check();
  await expect(frame.locator('#said')).toHaveText('kept 1');
  await frame.locator('#vote').click();
  await expect(frame.locator('#said')).toHaveText('votes now 1');
  await frame.locator('#vote').click();
  await expect(frame.locator('#votes')).toHaveText('votes 2');

  // It is the API's, not the tab's: there after a reload.
  await page.reload();
  await expect(frame.locator('#task-1')).toBeChecked();
  await expect(frame.locator('#task-2')).not.toBeChecked();
  await expect(frame.locator('#votes')).toHaveText('votes 2');

  const state = (await (await page.request.get(`/api/documents/${doc.id}/state`)).json()) as {
    state: Record<string, unknown>; changed: Record<string, { by: string }>; editable: boolean;
  };
  expect(state.state).toEqual({ 'done.1': true, votes: 2 });
  expect(state.changed['done.1'].by).not.toBe('');
  expect(state.editable).toBe(true);

  // No version of the page was made.
  const after = (await (await page.request.get(`/api/documents/${doc.id}`)).json()) as { document: { version: number } };
  expect(after.document.version).toBe(doc.version);

  // The page shows what it keeps, folded away, and its editor can forget a key.
  const kept = page.locator('details.kept-state');
  await expect(kept.locator('summary')).toContainText('2 values');
  await kept.locator('summary').click();
  await expect(kept.locator('li')).toHaveCount(2);
  await kept.getByRole('button', { name: 'Forget done.1' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Forget' }).click();
  await expect(kept.locator('li')).toHaveCount(1);
  // The drawing that is open hears it, without a reload.
  await expect(frame.locator('#task-1')).not.toBeChecked();
});

test('a drawing whose publisher lost the page is not run, until someone who edits the page publishes it as theirs', async ({ page, browser }) => {
  await signIn(page);
  const doc = await publish(page, `orphan-${Date.now()}`);
  // Dana is let in to edit, and publishes the drawing the page then shows.
  let res = await page.request.post('/api/share', { data: { documents: [doc.address], recipient: DANA.email, permission: 'write' } });
  expect(res.ok(), await res.text()).toBeTruthy();
  const ctx = await browser.newContext();
  const dana = await ctx.newPage();
  await signInAs(dana, DANA);
  res = await dana.request.post('/api/dashboards', { data: { document: doc.address, html: '<p id="hers">Dana’s drawing</p>' } });
  expect(res.ok(), await res.text()).toBeTruthy();
  await ctx.close();

  await page.goto(`/d/${doc.address}`);
  const frame = page.frameLocator('figure.dashboard iframe');
  await expect(frame.locator('#hers')).toHaveText('Dana’s drawing');
  await expect(page.locator('.dashboard-held')).toHaveCount(0);

  // She loses the page: her drawing is not run on it for anyone.
  res = await page.request.delete(`/api/documents/${doc.id}/access?principal=${encodeURIComponent(DANA.email)}`);
  expect(res.ok(), await res.text()).toBeTruthy();
  await page.reload();
  await expect(frame.locator('body')).toContainText('This dashboard is not drawn');
  await expect(frame.locator('#hers')).toHaveCount(0);
  await expect(page.locator('.dashboard-held')).toContainText('can no longer read this page');

  // The owner takes it: the same drawing, now theirs, runs again.
  await page.getByRole('button', { name: 'Publish it as mine' }).click();
  await expect(frame.locator('#hers')).toHaveText('Dana’s drawing');
  await expect(page.locator('.dashboard-held')).toHaveCount(0);
});

test('a reader sees what a dashboard keeps and changes nothing; an editor’s tick reaches them live', async ({ page, browser }) => {
  await signIn(page);
  const doc = await publish(page, `shared-${Date.now()}`);
  const shared = await page.request.post('/api/share', { data: { documents: [doc.address], recipient: DANA.email, permission: 'read' } });
  expect(shared.ok(), await shared.text()).toBeTruthy();

  const ctx = await browser.newContext();
  const dana = await ctx.newPage();
  await signInAs(dana, DANA);
  await dana.goto(`/d/${doc.address}`);
  const theirs = dana.frameLocator('figure.dashboard iframe');
  await expect(theirs.locator('#may')).toHaveText('read only');
  await expect(theirs.locator('#task-2')).toBeDisabled();
  await expect(theirs.locator('#task-2')).not.toBeChecked();

  // A drawing that asks anyway is refused by the API, whatever it shows.
  const drawn = dana.frames().find((f) => f.url().includes('/api/dashboards/'))!;
  const refused = await drawn.evaluate(() =>
    (window as unknown as { codna: { remember: (k: string, v: unknown) => Promise<unknown> } }).codna
      .remember('done.2', true).then(() => 'kept', (err: Error) => err.message));
  expect(refused).not.toBe('kept');
  const direct = await dana.request.post(`/api/documents/${doc.id}/state`, { data: { changes: [{ key: 'done.2', value: true }] } });
  expect(direct.status()).toBe(403);

  // The owner ticks it in their own tab; the reader's open drawing hears it.
  await page.goto(`/d/${doc.address}`);
  const mine = page.frameLocator('figure.dashboard iframe');
  await mine.locator('#task-2').check();
  await expect(mine.locator('#said')).toHaveText('kept 2');
  await expect(theirs.locator('#task-2')).toBeChecked();
  await ctx.close();
});
