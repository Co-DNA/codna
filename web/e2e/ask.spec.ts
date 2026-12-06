import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

/** A script asks its automation's model (adr/0026). Management keeps a key,
 *  a budget and the switch; a person's try says the ask would go, and asks
 *  nothing: no provider is called in this spec. */
test('management keeps a model key, and a try says the ask would go', async ({ page }) => {
  const assertClean = failOnConsoleErrors(page);
  const token = process.env.CODNA_E2E_TOKEN;
  expect(token, 'CODNA_E2E_TOKEN must hold a management token (see `make e2e`)').toBeTruthy();
  const manage = { Authorization: `Bearer ${token}` };
  const stamp = Date.now();
  const into = `output:e2e/ask-${stamp}`;

  const before = (await (await page.request.get('/api/manage/model', { headers: manage })).json()).models;
  const caps = (await (await page.request.get('/api/manage/automations/capabilities', { headers: manage })).json()).capabilities;
  // A key this instance already has is left as it is.
  const hadKey = (before.keys as { provider: string }[]).some((k) => k.provider === 'gemini');
  let automationID = '';

  try {
    if (!hadKey) {
      const keyed = await page.request.put('/api/manage/model/keys/gemini', { headers: manage, data: { key: `e2e-not-a-key-${stamp}` } });
      expect(keyed.ok(), await keyed.text()).toBeTruthy();
      expect(await keyed.text()).not.toContain('e2e-not-a-key');
    }
    const set = await page.request.patch('/api/manage/model', { headers: manage, data: { budget_cents: 100 } });
    expect(set.ok(), await set.text()).toBeTruthy();
    const on = await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { model: true } });
    expect(on.ok(), await on.text()).toBeTruthy();

    await signIn(page);
    const models = (await (await page.request.get('/api/models')).json()).models;
    expect(models.on).toBe(true);
    expect(models.allowed).toContain('gemini/gemini-3.8-flash');

    const made = await page.request.post('/api/automations', {
      data: {
        name: `Asks ${stamp}`, kind: 'schedule', enabled: false, schedule: '0 9 * * *', timezone: 'Asia/Tbilisi',
        model: 'gemini/gemini-3.8-flash',
        script: `export default function ({ actions }) {
  actions.ask('Write a short report: clicks 150, yesterday 120.', { into: '${into}' })
}`,
      },
    });
    expect(made.ok(), await made.text()).toBeTruthy();
    const auto = (await made.json()).automation as { id: string; model: string };
    automationID = auto.id;
    expect(auto.model).toBe('gemini/gemini-3.8-flash');

    await page.goto(`/automations/${auto.id}`);
    await page.getByRole('button', { name: 'Try a tick' }).click();
    await expect(page.locator('.try .outcomes')).toContainText(`would do ask its model to write ${into}`);
    await expect(page.getByTestId('agent-model')).toContainText('it asks gemini/gemini-3.8-flash');
    await expect(page.locator('.back').getByRole('link', { name: 'Agents' })).toBeVisible();

    // It asks a model, so it is an agent: on Agents, beside Automations,
    // and not among the automations.
    await page.getByRole('navigation').getByRole('link', { name: 'Agents', exact: true }).click();
    await expect(page.getByRole('heading', { name: 'Agents', exact: true })).toBeVisible();
    const card = page.getByTestId('agent-card').filter({ hasText: `Asks ${stamp}` });
    await expect(card).toContainText('gemini/gemini-3.8-flash');
    await expect(card.getByTestId('latest-report')).toContainText('No report yet.');
    await expect(page.getByTestId('budget-left')).toContainText("$1.00 is left of this month's budget");
    await page.goto('/automations');
    await expect(page.locator('.list-rows').getByRole('link', { name: `Asks ${stamp}` })).toHaveCount(0);
    await expect(page.getByTestId('agents-elsewhere')).toBeVisible();

    // Its model is chosen on its form, from those allowed; the default is one.
    await page.goto(`/automations/${auto.id}/edit`);
    const choice = page.getByLabel('Model');
    await expect(choice).toHaveValue('gemini/gemini-3.8-flash');
    await choice.selectOption('');
    await page.getByRole('button', { name: 'Save' }).click();
    await expect(page.getByTestId('agent-model')).toContainText(', the default');

    // A person sees what their agents cost this month in their settings.
    await page.goto('/settings');
    await expect(page.getByTestId('own-model-use')).toContainText('None of your agents has asked a model this month.');

    // A preview asks for real. With no budget, the ask is refused before it
    // is sent, so no provider is called here, and the preview says why.
    const none = await page.request.patch('/api/manage/model', { headers: manage, data: { budget_cents: 0 } });
    expect(none.ok(), await none.text()).toBeTruthy();
    await page.goto(`/automations/${auto.id}`);
    await page.getByRole('button', { name: 'Preview with real data' }).click();
    await expect(page.locator('.try .summary')).toHaveText('Previewed as a tick: 1 refused.');
    await expect(page.locator('.try .outcomes')).toContainText('no model budget set');
    await expect(page.getByTestId('preview-answer')).toHaveCount(0);

    // A new agent starts from a script that asks.
    await page.goto('/automations/new?agent');
    await expect(page.getByRole('heading', { name: 'New agent' })).toBeVisible();
    await expect(page.getByLabel('Kind')).toHaveValue('schedule');
    await expect(page.locator('.cm-content')).toContainText('actions.ask(');
  } finally {
    if (automationID) await page.request.delete(`/api/automations/${automationID}`);
    await page.request.put('/api/manage/automations/capabilities', { headers: manage, data: { model: caps.model } });
    await page.request.patch('/api/manage/model', { headers: manage, data: { budget_cents: before.budget_cents } });
    if (!hadKey) await page.request.delete('/api/manage/model/keys/gemini', { headers: manage });
  }
  assertClean();
});
