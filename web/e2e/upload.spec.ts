import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, openNewMenu, signIn } from './helpers';

/** A minute of sound as an MP4, its index at the front as Teams writes it, cut off after
 *  its first 20 seconds: a download that stopped part-way, which still says it is a minute. */
function cutMP4(): Buffer {
  const u32 = (...vs: number[]) => Buffer.concat(vs.map((v) => { const b = Buffer.alloc(4); b.writeUInt32BE(v); return b; }));
  const box = (type: string, ...parts: Buffer[]) => {
    const body = Buffer.concat(parts);
    return Buffer.concat([u32(8 + body.length), Buffer.from(type, 'latin1'), body]);
  };
  const full = (type: string, ...parts: Buffer[]) => box(type, u32(0), ...parts);
  const seconds = 60;
  const chunk = 4000;
  const moov = (start: number) => box('moov',
    full('mvhd', u32(0, 0, 1000, seconds * 1000), Buffer.alloc(80)),
    box('trak', box('mdia',
      full('mdhd', u32(0, 0, 1000, seconds * 1000, 0)),
      full('hdlr', u32(0), Buffer.from('soun'), Buffer.alloc(13)),
      box('minf', box('stbl',
        full('stsd', u32(0)),
        full('stts', u32(1, seconds, 1000)),
        full('stsc', u32(1, 1, 1, 1)),
        full('stsz', u32(chunk, seconds)),
        full('stco', u32(seconds, ...Array.from({ length: seconds }, (_, i) => start + i * chunk))))))));
  const ftyp = box('ftyp', Buffer.from('isom'), u32(512), Buffer.from('isomiso2mp41'));
  const start = ftyp.length + moov(0).length + 8;
  const whole = Buffer.concat([ftyp, moov(start), u32(8 + seconds * chunk), Buffer.from('mdat'), Buffer.alloc(seconds * chunk, 7)]);
  return whole.subarray(0, start + 20 * chunk);
}

test.describe('Adding source material', () => {
  test('uploads a file and files it into raw', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);

    // The sidebar's New menu: a document, or source material.
    await (await openNewMenu(page)).getByRole('menuitem', { name: 'Add source material' }).click();
    await expect(page).toHaveURL(/\/upload$/);

    // A unique title per run, because ingesting twice deliberately produces
    // two documents and the address would otherwise drift between runs.
    const title = `Vendor Contract ${Date.now()}`;
    await page.getByLabel('Files to upload').setInputFiles({
      name: 'contract.md',
      mimeType: 'text/markdown',
      buffer: Buffer.from(`# ${title}\n\nRenews on 1 March at the current rate.\n`),
    });

    await expect(page.getByTestId('pending-files').getByText('contract.md')).toBeVisible();
    await page.getByRole('button', { name: /^Upload/ }).click();

    const result = page.getByTestId('upload-result');
    await expect(result).toBeVisible();
    await expect(result.getByText('Filed into raw:')).toBeVisible();

    // Follow the link the result gives, and the document is there and readable.
    await result.getByRole('link', { name: title }).click();
    await expect(page).toHaveURL(/\/d\/raw:/);
    await expect(page.getByText('Renews on 1 March')).toBeVisible();

    assertClean();
  });

  test('says when a recording arrived cut short, and how much of it is there', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/upload');
    const name = `Weekly sync ${Date.now()}`;
    await page.getByLabel('Files to upload').setInputFiles({ name: `${name}.mp4`, mimeType: 'video/mp4', buffer: cutMP4() });
    await page.getByRole('button', { name: /^Upload/ }).click();

    // Beside the page it became: how much is there, and what to do.
    const result = page.getByTestId('upload-result');
    await expect(result).toContainText(
      /This file is cut short: it says it is 1:00 long, but only its first 0:20 is here \(81 KB of 241 KB\)\. Download it again, check it comes to about 241 KB, and upload that\./,
      { timeout: 30_000 },
    );

    // Its page says it beside the status, and opens with the whole of it, for whoever reads
    // the transcript later.
    await result.getByRole('link', { name }).click();
    await expect(page).toHaveURL(/\/d\/raw:/);
    await expect(page.getByTestId('recording-cut-short')).toHaveText('Cut short: only the first 0:20 of 1:00 is in this file');
    await expect(page.locator('.prose').getByText(/^This file is cut short: it says it is 1:00 long, but only its first 0:20 is here/)).toBeVisible();

    assertClean();
  });

  test('reports a file it cannot read without losing it', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/upload');

    await page.getByLabel('Files to upload').setInputFiles({
      name: 'broken.pdf',
      mimeType: 'application/pdf',
      buffer: Buffer.from('this is not a PDF'),
    });
    await page.getByRole('button', { name: /^Upload/ }).click();

    const result = page.getByTestId('upload-result');
    await expect(result.getByText('Could not be read:')).toBeVisible();
    await expect(result.getByText(/originals are stored regardless/i)).toBeVisible();

    // And it is listed in the history, because a failed upload with no
    // document would otherwise look exactly like a file that vanished. The
    // newest row is first, and earlier runs of this test leave rows behind.
    const newest = page.locator('.history tbody tr').first();
    await expect(newest).toContainText('broken.pdf');
    await expect(newest).toContainText('failed');

    assertClean();
  });

  test('files pasted content with its source', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/upload');

    await page.getByText('Or paste something').click();

    const title = `Support Thread ${Date.now()}`;
    await page.getByLabel('What is it').fill(title);
    await page.getByLabel(/Where it came from/).fill('https://support.example.com/t/4471');
    await page.getByLabel('Content').fill('The export truncates at 1000 rows.');
    await page.getByRole('button', { name: 'File into raw' }).click();

    const result = page.getByTestId('upload-result');
    await expect(result.getByRole('link', { name: title })).toBeVisible();

    assertClean();
  });
});
