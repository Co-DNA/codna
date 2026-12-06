import { deflateSync, crc32 } from 'node:zlib';
import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';

/* Images in a page (docs/adr/0015): pasted, dropped or chosen from the slash
 * menu, uploaded to the page, written as a relative link beside it, drawn while
 * writing and while reading, and served only to people who can read the page.
 * Paste and drop are driven through a real DataTransfer, as a browser makes
 * them. */

/** A real PNG of one colour, w×h. */
function png(w: number, h: number, [r, g, b]: [number, number, number]): Buffer {
  const chunk = (type: string, data: Buffer) => {
    const head = Buffer.alloc(8);
    head.writeUInt32BE(data.length, 0);
    head.write(type, 4, 'ascii');
    const crc = Buffer.alloc(4);
    crc.writeUInt32BE(crc32(Buffer.concat([Buffer.from(type, 'ascii'), data])) >>> 0, 0);
    return Buffer.concat([head, data, crc]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(w, 0);
  ihdr.writeUInt32BE(h, 4);
  ihdr.set([8, 2, 0, 0, 0], 8);
  const row = Buffer.concat([Buffer.from([0]), Buffer.alloc(w * 3).map((_, i) => [r, g, b][i % 3])]);
  const raw = Buffer.concat(Array.from({ length: h }, () => row));
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', ihdr), chunk('IDAT', deflateSync(raw)), chunk('IEND', Buffer.alloc(0)),
  ]);
}

async function createDoc(page: Page, slug: string, title: string, content: string) {
  const res = await page.request.post('/api/documents', { data: { space: 'wiki', path: 'e2e/images', slug, title, content } });
  expect(res.ok(), await res.text()).toBeTruthy();
  return (await res.json()).document as { id: string; address: string };
}

async function contentOf(page: Page, id: string): Promise<string> {
  return (await (await page.request.get(`/api/documents/${id}`)).json()).document.content as string;
}

async function editAtEnd(page: Page) {
  await page.getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(page.locator('.cm-content')).toBeFocused();
  await page.keyboard.press('ControlOrMeta+End');
}

async function save(page: Page) {
  const status = page.locator('.actions .hint');
  await expect(status).toHaveText(/Unsaved changes/);
  await page.keyboard.press('ControlOrMeta+s');
  await expect(status).toHaveText('Saved');
}

/** Pastes files into the editor as the clipboard would hand them over. */
async function paste(page: Page, files: { name: string; type: string; bytes: Buffer }[], text = '') {
  await page.locator('.cm-content').evaluate(
    (el, { files, text }) => {
      const data = new DataTransfer();
      for (const f of files) data.items.add(new File([Uint8Array.from(atob(f.b64), (c) => c.charCodeAt(0))], f.name, { type: f.type }));
      if (text) data.setData('text/plain', text);
      el.dispatchEvent(new ClipboardEvent('paste', { clipboardData: data, bubbles: true, cancelable: true }));
    },
    { files: files.map((f) => ({ name: f.name, type: f.type, b64: f.bytes.toString('base64') })), text },
  );
}

/** Drops a file on the editor, over the given line of text. */
async function drop(page: Page, file: { name: string; type: string; bytes: Buffer }, overText: string) {
  const box = await page.locator('.cm-line', { hasText: overText }).boundingBox();
  expect(box).toBeTruthy();
  await page.locator('.cm-content').evaluate(
    (el, { file, x, y }) => {
      const data = new DataTransfer();
      data.items.add(new File([Uint8Array.from(atob(file.b64), (c) => c.charCodeAt(0))], file.name, { type: file.type }));
      for (const type of ['dragenter', 'dragover', 'drop']) {
        el.dispatchEvent(new DragEvent(type, { dataTransfer: data, clientX: x, clientY: y, bubbles: true, cancelable: true }));
      }
    },
    { file: { name: file.name, type: file.type, b64: file.bytes.toString('base64') }, x: box!.x + box!.width - 2, y: box!.y + box!.height / 2 },
  );
}

test.describe('Images in a page', () => {
  test('a pasted screenshot is uploaded, shown while writing, saved as a link beside the page, and shown when read', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const slug = `paste-${Date.now()}`;
    const doc = await createDoc(page, slug, 'Paste', 'Before the picture.\n');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);

    // A browser names a pasted screenshot image.png.
    await paste(page, [{ name: 'image.png', type: 'image/png', bytes: png(320, 180, [40, 120, 200]) }]);
    const drawn = page.locator('.cm-md-image-block img');
    await expect(drawn).toHaveAttribute('src', `/api/files/wiki/e2e/images/${slug}.files/image.png`);
    await expect.poll(() => drawn.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBe(320);
    await save(page);
    expect(await contentOf(page, doc.id)).toBe(`Before the picture.\n\n![](${slug}.files/image.png)`);

    // Reading shows it, from the page's own folder of files.
    await page.keyboard.press('Escape');
    const shown = page.locator('.prose img');
    await expect(shown).toHaveAttribute('src', `/api/files/wiki/e2e/images/${slug}.files/image.png`);
    await expect.poll(() => shown.evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth)).toBe(320);

    // Served as what it is, and harmless.
    const res = await page.request.get(`/api/files/wiki/e2e/images/${slug}.files/image.png`);
    expect(res.status()).toBe(200);
    expect(res.headers()['content-type']).toBe('image/png');
    expect(res.headers()['x-content-type-options']).toBe('nosniff');
    expect(res.headers()['content-security-policy']).toContain('sandbox');
    assertClean();
  });

  test('a dropped file goes where it was dropped, captioned with its name, and a caption is written in place', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const slug = `drop-${Date.now()}`;
    const doc = await createDoc(page, slug, 'Drop', 'First paragraph.\n\nSecond paragraph.\n');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);

    await drop(page, { name: 'deploy-pipeline.png', type: 'image/png', bytes: png(200, 100, [200, 80, 40]) }, 'First paragraph.');
    await expect(page.locator('.cm-md-image-block img')).toBeVisible();
    await save(page);
    expect(await contentOf(page, doc.id)).toBe(
      `First paragraph.\n\n![deploy pipeline](${slug}.files/deploy-pipeline.png)\n\nSecond paragraph.\n`,
    );

    // The caption is chosen on the picture, and written over.
    await page.locator('.cm-md-figure').first().hover();
    await page.getByRole('button', { name: 'Alt: deploy pipeline' }).click();
    await page.keyboard.type('How a change reaches production');
    await save(page);
    expect(await contentOf(page, doc.id)).toContain(`![How a change reaches production](${slug}.files/deploy-pipeline.png)`);
    assertClean();
  });

  test('the slash menu asks for an image, and a PDF is written as a link that downloads', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const slug = `slash-${Date.now()}`;
    const doc = await createDoc(page, slug, 'Slash', 'Intro.\n\n');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);

    await page.keyboard.type('/image');
    await expect(page.locator('.cm-editor').getByRole('option').first()).toHaveText(/Image/);
    const chooser = page.waitForEvent('filechooser');
    await page.keyboard.press('Enter');
    await (await chooser).setFiles([
      { name: 'Architecture overview.png', mimeType: 'image/png', buffer: png(64, 48, [30, 160, 90]) },
      { name: 'Vendor contract.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.4\n%%EOF\n') },
    ]);
    await expect(page.locator('.cm-md-image-block img')).toBeVisible();
    await expect(page.locator('.cm-content')).toContainText('Vendor contract');
    await save(page);
    expect(await contentOf(page, doc.id)).toBe(
      `Intro.\n\n![Architecture overview](${slug}.files/architecture-overview.png)\n\n[Vendor contract](${slug}.files/vendor-contract.pdf)`,
    );

    await page.keyboard.press('Escape');
    const link = page.locator('.prose a[data-file]', { hasText: 'Vendor contract' });
    await expect(link).toHaveAttribute('href', `/api/files/wiki/e2e/images/${slug}.files/vendor-contract.pdf`);
    const res = await page.request.get(`/api/files/wiki/e2e/images/${slug}.files/vendor-contract.pdf`);
    expect(res.headers()['content-disposition']).toBe('attachment; filename=vendor-contract.pdf');
    assertClean();
  });

  test('what a page does not hold is refused with a reason, and text pasted with a picture is text', async ({ page }) => {
    await signIn(page);
    const doc = await createDoc(page, `refuse-${Date.now()}`, 'Refuse', 'Text.\n');
    await page.goto(`/d/${doc.address}`);
    await editAtEnd(page);

    await paste(page, [{ name: 'logo.svg', type: 'image/svg+xml', bytes: Buffer.from('<svg xmlns="http://www.w3.org/2000/svg"/>') }]);
    await expect(page.getByRole('alert').filter({ hasText: /SVG/ })).toBeVisible();

    // A spreadsheet's cells arrive with a picture of them; the cells are what was meant.
    await paste(page, [{ name: 'image.png', type: 'image/png', bytes: png(8, 8, [0, 0, 0]) }], 'a\tb');
    await expect(page.locator('.cm-md-image-block')).toHaveCount(0);
    await expect(page.locator('.cm-content')).toContainText('a\tb');
  });

  test('a page being written for the first time says to save before adding images', async ({ page }) => {
    await signIn(page);
    await page.goto('/new?space=wiki&path=e2e/images');
    await page.getByLabel('Title').fill(`Unsaved ${Date.now()}`);
    await page.locator('.cm-content').click();
    await paste(page, [{ name: 'image.png', type: 'image/png', bytes: png(8, 8, [0, 0, 0]) }]);
    await expect(page.getByRole('alert').filter({ hasText: /Save the page first/ })).toBeVisible();
  });

  test('only people who can read the page can open its files', async ({ page, browser }) => {
    await signIn(page);
    const slug = `private-${Date.now()}`;
    const doc = await createDoc(page, slug, 'Private', 'Mine.\n');
    const form = { file: { name: 'secret.png', mimeType: 'image/png', buffer: png(4, 4, [255, 0, 0]) } };
    const up = await page.request.post(`/api/documents/${doc.id}/files`, { multipart: form });
    expect(up.status()).toBe(201);
    const url = (await up.json()).url as string;

    const other = await browser.newPage();
    await signInAs(other, DANA);
    expect((await other.request.get(url)).status()).toBe(404);

    const shared = await page.request.post('/api/share', { data: { documents: [doc.id], recipient: DANA.email } });
    expect(shared.ok()).toBeTruthy();
    expect((await other.request.get(url)).status()).toBe(200);
    await other.close();
  });
});
