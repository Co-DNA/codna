import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, openAccountMenu, OWNER, signIn } from './helpers';

/** An agent (docs/adr/0021) is offered in the share field to the people who
 *  answer for it, is given read only, and is shown as an agent with access. */
test.describe('Sharing with an agent', () => {
  test('its responsible person shares a page with it, to read', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const stamp = Date.now();
    const token = process.env.CODNA_E2E_TOKEN;
    expect(token, 'CODNA_E2E_TOKEN must hold a management token (see `make e2e`)').toBeTruthy();
    const made = await page.request.post('/api/manage/agents', {
      headers: { Authorization: `Bearer ${token}` },
      data: { slug: `bot-${stamp}`, name: `Bot ${stamp}`, subject: `svc-${stamp}`, responsible: [OWNER.email] },
    });
    expect(made.ok(), await made.text()).toBeTruthy();

    await signIn(page);
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: `e2e/agent-${stamp}`, slug: 'faq', title: `FAQ ${stamp}`, content: '# FAQ\n' },
    });
    expect(created.ok(), await created.text()).toBeTruthy();
    const doc = (await created.json()).document as { address: string };

    await page.goto(`/d/${doc.address}`);
    await page.getByRole('button', { name: 'Share', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    const access = dialog.locator('section', { has: page.getByRole('heading', { name: 'People with access' }) });
    await expect(access).toContainText('Nobody else yet: only you can see it.');
    await dialog.getByRole('combobox', { name: 'Share with' }).fill(`Bot ${stamp}`);
    const option = dialog.getByRole('option', { name: new RegExp(`Bot ${stamp}`) });
    await expect(option).toContainText('an agent account you answer for');
    await option.click();

    // Whoever talks to it can read what it is given, and it is given read.
    await expect(dialog.getByText(/can get this page from it/)).toBeVisible();
    await expect(dialog.getByLabel('Permission').locator('option[value="write"]')).toBeDisabled();

    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    // With the AI tools, named with who answers for it.
    const row = dialog.locator('section', { has: page.getByRole('heading', { name: 'AI tools that can read it' }) })
      .locator('li').filter({ hasText: `Bot ${stamp}` });
    await expect(row).toContainText(`Bot ${stamp}, your agent`);
    await expect(row).toContainText('An agent account');
    await expect(row).toContainText('Can read');
    // No other person can read it, but it is not the owner's alone: the
    // agent account can, for whoever talks to it.
    await expect(access).not.toContainText('Nobody else yet');
    await expect(access).toContainText('No other people yet, but the agent account below can read it, and so can whoever talks to it.');
    // An agent reads; nothing makes it an editor.
    await row.getByRole('button', { name: /change .* access/ }).click();
    await expect(page.getByRole('menuitem', { name: 'Remove access' })).toBeVisible();
    await expect(page.getByRole('menuitem', { name: /Can edit/ })).toHaveCount(0);
    await page.keyboard.press('Escape');
    assertClean();
  });
});

/** Its responsible person sees what it knows on its page, views the knowledge
 *  base as it does, read only, and takes a page out of what it knows. */
test.describe('Answering for an agent', () => {
  test('its page, viewing as it, and taking a page back', async ({ page }) => {
    // Opening, as the agent, a page it cannot see is a 404 on purpose.
    const assertClean = failOnConsoleErrors(page, [/status of 404/]);
    const stamp = Date.now();
    const slug = `helper-${stamp}`;
    const name = `Helper ${stamp}`;
    const made = await page.request.post('/api/manage/agents', {
      headers: { Authorization: `Bearer ${process.env.CODNA_E2E_TOKEN}` },
      data: { slug, name, subject: `svc-h-${stamp}`, responsible: [OWNER.email] },
    });
    expect(made.ok(), await made.text()).toBeTruthy();

    await signIn(page);
    const make = async (slugPart: string, title: string) => {
      const res = await page.request.post('/api/documents', {
        data: { space: 'wiki', path: `e2e/answer-${stamp}`, slug: slugPart, title, content: `# ${title}\n\nBody of ${title}.\n` },
      });
      expect(res.ok(), await res.text()).toBeTruthy();
      return (await res.json()).document as { id: string; address: string };
    };
    const given = await make('given', `Given ${stamp}`);
    const kept = await make('kept', `Kept ${stamp}`);
    const shared = await page.request.post('/api/share', {
      data: { documents: [given.address], recipient: `agent:${slug}`, permission: 'read' },
    });
    expect(shared.ok(), await shared.text()).toBeTruthy();

    // Reached from the account menu, as someone who answers for an agent
    // account (adr/0026 renamed them; agents are automations that ask a model).
    await page.goto('/');
    const menu = await openAccountMenu(page);
    await menu.getByRole('menuitem', { name: 'Agent accounts you answer for' }).click();
    await expect(page.getByRole('heading', { name: 'Agent accounts you answer for' })).toBeVisible();
    await page.getByRole('link', { name }).click();
    await expect(page.getByRole('heading', { name })).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`/agent-accounts/${slug}$`));
    // Its old address still reaches it.
    await page.goto(`/agents/${slug}`);
    await expect(page).toHaveURL(new RegExp(`/agent-accounts/${slug}$`));
    await expect(page.getByRole('heading', { name })).toBeVisible();
    const knows = page.locator('section').filter({ has: page.getByRole('heading', { name: /What it knows/ }) });
    await expect(knows.getByRole('link', { name: `Given ${stamp}` })).toBeVisible();
    await expect(knows).toContainText('shared by');

    // Viewing as it: what it was given opens, read only; the rest does not.
    await page.getByRole('button', { name: `View as ${name}` }).click();
    const banner = page.getByRole('status').filter({ hasText: `Viewing as ${name}` });
    await expect(banner).toBeVisible();
    await page.goto(`/d/${given.address}`);
    await expect(page.locator('.prose')).toContainText(`Body of Given ${stamp}`);
    await expect(page.getByRole('button', { name: 'Share', exact: true })).toHaveCount(0);
    // As it reads the page: the agent's own get_document, not the person's.
    await page.locator('.topbar').getByRole('button', { name: 'As AI reads it' }).click();
    await expect(page.getByRole('status').filter({ hasText: `This is what ${name} receives when it reads this page.` })).toBeVisible();
    await expect(page.locator('pre.asai')).toContainText('can_edit: false');
    await expect(page.locator('pre.asai')).toContainText(`Body of Given ${stamp}`);
    await page.goto(`/d/${kept.address}`);
    await expect(page.getByRole('heading', { name: 'Not found' })).toBeVisible();
    await expect(banner).toBeVisible();

    // Back as themselves, on the agent's page, where the view is listed.
    await banner.getByRole('button', { name: 'Back to my view' }).click();
    await expect(page.getByRole('heading', { name })).toBeVisible();
    await expect(page.getByRole('status').filter({ hasText: 'Viewing as' })).toHaveCount(0);
    const viewed = page.locator('section').filter({ has: page.getByRole('heading', { name: 'Who viewed as it' }) });
    await expect(viewed).not.toContainText('Nobody');

    // Taking a page out of what it knows.
    await knows.getByRole('button', { name: `Take Given ${stamp} out` }).click();
    await page.getByRole('dialog', { name: /Take/ }).getByRole('button', { name: 'Take it out' }).click();
    await expect(knows.getByRole('link', { name: `Given ${stamp}` })).toHaveCount(0);
    await page.goto(`/d/${kept.address}`);
    await expect(page.locator('.prose')).toContainText(`Body of Kept ${stamp}`);
    assertClean();
  });
});
