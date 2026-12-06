import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

async function createDoc(page: Page, slug: string, content: string) {
  const res = await page.request.post('/api/documents', {
    data: { space: 'wiki', path: 'e2e', title: slug, slug, content },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; version: number; address: string };
}

/** The local-storage key of the signed-in person's draft of a document:
 *  drafts are kept per person, not per browser. */
async function draftKey(page: Page, docId: string) {
  const me = await (await page.request.get('/api/auth/me')).json();
  return `codna:draft:${me.user.id}:${docId}`;
}

/** Records whether the editor's code reached the page: CodeMirror's own
 *  class names are in no other script. */
function watchEditorLoad(page: Page): () => boolean {
  let loaded = false;
  page.on('response', async (r) => {
    if (!r.url().endsWith('.js')) return;
    const body = await r.text().catch(() => '');
    if (body.includes('cm-scroller')) loaded = true;
  });
  return () => loaded;
}

/** Opens the editor and returns the CodeMirror content element. */
async function edit(page: Page) {
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  const cm = page.locator('.cm-content');
  await expect(cm).toBeVisible();
  await expect(cm).toBeFocused();
  return cm;
}

test.describe('Editor', () => {
  test('edits in CodeMirror and saves with the keyboard', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `kb-${Date.now()}`, '# Keyboard\n\nBefore.\n');
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await expect(page.getByText('No changes yet')).toBeVisible();
    await cm.fill('# Keyboard\n\nAfter the edit.\n');
    await expect(page.getByText(/Unsaved changes/)).toBeVisible();
    // ⌘S saves and keeps the page open for writing.
    await page.keyboard.press('ControlOrMeta+s');
    await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
    await expect(cm).toBeFocused();
    // The draft written while typing is gone once saved.
    const key = await draftKey(page, doc.id);
    expect(await page.evaluate((k) => localStorage.getItem(k), key)).toBeNull();
    // Done goes back to reading.
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.locator('.prose')).toContainText('After the edit.');
    assertClean();
  });

  test('the bar’s editing actions fit the window at every width, with a note or without', async ({ page }) => {
    test.setTimeout(60_000);
    await signIn(page);
    const doc = await createDoc(page, `bar-fit-${Date.now()}`, 'Words to change.\n');
    await page.setViewportSize({ width: 1440, height: 800 });
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    // "Unsaved changes", the longest thing the bar says.
    await cm.press('End');
    await page.keyboard.type(' More.');
    await expect(page.locator('.actions .hint')).toHaveText(/Unsaved changes/);
    const widths = [320, 360, 390, 480, 560, 600, 601, 615, 630, 660, 700, 720, 760, 799, 800, 810, 820, 840, 860, 880, 906, 940, 1024, 1099, 1100, 1180, 1280, 1440];
    const overflows = async (note: string) => {
      const out: string[] = [];
      for (const width of widths) {
        await page.setViewportSize({ width, height: 800 });
        await page.evaluate(() => new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r))));
        const m = await page.evaluate(() => {
          const shown = [...document.querySelectorAll<HTMLElement>('.topbar button, .topbar input')].filter((e) => e.getClientRects().length > 0);
          const out = shown.filter((e) => e.getBoundingClientRect().left < 0 || e.getBoundingClientRect().right > innerWidth);
          return { page: document.documentElement.scrollWidth, window: innerWidth, out: out.map((e) => e.getAttribute('aria-label') ?? e.textContent?.trim()) };
        });
        if (m.page > m.window || m.out.length) out.push(`${width}px${note}: page ${m.page} wide, past the edge: ${m.out.join(', ')}`);
      }
      return out;
    };
    expect(await overflows(''), 'widths where the bar does not fit').toEqual([]);
    await expect(page.locator('.actions .hint')).toHaveText(/Unsaved changes/);

    await page.setViewportSize({ width: 1440, height: 800 });
    await page.locator('.topbar').getByRole('button', { name: 'Add a note' }).click();
    await page.getByRole('textbox', { name: 'What changed?' }).pressSequentially('Added more words');
    expect(await overflows(' with the note'), 'widths where the bar does not fit').toEqual([]);
    await expect(page.getByRole('textbox', { name: 'What changed?' })).toHaveValue('Added more words');

    // On a phone the open note is a row of its own under the bar: shown, in
    // the window, and not over the title.
    const note = page.getByRole('textbox', { name: 'What changed?' });
    for (const width of [320, 390, 600]) {
      await page.setViewportSize({ width, height: 800 });
      await page.evaluate(() => window.scrollTo(0, 0));
      await expect(note, `the note at ${width}px`).toBeVisible();
      const [field, bar, title] = await Promise.all([note.boundingBox(), page.locator('.topbar').boundingBox(), page.getByRole('textbox', { name: 'Title' }).boundingBox()]);
      expect(field!.x, `the note at ${width}px`).toBeGreaterThanOrEqual(0);
      expect(field!.x + field!.width, `the note at ${width}px`).toBeLessThanOrEqual(width);
      expect(field!.y, `the note at ${width}px`).toBeGreaterThanOrEqual(bar!.y + bar!.height);
      expect(title!.y, `the title at ${width}px`).toBeGreaterThanOrEqual(field!.y + field!.height);
    }
  });

  test('a phone adds a change note, and turning the phone keeps it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `phone-note-${Date.now()}`, 'Words to change.\n');
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.press('End');
    await page.keyboard.type(' More.');
    // Add a note is the bar's icon on a phone, named.
    const add = page.locator('.topbar').getByRole('button', { name: 'Add a note' });
    await expect(add).toBeVisible();
    await add.click();
    const note = page.getByRole('textbox', { name: 'What changed?' });
    await expect(note).toBeFocused();
    await note.pressSequentially('Fixed the dates');
    // Turned on its side and back, the field is the same one: still shown,
    // still focused, with what was typed.
    for (const [width, height] of [[844, 390], [390, 844]]) {
      await page.setViewportSize({ width, height });
      await expect(note, `the note at ${width}px`).toBeVisible();
      await expect(note, `the note at ${width}px`).toBeFocused();
      await expect(note).toHaveValue('Fixed the dates');
    }
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.locator('.prose')).toContainText('Words to change. More.');
    const history = await (await page.request.get(`/api/documents/${doc.id}/history`)).json();
    expect(history.revisions[0].change_summary).toBe('Fixed the dates');
    assertClean();
  });

  test('Escape with changes asks: save, discard, or keep editing', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const doc = await createDoc(page, `esc-${Date.now()}`, '# Escape\n\nOriginal.\n');
    await page.goto(`/d/${doc.address}`);
    let cm = await edit(page);
    await cm.fill('# Escape\n\nChanged once.\n');
    await page.keyboard.press('Escape');
    const dialog = page.getByRole('dialog', { name: 'Save your changes?' });
    await expect(dialog).toBeVisible();
    // Keep editing is the safe answer, and has focus.
    await expect(dialog.getByRole('button', { name: 'Keep editing' })).toBeFocused();
    await dialog.getByRole('button', { name: 'Keep editing' }).click();
    await expect(cm).toContainText('Changed once.');

    await page.keyboard.press('Escape');
    await dialog.getByRole('button', { name: 'Discard' }).click();
    await expect(page.locator('.prose')).toContainText('Original.');

    cm = await edit(page);
    await cm.fill('# Escape\n\nChanged twice.\n');
    await page.keyboard.press('Escape');
    await dialog.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(page.locator('.prose')).toContainText('Changed twice.');
    assertClean();
  });

  test('tags and status are edited alongside the text', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `ts-${Date.now()}`, '# Tags\n\nBody.\n');
    await page.goto(`/d/${doc.address}`);
    await edit(page);
    const tagBox = page.getByLabel('Add a tag');
    await tagBox.fill('Ops Team');
    await tagBox.press('Enter');
    await expect(page.locator('.chip', { hasText: 'ops-team' })).toBeVisible();
    await page.getByLabel('Status').selectOption('draft');
    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.locator('.meta a.tag', { hasText: 'ops-team' })).toBeVisible();
    await expect(page.locator('.meta .status')).toHaveText('draft');
  });

  test('a draft survives a reload and can be discarded', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `dr-${Date.now()}`, '# Draft\n\nOriginal.\n');
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.fill('# Draft\n\nTyped and not saved.\n');
    const key = await draftKey(page, doc.id);
    await expect.poll(() => page.evaluate((k) => localStorage.getItem(k), key)).not.toBeNull();

    page.on('dialog', (d) => d.accept());
    await page.reload();
    await expect(page.getByText(/Draft from .* restored/)).toBeVisible();
    await expect(page.locator('.cm-content')).toContainText('Typed and not saved.');

    await page.getByRole('button', { name: 'Discard draft' }).click();
    await expect(page.locator('.cm-content')).toContainText('Original.');
    await expect(page.locator('.cm-content')).not.toContainText('Typed and not saved.');
  });

  test('a draft belongs to the person who wrote it, not to the browser', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `pp-${Date.now()}`, '# Shared\n\nOriginal.\n');
    // Dana may edit it too: the case in which a draft could reach the wrong person.
    const shared = await page.request.post('/api/share', {
      data: { documents: [doc.address], recipient: DANA.email, permission: 'write' },
    });
    expect(shared.ok(), await shared.text()).toBeTruthy();
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.fill('# Shared\n\nWords the owner has not saved.\n');
    const key = await draftKey(page, doc.id);
    await expect.poll(() => page.evaluate((k) => localStorage.getItem(k), key)).not.toBeNull();

    // Someone else signs in on the same browser and opens the same document.
    page.on('dialog', (d) => d.accept());
    await page.request.post('/api/auth/logout');
    await signInAs(page, DANA);
    await page.goto(`/d/${doc.address}`);
    await expect(page.locator('.prose')).toContainText('Original.');
    await expect(page.getByText(/Draft from/)).toHaveCount(0);
    await expect(page.getByText(/unsaved draft/)).toHaveCount(0);
    await expect(page.locator('.cm-content')).toHaveCount(0);
  });

  test('leaving with unsaved changes asks first', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `lv-${Date.now()}`, '# Leave\n\nText.\n');
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.fill('# Leave\n\nChanged.\n');

    // One handler, switched between answers: a second `once` handler would
    // race the first if the guard asked more than once.
    let leave = false;
    page.on('dialog', (d) => (leave ? d.accept() : d.dismiss()));
    await page.locator('aside').getByRole('navigation', { name: 'Main' }).getByRole('link', { name: /^Inbox/ }).click();
    await expect(page).toHaveURL(new RegExp(`/d/${doc.address}$`));
    await expect(page.locator('.cm-content')).toBeVisible();

    leave = true;
    await page.locator('aside').getByRole('navigation', { name: 'Main' }).getByRole('link', { name: /^Inbox/ }).click();
    await expect(page).toHaveURL(/\/inbox$/);
  });

  test('a conflict shows the difference and can be overwritten', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `cf-${Date.now()}`, '# Conflict\n\nStart.\n');
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.fill('# Conflict\n\nMine.\n');

    // Someone else saves first.
    const theirs = await page.request.patch(`/api/documents/${doc.id}`, {
      data: { content: '# Conflict\n\nTheirs.\n', expected_version: doc.version },
    });
    expect(theirs.ok()).toBeTruthy();

    await page.getByRole('button', { name: 'Done' }).click();
    await expect(page.getByRole('heading', { name: 'Someone else saved first' })).toBeVisible();
    await expect(page.locator('.diff')).toContainText('-Theirs.');
    await expect(page.locator('.diff')).toContainText('+Mine.');

    await page.getByRole('button', { name: 'Overwrite with mine' }).click();
    await expect(page.locator('.prose')).toContainText('Mine.');
    // Saved over theirs as a third version: "Updated" opens the history.
    await page.locator('.topbar').getByRole('button', { name: /^Updated/ }).click();
    await expect(page.locator('#history-panel li.current .vid')).toHaveText('v3');
  });

  test('reloading theirs keeps my text within reach', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `rl-${Date.now()}`, '# Reload\n\nStart.\n');
    await page.goto(`/d/${doc.address}`);
    const cm = await edit(page);
    await cm.fill('# Reload\n\nMine.\n');
    await page.request.patch(`/api/documents/${doc.id}`, {
      data: { content: '# Reload\n\nTheirs.\n', expected_version: doc.version },
    });
    await page.getByRole('button', { name: 'Done' }).click();
    await page.getByRole('button', { name: /Reload theirs/ }).click();
    await expect(page.locator('.cm-content')).toContainText('Theirs.');
    const stash = page.locator('details.stash');
    await expect(stash).toContainText('Your unsaved text');
    await stash.locator('summary').click();
    await expect(stash.locator('pre')).toContainText('Mine.');
  });

  test('a new document is written in the editor with tag chips', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/new?space=wiki&path=e2e');
    // It starts where it was asked for, and says so.
    await expect(page.locator('.place')).toContainText('E2E');
    await page.getByRole('button', { name: 'Change' }).click();
    await expect(page.getByLabel('Folder')).toHaveValue('e2e');
    const stamp = Date.now();
    await page.getByLabel('Title').fill(`Fresh ${stamp}`);
    const tagBox = page.getByLabel('Add a tag');
    await tagBox.fill('e2e-fresh');
    await tagBox.press('Enter');
    await page.locator('.cm-content').fill('# Fresh\n\nWritten in the editor.\n');
    await page.getByRole('button', { name: 'Create', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/wiki:e2e/fresh-${stamp}$`));
    await expect(page.locator('.prose')).toContainText('Written in the editor.');
    await expect(page.locator('.meta a.tag', { hasText: 'e2e-fresh' })).toBeVisible();
    assertClean();
  });

  test('the editor arrives ahead for whoever can write, and never for a reader', async ({ page, browser }) => {
    await signIn(page);
    const doc = await createDoc(page, `ld-${Date.now()}`, '# Loading\n\nRead first.\n');
    const shared = await page.request.post('/api/share', {
      data: { documents: [doc.address], recipient: DANA.email, permission: 'read' },
    });
    expect(shared.ok(), await shared.text()).toBeTruthy();

    // The owner: loaded once the page is idle, before any Edit.
    const ownerLoaded = watchEditorLoad(page);
    await page.goto(`/d/${doc.address}`);
    await expect(page.locator('.prose')).toContainText('Read first.');
    await expect.poll(ownerLoaded, { timeout: 8000 }).toBe(true);
    // And then Edit opens it on the spot.
    await page.getByRole('button', { name: 'Edit', exact: true }).click();
    await expect(page.locator('.cm-content')).toBeFocused();

    // A reader: the page is read, hovered and left idle, and no editor comes.
    const ctx = await browser.newContext();
    const dana = await ctx.newPage();
    await signInAs(dana, DANA);
    const danaLoaded = watchEditorLoad(dana);
    await dana.goto(`/d/${doc.address}`);
    await expect(dana.locator('.prose')).toContainText('Read first.');
    await dana.locator('article').hover();
    await dana.waitForTimeout(5000);
    expect(danaLoaded()).toBe(false);
    await ctx.close();
  });

  test('⌘S in a new document creates it once', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const stamp = Date.now();
    // The editor and the form both heard ⌘S once; a second create was
    // refused as a taken address, which no listing would show.
    let creates = 0;
    page.on('request', (r) => {
      if (r.method() === 'POST' && new URL(r.url()).pathname === '/api/documents') creates++;
    });
    await page.goto(`/new?space=wiki&path=e2e%2Fonce-${stamp}`);
    await page.getByLabel('Title').fill(`Once ${stamp}`);
    await page.locator('.cm-content').fill('Saved with the keyboard.\n');
    await page.locator('.cm-content').press('ControlOrMeta+s');
    await expect(page).toHaveURL(new RegExp(`/d/wiki:e2e/once-${stamp}/once-${stamp}$`));
    const res = await page.request.get(`/api/documents?space=wiki&path=e2e/once-${stamp}`);
    const { documents } = (await res.json()) as { documents: { title: string }[] };
    expect(documents.map((d) => d.title)).toEqual([`Once ${stamp}`]);
    expect(creates).toBe(1);
    assertClean();
  });
});
