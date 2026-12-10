import { expect, test } from './fixtures/test';
import { createPerson, documentAction, OWNER, failOnConsoleErrors, openAccountMenu, openPasswordForm, signIn } from './helpers';

test.describe('CoDNA UI', () => {
  test('signs in and shows the knowledge base', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);

    await page.goto('/');
    // Unauthenticated visitors are sent to sign in.
    await expect(page).toHaveURL(/\/login$/);

    await openPasswordForm(page);
    await page.getByLabel('Email').fill(OWNER.email);
    await page.getByLabel('Password').fill(OWNER.password);
    await page.getByRole('button', { name: 'Sign in' }).click();

    await expect(page).toHaveURL(/\/$/);
    await expect(page.getByRole('heading', { name: 'Recently updated' })).toBeVisible();
    // Who is signed in heads the account menu, from the workspace row.
    await page.locator('aside button.account').click();
    await expect(page.getByRole('menu', { name: 'Account' }).getByText(OWNER.email)).toBeVisible();
    await page.keyboard.press('Escape');
    // Something to read, and one place to start something new.
    await expect(page.locator('#main a[href^="/d/"]').first()).toBeVisible();
    await expect(page.locator('aside').getByRole('button', { name: 'New' })).toBeVisible();
    assertClean();
  });

  test('rejects a wrong password without leaving the page', async ({ page }) => {
    await page.goto('/login');
    await openPasswordForm(page);
    await page.getByLabel('Email').fill(OWNER.email);
    await page.getByLabel('Password').fill('definitely-not-the-password');
    await page.getByRole('button', { name: 'Sign in' }).click();

    await expect(page.getByText(/Incorrect email or password/i)).toBeVisible();
    await expect(page).toHaveURL(/\/login$/);
  });

  test('a link opened signed out ends at its page after signing in', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);

    // As from Slack or an email: straight to a page, with nobody signed in.
    await page.goto('/d/wiki:codna/overview');
    await expect(page).toHaveURL(/\/login\?return=%2Fd%2Fwiki%3Acodna%2Foverview$/);

    await openPasswordForm(page);
    await page.getByLabel('Email').fill(OWNER.email);
    await page.getByLabel('Password').fill(OWNER.password);
    await page.getByRole('button', { name: 'Sign in' }).click();

    await expect(page).toHaveURL(/\/d\/wiki:codna\/overview$/);
    await expect(page.getByRole('heading', { name: /Overview/i })).toBeVisible();

    // Signing out is not being turned away: the next sign-in starts at Home.
    await (await openAccountMenu(page)).getByRole('menuitem', { name: 'Sign out' }).click();
    await expect(page).toHaveURL(/\/login$/);
    assertClean();
  });

  test('the single sign-on link carries the page along', async ({ page }) => {
    await page.route('**/version', async (route) => {
      const response = await route.fetch();
      await route.fulfill({ response, json: { ...(await response.json()), sso: true } });
    });
    await page.goto('/browse?space=wiki&path=codna');
    const sso = page.getByRole('link', { name: /^Continue with .*sign-in$/ });
    await expect(sso).toHaveAttribute('href', '/auth/sso?return=%2Fbrowse%3Fspace%3Dwiki%26path%3Dcodna');

    // Somewhere else is not a page to come back to.
    await page.goto('/login?return=' + encodeURIComponent('//evil.test/x'));
    await expect(sso).toHaveAttribute('href', '/auth/sso');
  });

  test('reads a document and follows an internal link', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    await page.goto('/d/wiki:codna/overview');
    await expect(page.getByRole('heading', { name: /Overview/i })).toBeVisible();

    // Markdown rendered, not shown as source.
    await expect(page.locator('.prose h2').first()).toBeVisible();

    // Internal links must stay in the app rather than 404 on a .md path.
    const internal = page.locator('.prose a[data-internal="true"]').first();
    await expect(internal).toBeVisible();
    const href = await internal.getAttribute('href');
    expect(href).toMatch(/^\/d\/wiki:/);

    await internal.click();
    await expect(page).toHaveURL(/\/d\/wiki:codna\//);
    await expect(page.locator('.prose')).toBeVisible();
    assertClean();
  });

  test('searches and opens a result', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    // Search starts in the palette; its last row hands the query to the
    // full results page.
    await page.locator('aside').getByRole('button', { name: /Search/ }).click();
    await page.getByRole('combobox', { name: 'Search documents' }).fill('permissions');
    await page.getByRole('option', { name: /Search for “permissions”/ }).click();

    await expect(page).toHaveURL(/\/search\?q=permissions/);
    const hits = page.locator('#main .list-row');
    await expect(hits.first()).toBeVisible();

    await hits.first().click();
    await expect(page.locator('.prose')).toBeVisible();
    assertClean();
  });

  test('shows backlinks on a linked-to document', async ({ page }) => {
    await signIn(page);
    await page.goto('/d/wiki:codna/permissions');
    await expect(page.getByRole('heading', { name: 'Linked from' })).toBeVisible();
  });

  test('a missing document does not reveal whether it exists', async ({ page }) => {
    await signIn(page);
    await page.goto('/d/wiki:codna/no-such-document');
    await expect(page.getByRole('heading', { name: 'Not found' })).toBeVisible();
    // Short patterns on purpose: the copy wraps across lines in the template,
    // and a regex spanning the break will not match the normalised text.
    await expect(page.getByText(/may not exist/i)).toBeVisible();
    await expect(page.getByText(/private to someone else/i)).toBeVisible();
  });

  test('sharing offers what a page links to, unticked, before granting anything', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    // Its own documents rather than the dev corpus. Hardcoding an address
    // from shared data is how this test broke: somebody moved the page it
    // pointed at, and the failure looked like a UI bug.
    const stamp = Date.now();
    const linked = await page.request.post('/api/documents', {
      data: {
        space: 'wiki', path: 'e2e', title: `Linked ${stamp}`, slug: `linked-${stamp}`,
        content: '# Linked\n\nA document worth sharing alongside.\n',
      },
    });
    expect(linked.ok()).toBeTruthy();

    const root = await page.request.post('/api/documents', {
      data: {
        space: 'wiki', path: 'e2e', title: `Root ${stamp}`, slug: `root-${stamp}`,
        content: `# Root\n\nSee [the linked page](./linked-${stamp}.md).\n`,
      },
    });
    expect(root.ok()).toBeTruthy();

    await createPerson(page.request, {
      email: `preview-${stamp}@codna.test`, name: 'Preview Target', password: 'a-long-enough-password',
    });

    // Links resolve through the outbox, so the suggestion is not there the
    // instant the document is written -- and with nothing to suggest, Share
    // would share at once. Wait until the link is known.
    const linkedId = (await linked.json()).document.id;
    await expect(async () => {
      const res = await page.request.get(`/api/documents/${linkedId}/backlinks`);
      expect((await res.json()).backlinks.length).toBeGreaterThan(0);
    }).toPass({ timeout: 15000 });

    await page.goto(`/d/wiki:e2e/root-${stamp}`);
    await page.getByRole('button', { name: 'Share', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    await dialog.getByRole('combobox', { name: 'Share with' }).fill(`preview-${stamp}@codna.test`);
    await dialog.getByRole('button', { name: 'Share', exact: true }).click();

    // The suggestions are the differentiating feature; they must appear, and
    // must start unticked so nothing is shared by accident.
    const offered = dialog.locator('section', { has: page.getByRole('heading', { name: /Linked pages .* cannot open yet/ }) });
    const chips = offered.locator('label');
    const boxes = offered.getByRole('checkbox');
    await expect(chips.first()).toBeVisible();
    await expect(chips.first()).toContainText(`wiki:e2e/linked-${stamp}`);
    for (const box of await boxes.all()) {
      await expect(box).not.toBeChecked();
    }
    await expect(dialog.getByRole('button', { name: 'Share this page only' })).toBeVisible();
    await expect(dialog.getByRole('button', { name: 'Share it too' })).toBeVisible();
    // Ticking one says how many will be shared.
    await chips.first().click();
    await expect(boxes.first()).toBeChecked();
    await expect(dialog.getByRole('button', { name: 'Share 2 pages' })).toBeVisible();
    await chips.first().click();
    await expect(boxes.first()).not.toBeChecked();
    // Nothing is granted until then.
    const access = await (await page.request.get(`/api/documents/${(await root.json()).document.id}/access`)).json();
    expect(access.access).toHaveLength(0);
    assertClean();
  });

  test('history lists revisions', async ({ page }) => {
    await signIn(page);
    await page.goto('/d/wiki:codna/overview');
    await documentAction(page, 'Activity');

    // Scoped to the panel. An unscoped /created/ also matched the document
    // body the moment the corpus happened to contain the word, which made
    // this test a check on the prose rather than on the history.
    const panel = page.getByRole('complementary', { name: 'Activity' });
    await expect(panel).toBeVisible();
    await expect(panel.locator('li.ver').last()).toContainText('created it');
  });
});

test('inbox renders and explains what is being asked', async ({ page }) => {
  // As Dana rather than the owner: decisions belong to whoever wrote the
  // linking document, and nobody is asked about their own moves.
  await page.goto('/login');
  await openPasswordForm(page);
  await page.getByLabel('Email').fill('dana@codna.local');
  await page.getByLabel('Password').fill('a-long-enough-password');
  await page.getByRole('button', { name: 'Sign in' }).click();
  await page.waitForSelector('aside button.account');

  await page.goto('/inbox');
  await expect(page.getByRole('heading', { name: 'Inbox', level: 1 })).toBeVisible();
  // Either something is waiting, under a heading that says what, or the page
  // says there is nothing; never empty headings. inbox.spec.ts answers each
  // kind of question.
  await expect(
    page.getByRole('heading', { name: /Waits for you|Notifications/ }).or(page.getByText('Nothing waits for you')).first(),
  ).toBeVisible();
});
