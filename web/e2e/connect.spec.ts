import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, openAccountMenu, signIn } from './helpers';

/** What /api/instance says, replaced for one page: the Connect page is built
 *  only from it, so each kind of instance can be shown without restarting
 *  the server with different settings. */
async function instanceSays(page: Page, change: (body: Record<string, unknown>) => void) {
  await page.route('**/api/instance', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    change(body);
    await route.fulfill({ response: res, json: body });
  });
}

/** When /api/auth/me says this person's agent last called, replaced for one
 *  page: a real call needs an agent signed in through the identity provider.
 *  One route for the whole test, saying whatever `at` is when asked. */
async function agentLastCalled(page: Page) {
  const agent: { at: string | null } = { at: null };
  await page.route('**/api/auth/me', async (route) => {
    const at = agent.at;
    try {
      const res = await route.fetch();
      const body = await res.json();
      // Signed out, there is no one to say it of.
      if (body.user) body.user.agent_last_call_at = at;
      await route.fulfill({ response: res, json: body });
    } catch {
      // The layout and the page each ask, and the test can end on the first
      // answer: the page closes with the other still being fetched, and
      // nothing is left to read it.
      await route.fallback();
    }
  });
  return agent;
}

test.describe('Connecting an agent', () => {
  test('gives the address and a command built from what this instance says', async ({ page, context, baseURL }) => {
    const assertClean = failOnConsoleErrors(page);
    await context.grantPermissions(['clipboard-read', 'clipboard-write']);
    await signIn(page);
    await (await openAccountMenu(page)).getByRole('menuitem', { name: 'Connect an AI agent' }).click();
    await expect(page).toHaveURL(/\/connect$/);
    await expect(page.getByRole('heading', { name: 'Connect an AI agent' })).toBeVisible();

    // The test server names the dev Dex's MCP client, which has a secret.
    const address = `${baseURL}/mcp`;
    await expect(page.locator('code').filter({ hasText: address }).first()).toBeVisible();
    const command = `claude mcp add --transport http --client-id codna-mcp --client-secret --callback-port 33418 codna ${address}`;
    await expect(page.getByText(command, { exact: true })).toBeVisible();
    await expect(page.getByText(/It asks for a client secret/)).toBeVisible();

    await page.getByRole('button', { name: /^Copy command/ }).click();
    await expect(page.getByRole('button', { name: /^Copied/ })).toBeVisible();
    expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(command);
    assertClean();
  });

  test('a public client needs no secret, and the organization names the server', async ({ page }) => {
    await instanceSays(page, (body) => {
      body.org_name = 'Acme Corp';
      body.mcp = { url: 'https://acme.example/mcp', client_id: 'acme-mcp', callback_port: 33418 };
    });
    await signIn(page);
    await page.goto('/connect');
    await expect(
      page.getByText('claude mcp add --transport http --client-id acme-mcp --callback-port 33418 acme-corp https://acme.example/mcp', { exact: true }),
    ).toBeVisible();
    await expect(page.getByText(/client secret/)).toHaveCount(0);
    await expect(page.getByText(/set the client ID to/)).toContainText('acme-mcp');
    await expect(page.getByText(/Register automatically/)).toHaveCount(0);
  });

  test('a provider whose clients register themselves needs only the address', async ({ page }) => {
    await instanceSays(page, (body) => {
      body.mcp = { url: 'https://kb.example/mcp' };
    });
    await signIn(page);
    await page.goto('/connect');
    await expect(page.getByText('claude mcp add --transport http codna https://kb.example/mcp', { exact: true })).toBeVisible();
    await expect(page.getByText(/client ID/)).toHaveCount(0);
    // Claude asks how it should identify itself; registering is what works.
    await expect(page.getByText(/choose Register automatically/)).toBeVisible();
  });

  test('Claude, ChatGPT, and who on a team adds the connector', async ({ page }) => {
    await instanceSays(page, (body) => {
      body.mcp = { url: 'https://kb.example/mcp' };
    });
    await signIn(page);
    await page.goto('/connect');
    const claude = page.getByRole('region', { name: 'Claude on the web, desktop and phone' });
    await expect(claude.getByText(/Customize → Connectors/).first()).toBeVisible();
    await expect(claude.getByText(/On a Team or Enterprise plan, an Owner adds it once/)).toBeVisible();
    const chatgpt = page.getByRole('region', { name: 'ChatGPT' });
    await expect(chatgpt.getByText(/Add → Add custom MCP server/)).toBeVisible();
    await expect(chatgpt.getByText(/on Pro\s+it reads and writes/)).toBeVisible();
    const codex = page.getByRole('region', { name: 'Codex, and the ChatGPT desktop app' });
    await expect(codex.getByText('codex mcp add codna --url https://kb.example/mcp', { exact: true })).toBeVisible();
    await expect(codex.getByText(/Start a new thread/)).toBeVisible();
  });

  test('one step adds it to Claude, Cursor and VS Code, with the address filled in', async ({ page }) => {
    await instanceSays(page, (body) => {
      body.org_name = 'Acme Corp';
      body.mcp = { url: 'https://kb.example/mcp' };
    });
    await signIn(page);
    await page.goto('/connect');
    await expect(page.getByRole('link', { name: 'Add to Claude' })).toHaveAttribute(
      'href',
      'https://claude.ai/customize/connectors?modal=add-custom-connector&connectorName=Acme%20Corp&connectorUrl=https%3A%2F%2Fkb.example%2Fmcp',
    );
    // Cursor takes the address as base64 JSON; VS Code as JSON in the link.
    const cursor = await page.getByRole('link', { name: 'Add to Cursor' }).getAttribute('href');
    const config = new URL(cursor!).searchParams.get('config')!;
    expect(new URL(cursor!).searchParams.get('name')).toBe('acme-corp');
    expect(JSON.parse(Buffer.from(config, 'base64').toString())).toEqual({ url: 'https://kb.example/mcp' });
    await expect(page.getByRole('link', { name: 'Add to VS Code' })).toHaveAttribute(
      'href',
      'vscode:mcp/install?' + encodeURIComponent('{"name":"acme-corp","type":"http","url":"https://kb.example/mcp"}'),
    );
    await expect(
      page.getByText(`code --add-mcp '{"name":"acme-corp","type":"http","url":"https://kb.example/mcp"}'`, { exact: true }),
    ).toBeVisible();
  });

  test('offers the plugin for Claude Code, with the two commands this instance gives', async ({ page }) => {
    await instanceSays(page, (body) => {
      body.org_name = 'Acme Corp';
      body.mcp = { url: 'https://acme.example/mcp' };
      body.plugin = {
        name: 'codna-acme-corp',
        marketplace: 'claude plugin marketplace add https://acme.example/plugin/marketplace.json',
        install: 'claude plugin install codna-acme-corp@codna-acme-corp',
      };
    });
    await signIn(page);
    await page.goto('/connect');
    const claudeCode = page.getByRole('region', { name: 'Claude Code' });
    await expect(claudeCode.getByRole('heading', { name: 'Or install the plugin' })).toBeVisible();
    await expect(
      claudeCode.getByText('claude plugin marketplace add https://acme.example/plugin/marketplace.json', { exact: true }),
    ).toBeVisible();
    await expect(claudeCode.getByText('claude plugin install codna-acme-corp@codna-acme-corp', { exact: true })).toBeVisible();
    await expect(claudeCode.getByText(/your own Claude files a short\s+note of it in Raw, private to you/)).toBeVisible();
  });

  test('offers no plugin where the instance serves none', async ({ page }) => {
    await instanceSays(page, (body) => {
      body.mcp = { url: 'http://localhost:8080/mcp' };
      delete body.plugin;
    });
    await signIn(page);
    await page.goto('/connect');
    await expect(page.getByRole('heading', { name: 'Connect an AI agent' })).toBeVisible();
    await expect(page.getByRole('heading', { name: 'Or install the plugin' })).toHaveCount(0);
  });

  test('Cursor and VS Code get no one-step link where a client ID must be typed', async ({ page }) => {
    await instanceSays(page, (body) => {
      body.mcp = { url: 'https://acme.example/mcp', client_id: 'acme-mcp', callback_port: 33418 };
    });
    await signIn(page);
    await page.goto('/connect');
    // Neither link can carry a client ID, so neither is offered; Claude's
    // dialog still opens filled in, and the steps say where the ID goes.
    await expect(page.getByRole('link', { name: 'Add to Claude' })).toBeVisible();
    await expect(page.getByRole('link', { name: 'Add to Cursor' })).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'Add to VS Code' })).toHaveCount(0);
  });

  test('says when the agent last called, once one has', async ({ page }) => {
    const agent = await agentLastCalled(page);
    await signIn(page);
    await page.goto('/connect');
    await expect(page.getByRole('heading', { name: 'Connect an AI agent' })).toBeVisible();
    await expect(page.getByText(/Your agent is connected/)).toHaveCount(0);

    agent.at = new Date(Date.now() - 3 * 60_000).toISOString();
    await page.reload();
    await expect(page.getByText('Your agent is connected: it last called 3 minutes ago.')).toBeVisible();
  });

  test('on a narrow phone, nothing runs out of its box and no option is split', async ({ page }) => {
    // A long address with hyphens of its own: it may break, the options may not.
    await instanceSays(page, (body) => {
      body.mcp = {
        url: 'https://knowledge.acme-corporation.example/mcp',
        client_id: 'acme-knowledge-mcp',
        client_secret_required: true,
        callback_port: 33418,
      };
    });
    await signIn(page);
    await page.setViewportSize({ width: 320, height: 700 });
    await page.goto('/connect');
    const command = page.locator('code').filter({ hasText: /^claude mcp add/ });
    await expect(command).toBeVisible();

    const overflowing = await page
      .locator('code')
      .evaluateAll((els) => els.filter((e) => e.scrollWidth > e.clientWidth + 1).map((e) => e.textContent));
    expect(overflowing).toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(320);
    // A word kept whole is on one line: "--" and "client-secret" never apart.
    const kept = command.locator('.word');
    expect(await kept.allTextContents()).toEqual(
      expect.arrayContaining(['--transport', '--client-id', 'acme-knowledge-mcp', '--client-secret', '--callback-port']),
    );
    const split = await kept.evaluateAll((els) => els.filter((e) => e.getClientRects().length > 1).map((e) => e.textContent));
    expect(split).toEqual([]);
  });

  test('says so plainly when agents cannot connect', async ({ page }) => {
    await instanceSays(page, (body) => {
      delete body.mcp;
    });
    await signIn(page);
    await page.goto('/connect');
    await expect(page.getByText("Agents can't connect to this CoDNA yet")).toBeVisible();
    await expect(page.getByText(/claude mcp add/)).toHaveCount(0);
  });
});
