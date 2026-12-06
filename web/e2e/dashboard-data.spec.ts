import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, signIn, signInAs } from './helpers';

/* A dashboard people work in (docs/adr/0042), beyond its own page: it hands
 * text to the clipboard and the mail app with a click, is put back where it
 * was when it is loaded again, and draws data pages other dashboards draw
 * too, changing what they keep. */

const HANDS_OFF = `<!doctype html>
<html><body>
<button id="copy">Copy the reply</button>
<a id="mail" href="mailto:dana@example.com?subject=The%20report&body=Dear%20Dana%2C&attach=%2Fetc%2Fpasswd">Mail Dana</a>
<a id="to2" href="#issue-2">Issue 2</a>
<p id="said"></p>
<p id="where"></p>
<script>
  document.getElementById('copy').addEventListener('click', () => codna.copy('Dear Dana,\\nThe report is attached.').then(
    () => { document.getElementById('said').textContent = 'copied'; },
    (err) => { document.getElementById('said').textContent = 'refused: ' + err.message; },
  ));
  const where = () => { document.getElementById('where').textContent = 'at ' + (location.hash || 'the top'); };
  addEventListener('hashchange', where);
  where();
</script>
</body></html>`;

test('a dashboard copies and opens mail with a click, and is put back where it was', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await signIn(page);
  const res = await page.request.post('/api/dashboards', {
    data: { document: `wiki:e2e/dashboards/handoff-${Date.now()}`, title: 'Replies', description: 'Replies to send.', html: HANDS_OFF },
  });
  expect(res.status(), await res.text()).toBe(201);
  const { document } = (await res.json()) as { document: { address: string } };
  await page.goto(`/d/${document.address}`);
  const frame = page.frameLocator('figure.dashboard iframe');

  // Copy: the page writes the clipboard, says so, and answers the drawing.
  await frame.locator('#copy').click();
  await expect(frame.locator('#said')).toHaveText('copied');
  await expect(page.getByText('Copied from the dashboard')).toBeVisible();
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe('Dear Dana,\nThe report is attached.');

  // A mail link is followed by the page, with only what a message needs.
  await page.evaluate(() => {
    (window as unknown as { mails: string[] }).mails = [];
    HTMLAnchorElement.prototype.click = function () { (window as unknown as { mails: string[] }).mails.push(this.href); };
  });
  await frame.locator('#mail').click();
  await expect.poll(() => page.evaluate(() => (window as unknown as { mails: string[] }).mails)).toEqual([
    'mailto:dana@example.com?subject=The%20report&body=Dear%20Dana%2C',
  ]);

  // Where it is in itself is kept, and given back when it is loaded again:
  // here, after someone typed in the page.
  await expect(frame.locator('#where')).toHaveText('at the top');
  await frame.locator('#to2').click();
  await expect(frame.locator('#where')).toHaveText('at #issue-2');
  await expect(page.locator('figure.dashboard iframe')).toHaveAttribute('data-src', /#issue-2$/);
  await page.evaluate(() => {
    const field = document.createElement('input');
    field.id = 'e2e-field';
    document.body.append(field);
    field.focus();
  });
  await expect(page.locator('figure.dashboard iframe')).toHaveAttribute('src', 'about:blank');
  await page.evaluate(() => document.getElementById('e2e-field')!.remove());
  await expect(frame.locator('#where')).toHaveText('at #issue-2');
});

const VIEW = `<!doctype html>
<html><body>
<ul id="tasks"></ul>
<p id="problems"></p>
<p id="may"></p>
<p id="said"></p>
<a id="evidence"></a>
<script>
  function draw() {
    const list = document.getElementById('tasks');
    list.replaceChildren();
    const done = codna.stateOf('issues') || {};
    const may = codna.sources.issues ? codna.sources.issues.editable : false;
    for (const task of codna.data('issues/tasks') || []) {
      const li = document.createElement('li');
      const box = document.createElement('input');
      box.type = 'checkbox';
      box.id = 'task-' + task.id;
      box.checked = done['done.' + task.id] === true;
      box.disabled = !may;
      box.addEventListener('change', () => codna.remember('done.' + task.id, box.checked ? true : null, { on: 'issues' }).then(
        () => { document.getElementById('said').textContent = 'kept ' + task.id; },
        (err) => { document.getElementById('said').textContent = 'refused: ' + err.message; },
      ));
      const label = document.createElement('label');
      label.htmlFor = box.id;
      label.textContent = task.title;
      li.append(box, label);
      list.append(li);
    }
    document.getElementById('problems').textContent = JSON.stringify(codna.problems);
    document.getElementById('may').textContent = may ? 'may change' : 'read only';
    const a = document.getElementById('evidence');
    a.href = codna.href(codna.sources.issues ? codna.sources.issues.address : 'wiki:none');
    a.textContent = a.href;
  }
  addEventListener('codna:state', draw);
  draw();
</script>
</body></html>`;

async function publishData(page: Page, address: string, tasks: { id: number; title: string }[]) {
  const res = await page.request.post('/api/dashboards', {
    data: { document: address, title: 'Issues', description: 'The team’s open tasks.', data: { tasks } },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return ((await res.json()) as { document: { id: string; address: string }; drawing: unknown }).document;
}

test('a publisher is shown a link their drawing was not published to draw, and names it from the page', async ({ page }) => {
  await signIn(page);
  const n = Date.now();
  const issues = await publishData(page, `output:e2e/data/named-${n}`, [{ id: 1, title: 'Write the report' }, { id: 2, title: 'Send the invoice' }]);
  // The link is written into the page, which names nothing: a data page is
  // named by whoever publishes the drawing, not by a link being there.
  const res = await page.request.post('/api/dashboards', {
    data: {
      document: `wiki:e2e/dashboards/named-${n}`, title: 'A view', html: VIEW,
      description: `The tasks.\n\n![A view](named-${n}.files/dashboard.html)\n\n## Data\n\n[issues](../../../output/e2e/data/named-${n}.md)\n`,
    },
  });
  expect(res.status(), await res.text()).toBe(201);
  const view = ((await res.json()) as { document: { address: string }; unnamed?: string[] });
  expect(view.unnamed).toEqual(['issues']);

  await page.goto(`/d/${view.document.address}`);
  const frame = page.frameLocator('figure.dashboard iframe');
  await expect(frame.locator('#problems')).toHaveText(/^\{"issues":"it was not given to this drawing: /);
  await expect(frame.locator('#tasks li')).toHaveCount(0);

  // Said under the drawing, with where the link leads: its title and address.
  const note = page.locator('.dashboard-unnamed');
  await expect(note).toContainText('was not published to draw issues. The link leads to');
  await expect(note).toContainText('Issues');
  await expect(note).toContainText(issues.address);

  // Named with a click, after being asked.
  await note.getByRole('button', { name: 'Draw issues' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText(issues.address);
  await dialog.getByRole('button', { name: 'Draw it' }).click();
  await expect(frame.locator('#tasks li')).toHaveCount(2);
  await expect(frame.locator('#problems')).toHaveText('{}');
  await expect(page.locator('.dashboard-unnamed')).toHaveCount(0);
});

test('two people draw one data page: its ticks are shared, and new numbers arrive while it is open', async ({ page, browser }) => {
  await signIn(page);
  const n = Date.now();
  const issues = await publishData(page, `output:e2e/data/issues-${n}`, [
    { id: 1, title: 'Write the report' }, { id: 2, title: 'Send the invoice' },
  ]);
  const res = await page.request.post('/api/dashboards', {
    data: {
      document: `wiki:e2e/dashboards/view-${n}`, title: 'My view', description: 'The tasks, my way.',
      html: VIEW, sources: { issues: issues.address },
    },
  });
  expect(res.status(), await res.text()).toBe(201);
  const view = ((await res.json()) as { document: { id: string; address: string; content: string } }).document;
  expect(view.content).toContain('## Data\n\n[issues](');

  await page.goto(`/d/${view.address}`);
  const mine = page.frameLocator('figure.dashboard iframe');
  await expect(mine.locator('#tasks li')).toHaveCount(2);
  await expect(mine.locator('#may')).toHaveText('may change');
  await expect(mine.locator('#problems')).toHaveText('{}');
  await expect(mine.locator('#evidence')).toHaveText(new RegExp(`/d/${issues.address.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}$`));

  // A tick is kept by the data page, not by this view of it.
  await mine.locator('#task-1').check();
  await expect(mine.locator('#said')).toHaveText('kept 1');
  const kept = async (id: string) => ((await (await page.request.get(`/api/documents/${id}/state`)).json()) as { state: Record<string, unknown> }).state;
  expect(await kept(issues.id)).toEqual({ 'done.1': true });
  expect(await kept(view.id)).toEqual({});
  // The data page says what it keeps, though it shows no dashboard.
  const data = await page.context().newPage();
  await data.goto(`/d/${issues.address}`);
  await expect(data.locator('details.kept-state summary')).toContainText('1 value');
  await data.close();

  // Someone the view is shared with, but not the data, is given none of it.
  await page.request.post('/api/share', { data: { documents: [view.address], recipient: DANA.email, permission: 'read' } });
  const ctx = await browser.newContext();
  const dana = await ctx.newPage();
  await signInAs(dana, DANA);
  await dana.goto(`/d/${view.address}`);
  const theirs = dana.frameLocator('figure.dashboard iframe');
  await expect(theirs.locator('#problems')).toHaveText(/^\{"issues":"it was not given to this drawing: /);
  await expect(theirs.locator('#tasks li')).toHaveCount(0);

  // Given the data page to read, they see it and its ticks, and change nothing.
  const shared = await page.request.post('/api/share', { data: { documents: [issues.address], recipient: DANA.email, permission: 'read' } });
  expect(shared.ok(), await shared.text()).toBeTruthy();
  await dana.reload();
  await expect(theirs.locator('#tasks li')).toHaveCount(2);
  await expect(theirs.locator('#task-1')).toBeChecked();
  await expect(theirs.locator('#task-2')).toBeDisabled();
  await expect(theirs.locator('#may')).toHaveText('read only');
  const refused = await dana.request.post(`/api/documents/${view.id}/state`, {
    data: { changes: [{ key: 'done.2', value: true }], drawing: 'dashboard.html', on: 'issues' },
  });
  expect(refused.status()).toBe(403);

  // The owner's next tick reaches their open drawing, without a reload.
  await mine.locator('#task-2').check();
  await expect(mine.locator('#said')).toHaveText('kept 2');
  await expect(theirs.locator('#task-2')).toBeChecked();

  // New numbers in the data page load both drawings again, ticks and all.
  await publishData(page, issues.address, [
    { id: 1, title: 'Write the report' }, { id: 2, title: 'Send the invoice' }, { id: 3, title: 'Book the room' },
  ]);
  await expect(mine.locator('#tasks li')).toHaveCount(3);
  await expect(theirs.locator('#tasks li')).toHaveCount(3);
  await expect(mine.locator('#task-1')).toBeChecked();
  await expect(mine.locator('#task-3')).not.toBeChecked();
  await ctx.close();
});
