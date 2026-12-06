import { expect, test } from './fixtures/test';
import { OWNER, failOnConsoleErrors, signIn } from './helpers';

/** Sources (adr/0025): a connection a script reads before it runs. Made on
 *  the Connections page, and tried without being read: a dry run says what
 *  each input would read, and reads nothing. */
test.describe('Sources read before a run', () => {
  test('a source is made, and a try says what the script would read', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const token = process.env.CODNA_E2E_TOKEN;
    expect(token, 'CODNA_E2E_TOKEN must hold a management token (see `make e2e`)').toBeTruthy();
    const manage = { Authorization: `Bearer ${token}` };
    const stamp = Date.now();
    const name = `ads-${stamp}`;
    const policy = (await (await page.request.get('/api/manage/connection-policy', { headers: manage })).json()).policy;
    const caps = (await (await page.request.get('/api/manage/automations/capabilities', { headers: manage })).json()).capabilities;
    let automationID = '';

    try {
      await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: true, hosts: [] } });
      await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: true } });
      await signIn(page);
      await page.goto('/connections');
      await page.getByRole('button', { name: 'New connection' }).click();
      const form = page.getByRole('form', { name: 'New connection' });
      await form.getByRole('radio', { name: 'An API' }).check();
      await form.getByLabel('Name').fill(name);
      // A name that never resolves: nothing is read in this spec.
      await form.getByLabel('Address', { exact: true }).fill('https://ads.example.invalid/v1');
      await form.getByLabel(/^Token\b/).fill('Bearer e2e-secret');
      await form.locator('summary', { hasText: 'Advanced' }).click();
      await expect(form.getByLabel('Example read')).toBeVisible();
      await form.getByRole('button', { name: 'Make it' }).click();

      const card = page.locator('section', { hasText: 'Yours' }).locator('li.list-row').filter({ hasText: name });
      await expect(card).toContainText('reads from ads.example.invalid');
      await expect(card).toContainText(`source('${name}', { path: '/…', query: { … } })`);

      // A script that reads it, tried as a tick: it says what it would read.
      const made = await page.request.post('/api/automations', {
        data: {
          name: `reads ${stamp}`, kind: 'schedule', enabled: false, schedule: '0 9 * * *', timezone: 'Asia/Tbilisi',
          script: `export function inputs({ event }) {
  return { ads: source('${name}', { path: '/stats', query: { day: event.at.slice(0, 10) } }) }
}
export default function ({ inputs, actions }) {
  actions.log(inputs.ads.error ? 'no data: ' + inputs.ads.error : 'clicks ' + inputs.ads.data.clicks)
}`,
        },
      });
      expect(made.ok(), await made.text()).toBeTruthy();
      automationID = (await made.json()).automation.id;
      await page.goto(`/automations/${automationID}`);
      await page.getByRole('button', { name: 'Try a tick' }).click();
      const tried = page.locator('.try');
      await expect(tried.locator('.reads')).toContainText(`inputs.ads: a dry run reads nothing; it would read ${OWNER.email}/${name}`);
      await tried.locator('summary', { hasText: 'Log' }).click();
      await expect(tried.locator('.logs')).toContainText('no data: a dry run reads nothing');
    } finally {
      if (automationID) await page.request.delete(`/api/automations/${automationID}`);
      const left = await (await page.request.get('/api/connections')).json().catch(() => ({ own: [] }));
      for (const c of (left.own ?? []) as { id: string; name: string }[]) {
        if (c.name === name) await page.request.delete(`/api/connections/${c.id}`);
      }
      await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: policy.members, hosts: policy.hosts } });
      await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: caps.connections } });
    }
    assertClean();
  });

  test('a source its owner lets scripts write to is called, and a try shows the call', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const manage = { Authorization: `Bearer ${process.env.CODNA_E2E_TOKEN}` };
    const stamp = Date.now();
    const name = `crm-${stamp}`;
    const policy = (await (await page.request.get('/api/manage/connection-policy', { headers: manage })).json()).policy;
    const caps = (await (await page.request.get('/api/manage/automations/capabilities', { headers: manage })).json()).capabilities;
    let automationID = '';

    try {
      await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: true, hosts: [] } });
      await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: true } });
      await signIn(page);
      await page.goto('/connections');
      await page.getByRole('button', { name: 'New connection' }).click();
      const form = page.getByRole('form', { name: 'New connection' });
      await form.getByRole('radio', { name: 'An API' }).check();
      await form.getByLabel('Name').fill(name);
      // A name that never resolves: nothing is called in this spec.
      await form.getByLabel('Address', { exact: true }).fill('https://crm.example.invalid/v3');
      await form.getByLabel(/^Token\b/).fill('Bearer e2e-secret');
      await form.locator('summary', { hasText: 'Advanced' }).click();
      await form.getByLabel('PATCH').check();
      await form.getByLabel('Plain headers').fill('Crm-Version: 2');
      await form.getByRole('button', { name: 'Make it' }).click();

      const card = page.locator('section', { hasText: 'Yours' }).locator('li.list-row').filter({ hasText: name });
      await expect(card).toContainText('Scripts may send PATCH');
      await expect(card).toContainText('and Crm-Version');
      await expect(card).toContainText(`actions.call('${name}', { method: 'PATCH'`);

      const made = await page.request.post('/api/automations', {
        data: {
          name: `calls ${stamp}`, kind: 'schedule', enabled: false, schedule: '0 9 * * *', timezone: 'Asia/Tbilisi',
          script: `export default function ({ event, actions }) {
  if (event.type === 'call.answered') {
    actions.call('${name}', { method: 'PATCH', path: '/deals/' + event.then.deal, body: { stage: event.answer.data.stage } })
    return
  }
  actions.call('${name}', { method: 'PATCH', path: '/deals/7', body: { stage: 'won' } }, { then: { deal: 9 } })
  actions.call('${name}', { method: 'DELETE', path: '/deals/7' })
}`,
        },
      });
      expect(made.ok(), await made.text()).toBeTruthy();
      automationID = (await made.json()).automation.id;
      await page.goto(`/automations/${automationID}`);
      await page.getByRole('button', { name: 'Try a tick' }).click();
      const tried = page.locator('.try');
      await expect(tried).toContainText(`call PATCH ${name}/deals/7, then its answer runs the next step`);
      await expect(tried).toContainText(`does not let scripts send "DELETE"; its owner allows PATCH`);

      // Its next step, tried on an answer given (adr/0030).
      await page.getByRole('button', { name: 'Try it on an answer…' }).click();
      await page.getByLabel("A call's answer, as its next step is given it").fill('{ "status": 200, "data": { "stage": "invoiced" } }');
      await page.getByLabel(/What the call asked to be handed back/).fill('{ "deal": 9 }');
      await page.getByRole('button', { name: 'Try the next step' }).click();
      await expect(tried).toContainText(`call PATCH ${name}/deals/9`);
    } finally {
      if (automationID) await page.request.delete(`/api/automations/${automationID}`);
      const left = await (await page.request.get('/api/connections')).json().catch(() => ({ own: [] }));
      for (const c of (left.own ?? []) as { id: string; name: string }[]) {
        if (c.name === name) await page.request.delete(`/api/connections/${c.id}`);
      }
      await page.request.patch('/api/manage/connection-policy', { headers: manage, data: { members: policy.members, hosts: policy.hosts } });
      await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { connections: caps.connections } });
    }
    assertClean();
  });
});
