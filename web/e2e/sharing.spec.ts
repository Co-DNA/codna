import { expect, test } from './fixtures/test';
import { createPerson, DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

/** Anyone who can edit a page can share it (docs/adr/0020). An editor takes
 *  back only the shares they made, and the page's owner is told. */
test.describe('Sharing by an editor', () => {
  test('an editor shares a page, removes only their own share, and the owner hears of it', async ({ page, browser }) => {
    const stamp = Date.now();
    const lia = { email: `lia-${stamp}@codna.local`, name: `Lia ${stamp}`, password: 'a-long-enough-password' };
    const omar = { email: `omar-${stamp}@codna.local`, name: `Omar ${stamp}`, password: 'a-long-enough-password' };
    await signIn(page);
    await createPerson(page.request, lia);
    await createPerson(page.request, omar);

    // No "share" in the folder's name: the sidebar lists it as a button, and
    // the Share button is looked for by name.
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: `e2e/editor-${stamp}`, slug: 'runbook', title: `Runbook ${stamp}`, content: '# Runbook\n' },
    });
    expect(created.ok(), await created.text()).toBeTruthy();
    const doc = (await created.json()).document as { id: string; address: string };
    for (const [recipient, permission] of [[DANA.email, 'write'], [lia.email, 'read']]) {
      const shared = await page.request.post('/api/share', { data: { documents: [doc.address], recipient, permission } });
      expect(shared.ok(), await shared.text()).toBeTruthy();
    }

    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    const assertClean = failOnConsoleErrors(dana);
    await signInAs(dana, DANA);
    await dana.goto(`/d/${doc.address}`);
    await dana.getByRole('button', { name: 'Share', exact: true }).click();
    const dialog = dana.getByRole('dialog', { name: /Share/ });

    // The owner shared with Lia, so Dana sees the share but cannot take it back.
    const liaRow = dialog.locator('.access li').filter({ hasText: lia.email });
    await expect(liaRow).toContainText('Can read');
    await liaRow.getByRole('button', { name: /change .* access/ }).click();
    await expect(dana.getByRole('menuitem', { name: /Can edit/ })).toBeVisible();
    await expect(dana.getByRole('menuitem', { name: 'Remove access' })).toHaveCount(0);
    // Escape closes the menu, not the popover around it.
    await dana.keyboard.press('Escape');
    await expect(dana.getByRole('menuitem')).toHaveCount(0);
    await expect(dialog).toBeVisible();

    // Choosing edit says what it hands on.
    await dialog.getByLabel('Permission').selectOption('write');
    await expect(dialog.getByText('People who can edit it can share it too.')).toBeVisible();
    await dialog.getByLabel('Permission').selectOption('read');

    await dialog.getByRole('combobox', { name: 'Share with' }).fill(omar.email);
    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    const omarRow = dialog.locator('.access li').filter({ hasText: omar.email });
    await expect(omarRow).toContainText('Can read');

    // Her own share she can take back.
    await omarRow.getByRole('button', { name: /change .* access/ }).click();
    await dana.getByRole('menuitem', { name: 'Remove access' }).click();
    await dana.getByRole('dialog', { name: /Remove/ }).getByRole('button', { name: 'Remove' }).click();
    await expect(omarRow).toHaveCount(0);
    assertClean();
    await ctx.close();

    // The owner was told who shared what, with whom.
    const notice = page.locator('.feed li').filter({ hasText: 'shared your page with' });
    await expect(async () => {
      await page.goto('/inbox');
      await expect(notice.filter({ hasText: omar.name })).toBeVisible({ timeout: 1000 });
    }).toPass({ timeout: 15_000 });
    await expect(notice.filter({ hasText: omar.name })).toContainText('Dana shared your page with');
    await expect(notice.filter({ hasText: omar.name }).getByRole('link', { name: `Runbook ${stamp}` })).toBeVisible();
  });
});

/** A folder is shared from its own page: the person's pages in it now and the
 *  ones they put there later (docs/adr/0014). The dialog lists whom, and a
 *  share is ended there, with or without what it already shared. */
test.describe('Sharing a folder', () => {
  test('shares a folder from its page, shows it on a folder beneath, and ends it there', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const stamp = Date.now();
    const folder = `e2e/handbook-${stamp}`;
    await signIn(page);
    const make = async (path: string, slug: string) => {
      const res = await page.request.post('/api/documents', {
        data: { space: 'wiki', path, slug, title: `${slug} ${stamp}`, content: `# ${slug}\n` },
      });
      expect(res.ok(), await res.text()).toBeTruthy();
      return (await res.json()).document as { id: string };
    };
    const first = await make(folder, 'welcome');

    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    await page.getByRole('button', { name: 'Share this folder' }).click();
    const dialog = page.getByRole('dialog', { name: 'Share this folder' });
    await expect(dialog.getByText('Not shared as a folder yet.')).toBeVisible();
    await dialog.getByRole('combobox', { name: 'Share with' }).fill(DANA.email);
    await dialog.getByRole('option', { name: new RegExp(DANA.email.replace('.', '\\.')) }).first().click();
    await dialog.getByRole('button', { name: 'Share folder' }).click();
    await expect(page.getByText(new RegExp(`Shared wiki:${folder} with .* — 1 page so far`))).toBeVisible();
    const row = dialog.locator('.access li').filter({ hasText: DANA.email });
    await expect(row).toContainText('Can read');
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();

    // A page put there later is shared as it arrives.
    const later = await make(`${folder}/onboarding`, 'laptop');
    const access = async (id: string) =>
      ((await (await page.request.get(`/api/documents/${id}/access`)).json()).access as { principal: { label: string }; reason: string }[])
        .filter((g) => g.principal.label === DANA.email);
    await expect.poll(async () => (await access(later.id)).map((g) => g.reason)).toEqual(['folder']);

    // The folder beneath says it is shared from above, and is not ended there.
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(`${folder}/onboarding`)}`);
    await page.getByRole('button', { name: 'Share this folder' }).click();
    const below = dialog.locator('.access li').filter({ hasText: DANA.email });
    await expect(below).toContainText('Can read');
    await expect(below).toContainText('with Handbook');
    await expect(below.getByRole('button')).toHaveCount(0);
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();

    // Ended on the folder's page, with what it shared.
    await page.goto(`/browse?space=wiki&path=${encodeURIComponent(folder)}`);
    await page.getByRole('button', { name: 'Share this folder' }).click();
    await row.getByRole('button', { name: /change sharing with/ }).click();
    await page.getByRole('menuitem', { name: /Stop sharing/ }).click();
    await page.getByRole('dialog', { name: /Stop sharing/ }).getByRole('button', { name: 'Take them back' }).click();
    await expect(page.getByText(/took back 2 pages/)).toBeVisible();
    await expect(dialog.getByText('Not shared as a folder yet.')).toBeVisible();
    expect(await access(first.id)).toHaveLength(0);
    assertClean();
  });

  test('a space has its own Share this space', async ({ page }) => {
    await signIn(page);
    await page.goto('/browse?space=output');
    await page.getByRole('button', { name: 'Share this space' }).click();
    const dialog = page.getByRole('dialog', { name: 'Share this space' });
    await expect(dialog).toContainText('Every page of yours in Output');
  });
});

/** Share opens a popover under its button, not a dialog in the middle of the
 *  screen: it says who can read the page, people and AI tools alike, and
 *  closes as a popover does. On a phone it is a bottom sheet, and modal. */
test.describe('The share popover', () => {
  const makePage = async (page: import('@playwright/test').Page, stamp: number) => {
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: `e2e/popover-${stamp}`, slug: 'page', title: `Popover ${stamp}`, content: '# Popover\n\nBody.\n' },
    });
    expect(created.ok(), await created.text()).toBeTruthy();
    return (await created.json()).document as { id: string; address: string };
  };

  test('hangs under Share, says who can read it, and closes as a popover does', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await page.context().grantPermissions(['clipboard-read', 'clipboard-write']);
    await signIn(page);
    const doc = await makePage(page, Date.now());
    await page.goto(`/d/${doc.address}`);

    // The top bar's: the popover has a Share button of its own.
    const share = page.locator('.topbar').getByRole('button', { name: 'Share', exact: true });
    await expect(share).toHaveAttribute('aria-expanded', 'false');
    await share.click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    await expect(share).toHaveAttribute('aria-expanded', 'true');
    await expect(dialog.getByRole('combobox', { name: 'Share with' })).toBeFocused();

    // 6px under Share, its right edge on Share's. It rises 4px as it opens,
    // so it is measured once it has come to rest.
    await dialog.evaluate((el) => Promise.all(el.getAnimations().map((a) => a.finished)));
    const b = (await share.boundingBox())!;
    const d = (await dialog.boundingBox())!;
    expect(Math.round(d.y - (b.y + b.height))).toBe(6);
    expect(Math.abs(d.x + d.width - (b.x + b.width))).toBeLessThan(1.5);

    // The security model, in one sentence; Claude and ChatGPT read as the
    // person using them, never as if they had access of their own.
    const ai = dialog.locator('section', { has: page.getByRole('heading', { name: 'AI tools that can read it' }) });
    await expect(ai).toContainText('Claude, ChatGPT and other connected tools read as the person using them');
    await expect(ai).toContainText("Each person's AI tools can read what that person can.");

    // Copy address says what it copied.
    await dialog.getByRole('button', { name: 'Copy address' }).click();
    await expect(page.getByRole('status').filter({ hasText: `Copied ${doc.address}` })).toBeVisible();

    // Not modal: Tab past its last control closes it and returns to Share.
    await dialog.getByRole('button', { name: 'Copy address' }).focus();
    await page.keyboard.press('Tab');
    await expect(dialog).toBeHidden();
    await expect(share).toBeFocused();
    await expect(share).toHaveAttribute('aria-expanded', 'false');

    // Shift+Tab before its first, and Escape, do the same.
    await share.click();
    await expect(dialog.getByRole('combobox', { name: 'Share with' })).toBeFocused();
    await page.keyboard.press('Shift+Tab');
    await expect(dialog).toBeHidden();
    await expect(share).toBeFocused();
    await share.click();
    await page.keyboard.press('Escape');
    await expect(dialog).toBeHidden();
    await expect(share).toBeFocused();

    // Share again closes it too.
    await share.click();
    await expect(dialog).toBeVisible();
    await share.click();
    await expect(dialog).toBeHidden();
    assertClean();
  });

  test('whom to share with is typed key by key, edited, and typed over a choice', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const stamp = Date.now();
    const person = (first: string) => ({
      email: `${first.toLowerCase()}-${stamp}@codna.local`, name: `${first} ${stamp}`, password: 'a-long-enough-password',
    });
    const [ivo, mira, tea] = [person('Ivo'), person('Mira'), person('Tea')];
    await signIn(page);
    for (const p of [ivo, mira, tea]) await createPerson(page.request, p);
    // Shared with once, Mira is someone the field offers by name.
    const earlier = await makePage(page, stamp + 1);
    const shared = await page.request.post('/api/share', { data: { documents: [earlier.address], recipient: mira.email, permission: 'read' } });
    expect(shared.ok(), await shared.text()).toBeTruthy();
    const doc = await makePage(page, stamp);
    await page.goto(`/d/${doc.address}`);
    await page.locator('.topbar').getByRole('button', { name: 'Share', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    const field = dialog.getByRole('combobox', { name: 'Share with' });
    const rows = dialog.locator('.access li');

    // Typed as a person types, past the first text shaped like an address
    // ("ivo-…@codna.l"), and two keys too many taken back with Backspace.
    await field.pressSequentially(`${ivo.email}xy`);
    await expect(field).toHaveValue(`${ivo.email}xy`);
    await field.press('Backspace');
    await field.press('Backspace');
    await expect(field).toHaveValue(ivo.email);
    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    await expect(rows.filter({ hasText: ivo.email })).toContainText('Can read');
    // Shared, the field is emptied for the next.
    await expect(field).toHaveValue('');

    // Chosen from the list, the field holds the name; typing over it is
    // typing, and what is typed is whom it is shared with.
    await field.pressSequentially(`Mira ${stamp}`);
    await dialog.getByRole('option', { name: new RegExp(`Mira ${stamp}`) }).click();
    await expect(field).toHaveValue(`Mira ${stamp}`);
    await field.press('Backspace');
    await expect(field).toHaveValue(`Mira ${stamp}`.slice(0, -1));
    await field.press('ControlOrMeta+a');
    await field.pressSequentially(tea.email);
    await expect(field).toHaveValue(tea.email);
    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    await expect(rows.filter({ hasText: tea.email })).toContainText('Can read');
    await expect(rows.filter({ hasText: mira.email })).toHaveCount(0);
    await expect(field).toHaveValue('');
    assertClean();
  });

  /** A page linking to one nobody else can open yet, with the link known:
   *  links resolve through the outbox, and with nothing to suggest, Share
   *  would share at once. */
  const linkingPage = async (page: import('@playwright/test').Page, stamp: number) => {
    const linked = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: `e2e/linked-for-${stamp}`, slug: 'linked', title: `Linked ${stamp}`, content: '# Linked\n' },
    });
    expect(linked.ok(), await linked.text()).toBeTruthy();
    const root = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: `e2e/linked-for-${stamp}`, slug: 'root', title: `Root ${stamp}`, content: '# Root\n\nSee [the linked page](./linked.md).\n' },
    });
    expect(root.ok(), await root.text()).toBeTruthy();
    const doc = (await root.json()).document as { id: string; address: string };
    const linkedDoc = (await linked.json()).document as { id: string; address: string };
    await expect(async () => {
      const res = await page.request.get(`/api/documents/${linkedDoc.id}/backlinks`);
      expect((await res.json()).backlinks.length).toBeGreaterThan(0);
    }).toPass({ timeout: 15_000 });
    return { doc, linked: linkedDoc };
  };
  const someone = (first: string, stamp: number) => ({
    email: `${first.toLowerCase()}-${stamp}@codna.local`, name: `${first} ${stamp}`, password: 'a-long-enough-password',
  });

  test('the linked pages are for whom Share was pressed: naming someone else asks again', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const stamp = Date.now();
    const [ana, ben] = [someone('Ana', stamp), someone('Ben', stamp)];
    await signIn(page);
    for (const p of [ana, ben]) await createPerson(page.request, p);
    const { doc, linked } = await linkingPage(page, stamp);

    await page.goto(`/d/${doc.address}`);
    await page.locator('.topbar').getByRole('button', { name: 'Share', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    const field = dialog.getByRole('combobox', { name: 'Share with' });
    const shareButton = dialog.getByRole('button', { name: 'Share', exact: true });

    await field.pressSequentially(ana.email);
    await shareButton.click();
    await expect(dialog.getByRole('heading', { name: `Linked pages ${ana.email} cannot open yet` })).toBeVisible();
    await expect(shareButton).toBeDisabled();
    // Ben named instead, while Ana's linked pages wait: back to the form,
    // nothing shared, and Share asks about Ben.
    await field.press('ControlOrMeta+a');
    await field.pressSequentially(ben.email);
    await expect(dialog.getByRole('heading', { name: /^Linked pages/ })).toHaveCount(0);
    await expect(dialog.getByRole('button', { name: 'Share this page only' })).toHaveCount(0);
    await shareButton.click();
    await expect(dialog.getByRole('heading', { name: `Linked pages ${ben.email} cannot open yet` })).toBeVisible();
    await expect(dialog.getByText(`Pages you leave out won't be suggested for ${ben.email} again.`)).toBeVisible();
    await dialog.getByRole('button', { name: 'Share this page only' }).click();
    await expect(page.getByRole('status').filter({ hasText: `Shared it with ${ben.name}` })).toBeVisible();

    // Shared with Ben alone, and the linked page left out was left out for
    // him, not for Ana: it is still offered for her, and no longer for him.
    const access = (await (await page.request.get(`/api/documents/${doc.id}/access`)).json()).access as { principal: { label: string } }[];
    expect(access.map((g) => g.principal.label)).toEqual([ben.email]);
    const suggested = async (email: string) => {
      const res = await page.request.post(`/api/documents/${doc.id}/share/preview`, { data: { recipient: email, permission: 'read' } });
      expect(res.ok(), await res.text()).toBeTruthy();
      return ((await res.json()).suggestions as { document: { address: string } }[]).map((s) => s.document.address);
    };
    expect(await suggested(ana.email)).toEqual([linked.address]);
    expect(await suggested(ben.email)).toEqual([]);
    assertClean();
  });

  test('a share that grants nothing new says so, not “Shared 0 pages”', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const stamp = Date.now();
    const cleo = someone('Cleo', stamp);
    await signIn(page);
    await createPerson(page.request, cleo);
    const { doc } = await linkingPage(page, stamp);
    // Cleo can read the page already, by a share of her own.
    const shared = await page.request.post('/api/share', { data: { documents: [doc.address], recipient: cleo.email, permission: 'read' } });
    expect(shared.ok(), await shared.text()).toBeTruthy();

    await page.goto(`/d/${doc.address}`);
    await page.locator('.topbar').getByRole('button', { name: 'Share', exact: true }).click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    // Asked about as an editor, then given read after all, which she has.
    await dialog.getByRole('combobox', { name: 'Share with' }).pressSequentially(cleo.email);
    await dialog.getByLabel('Permission').selectOption('write');
    await dialog.getByRole('button', { name: 'Share', exact: true }).click();
    await expect(dialog.getByRole('heading', { name: `Linked pages ${cleo.email} cannot open yet` })).toBeVisible();
    await dialog.getByLabel('Permission').selectOption('read');
    await dialog.getByRole('button', { name: 'Share this page only' }).click();
    await expect(page.getByRole('status').filter({ hasText: `${cleo.name} could already open it` })).toBeVisible();
    await expect(page.getByText(/Shared 0 pages/)).toHaveCount(0);
    const access = (await (await page.request.get(`/api/documents/${doc.id}/access`)).json()).access as { principal: { label: string }; permission: string }[];
    expect(access.map((g) => `${g.principal.label} ${g.permission}`)).toEqual([`${cleo.email} read`]);
    assertClean();
  });

  test('is a bottom sheet on a phone, modal, closed from its scrim', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await makePage(page, Date.now());
    await page.setViewportSize({ width: 390, height: 800 });
    await page.goto(`/d/${doc.address}`);

    const share = page.locator('.topbar').getByRole('button', { name: 'Share', exact: true });
    await share.click();
    const dialog = page.getByRole('dialog', { name: /Share/ });
    await expect(dialog).toHaveAttribute('aria-modal', 'true');
    await expect(async () => {
      const d = (await dialog.boundingBox())!;
      expect(d.x).toBe(0);
      expect(d.width).toBe(390);
      expect(Math.round(d.y + d.height)).toBe(800);
    }).toPass({ timeout: 2000 });

    // Tab goes round inside it: from its last control to its first.
    const last = dialog.getByRole('button', { name: 'Copy address' });
    await last.focus();
    await page.keyboard.press('Tab');
    await expect(dialog.getByRole('button', { name: 'Close' })).toBeFocused();

    // A tap on the scrim above it closes it.
    await page.mouse.click(195, 30);
    await expect(dialog).toBeHidden();
    assertClean();
  });
});
