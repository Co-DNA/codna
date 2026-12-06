import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { documentAction, openPasswordForm, signIn } from './helpers';

/** A page as people write one: prose with a little formatting and a link, a
 *  heading, to-dos, a quote and a command. */
const WRITING = [
  'Before tagging, run the full suite and read the **changelog** once more. Anything it links to, like [Permissions](../codna/permissions.md), should still be true.',
  '',
  '## Steps',
  '',
  '- [x] Bump the version',
  '- [ ] Write the release notes',
  '- [ ] Tell the team',
  '',
  '> Ship on a Tuesday, never on a Friday.',
  '',
  '```sh',
  'make release && make e2e',
  '```',
  '',
  'Questions go to the releases channel.',
  '',
].join('\n');

/** Opens a new page holding WRITING, in the editor. */
async function editWriting(page: Page, slug: string) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path: 'e2e', title: 'Release checklist', slug: `${slug}-${Date.now()}`, content: WRITING },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  const { document } = await res.json();
  await page.goto(`/d/${document.address}`);
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(page.locator('.cm-content')).toBeFocused();
}

/** Captures each screen for design review. Not assertions -- these exist so a
 * human (or a model) can look at the thing rather than infer it from markup. */
test.describe('screenshots', () => {
  test.use({ viewport: { width: 1280, height: 900 } });

  test('capture', async ({ page }, testInfo) => {
    const shot = (name: string) => page.screenshot({ path: `shots/${name}.png` });

    await page.goto('/login');
    await shot('01-login');

    await signIn(page);
    await shot('02-home');

    await page.goto('/d/wiki:codna/permissions');
    await page.waitForSelector('.prose h2');
    await shot('03-document');

    await page.getByRole('button', { name: 'Share', exact: true }).click();
    const shareDialog = page.getByRole('dialog', { name: /Share/ });
    // The list opens on typing or Down, never by itself.
    await shareDialog.getByRole('combobox', { name: 'Share with' }).click();
    await page.keyboard.press('ArrowDown');
    await shareDialog.getByRole('listbox').waitFor();
    await shot('04-share');
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');

    // A document with a second revision of its own, so there is a diff to
    // show. The corpus is freshly imported and every page in it is at v1; a
    // screenshot that depends on somebody having edited one is a screenshot
    // that works on one machine.
    const stamp = Date.now();
    const created = await page.request.post('/api/documents', {
      data: {
        space: 'wiki', path: 'e2e', slug: `history-${stamp}`, title: 'Deploy Runbook',
        content: '# Deploy Runbook\n\nDrain the node, then restart.\n',
      },
    });
    const { document } = await created.json();
    await page.request.patch(`/api/documents/${document.id}`, {
      data: {
        content: '# Deploy Runbook\n\nDrain the node, wait for health checks, then restart.\n',
        change_summary: 'wait for health checks before restarting',
        expected_version: document.version,
      },
    });

    await page.goto(`/d/wiki:e2e/history-${stamp}`);
    await documentAction(page, 'Activity');
    await page.getByRole('button', { name: /^Diff v/ }).first().click();
    await page.waitForSelector('#history-panel .wdiff');
    await shot('05-history');

    await page.goto('/search?q=permissions');
    await page.waitForSelector('#main .list-row');
    await shot('06-search');

    // A folder's page: its folders, then its own pages.
    await page.goto('/browse?space=wiki&path=codna');
    await page.waitForSelector('#main a[href^="/d/"]');
    // Reading a document earlier already opened the tree to it.
    const wiki = page.getByRole('treeitem', { name: 'Wiki', exact: true });
    if ((await wiki.getAttribute('aria-expanded')) !== 'true') {
      await page.getByRole('button', { name: 'Expand Wiki', includeHidden: true }).click();
    }
    await page.locator('aside .tree').first().waitFor();
    await shot('07-browse');

    await page.keyboard.press('ControlOrMeta+k');
    await page.getByRole('combobox', { name: 'Search documents' }).fill('perm');
    await page.getByRole('listbox').getByRole('option').first().waitFor();
    await shot('17-palette');
    await page.keyboard.press('Escape');

    await page.goto('/upload');
    await page.waitForSelector('.dropzone');
    await shot('10-upload');

    await page.goto('/automations');
    await page.waitForSelector('h1');
    await shot('11-automations');
    // One automation's own page: what it would do, its script and its runs.
    const first = page.locator('li.list-row a.list-row-main').first();
    if (await first.count()) {
      await first.click();
      await page.waitForSelector('pre.script');
      // Runs load after the page does; capture what a person would see once
      // they have, not the spinner.
      await page.locator('#runs').getByText('Loading…').waitFor({ state: 'detached' });
      await shot('29-automation');
    }

    await page.goto('/groups');
    await page.waitForSelector('h1');
    await shot('12-groups');

    await page.goto('/settings');
    await page.getByRole('heading', { name: 'Keyboard shortcuts' }).waitFor();
    await shot('18-settings');

    await page.goto('/automations/new');
    await page.locator('.cm-content').waitFor();
    await shot('20-automation-form');

    // The sidebar's two menus, open.
    await page.goto('/');
    await page.locator('aside').getByRole('button', { name: 'New' }).click();
    await page.getByRole('menu', { name: 'Create' }).waitFor();
    await shot('21-new-menu');
    await page.keyboard.press('Escape');
    await page.locator('aside button.account').click();
    await page.getByRole('menu', { name: 'Account' }).waitFor();
    await shot('22-account-menu');
    await page.keyboard.press('Escape');

    await page.goto('/connect');
    await page.getByRole('heading', { name: 'Claude Code' }).waitFor();
    await shot('23-connect');

    await page.goto('/new?space=wiki&path=e2e');
    await page.locator('.cm-content').waitFor();
    await shot('25-new');

    // Source material, with the way from it to a wiki page.
    const raw = await (await page.request.get('/api/documents?space=raw&limit=1')).json();
    if (raw.documents.length) {
      await page.goto(`/d/${raw.documents[0].address}`);
      await page.locator('.prose').waitFor();
      await shot('26-raw-document');
    }
  });

  test('capture edit mode', async ({ page }) => {
    await signIn(page);
    const stamp = Date.now();
    await page.request.post('/api/documents', {
      data: { space: 'wiki', path: 'e2e', title: `Editing ${stamp}`, slug: `editing-${stamp}`, content: '# Editing\n\nA paragraph to edit.\n' },
    });
    await page.goto(`/d/wiki:e2e/editing-${stamp}`);
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await page.waitForSelector('.cm-content');
    await page.locator('.cm-content').fill('# Editing\n\nA paragraph being **edited**, written as it reads.\n\n- one\n- [ ] two\n');
    await page.locator('.cm-md-strong').click();
    await page.screenshot({ path: 'shots/15-edit.png' });

    // A conflict: someone else saved first.
    const created = await page.request.get(`/api/documents/by-address?address=wiki:e2e/editing-${stamp}`);
    const { document } = await created.json();
    await page.request.patch(`/api/documents/${document.id}`, {
      data: { content: '# Editing\n\nSomebody else got here first.\n', expected_version: document.version },
    });
    await page.getByRole('button', { name: 'Done' }).click();
    await page.waitForSelector('.diff');
    await page.screenshot({ path: 'shots/16-conflict.png' });
  });

  test('capture writing', async ({ page }) => {
    await signIn(page);
    await editWriting(page, 'writing');

    // The toolbar over a selection: "run the full suite", on the first line.
    await page.keyboard.press('ControlOrMeta+Home');
    for (let i = 0; i < 'Before tagging, '.length; i++) await page.keyboard.press('ArrowRight');
    for (let i = 0; i < 'run the full suite'.length; i++) await page.keyboard.press('Shift+ArrowRight');
    await page.getByRole('toolbar', { name: 'Format' }).waitFor();
    await page.screenshot({ path: 'shots/27-toolbar.png' });

    // The blocks a page is made of, after "/" on a line of its own.
    await page.keyboard.press('ControlOrMeta+End');
    await page.keyboard.press('Enter');
    await page.keyboard.type('/');
    await page.locator('.cm-editor').getByRole('listbox').waitFor();
    await page.screenshot({ path: 'shots/28-slash.png' });
  });

  test('capture inbox', async ({ page }) => {
    // As Dana, who has a link decision waiting: the owner moved a document she
    // links to.
    await page.goto('/login');
    await openPasswordForm(page);
    await page.getByLabel('Email').fill('dana@codna.local');
    await page.getByLabel('Password').fill('a-long-enough-password');
    await page.getByRole('button', { name: 'Sign in' }).click();
    await page.waitForSelector('aside button.account');

    await page.goto('/inbox');
    await page.locator('.isec, .empty-state').first().waitFor();
    await page.screenshot({ path: 'shots/09-inbox.png' });
  });

  test.describe('phone', () => {
    test.use({ viewport: { width: 390, height: 844 } });

    test('capture', async ({ page }) => {
      await signIn(page);
      await page.screenshot({ path: 'shots/m1-home.png' });
      await page.goto('/d/wiki:codna/permissions');
      await page.waitForSelector('.prose h2');
      await page.screenshot({ path: 'shots/m2-document.png' });
      await page.goto('/browse?space=wiki&path=codna');
      await page.locator('#main a[href^="/d/"]').first().waitFor();
      await page.screenshot({ path: 'shots/m3-browse.png' });
      await page.getByRole('button', { name: 'Menu', exact: true }).click();
      await expect(page.getByRole('dialog', { name: 'Navigation' })).toBeVisible();
      // Let the slide-in finish; a capture mid-animation shows half a drawer.
      await page.waitForTimeout(300);
      await page.screenshot({ path: 'shots/m4-drawer.png' });
      await page.keyboard.press('Escape');

      // Writing on a phone: the Edit button, since a tap only reads.
      await editWriting(page, 'phone');
      await page.locator('.cm-md-strong').click();
      await page.screenshot({ path: 'shots/m5-edit.png' });
    });
  });

  test('capture dark', async ({ page }) => {
    await page.emulateMedia({ colorScheme: 'dark' });
    await signIn(page);
    await page.screenshot({ path: 'shots/13-home-dark.png' });
    await page.goto('/d/wiki:codna/permissions');
    await page.waitForSelector('.prose h2');
    await page.screenshot({ path: 'shots/08-document-dark.png' });
    await page.goto('/browse?space=wiki&path=codna');
    await page.waitForSelector('#main a[href^="/d/"]');
    await page.screenshot({ path: 'shots/14-browse-dark.png' });

    // Editing, with the cursor in a bold word: its marks show, nothing else's.
    await editWriting(page, 'dark');
    await page.locator('.cm-md-strong').click();
    await page.screenshot({ path: 'shots/19-edit-dark.png' });
  });
});
