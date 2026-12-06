import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { fileURLToPath } from 'node:url';
import { DANA, failOnConsoleErrors, openNewMenu, signIn, signInAs } from './helpers';

// A Notion "Markdown & CSV" export, zipped from internal/importer/testdata/
// notion: seven pages, an image, an SVG and a spreadsheet, a picture from the
// web, a database, and a link to a page the export does not hold.
const NOTION = fileURLToPath(new URL('./fixtures/notion-export.zip', import.meta.url));
// A Confluence HTML space export, zipped from internal/importer/testdata/
// confluence: four pages, one with an image filed under a number.
const CONFLUENCE = fileURLToPath(new URL('./fixtures/confluence-export.zip', import.meta.url));

// The page's picture is drawn: it loaded, from the page's own files.
async function expectImageShown(page: Page, src: string) {
  const img = page.locator(`.prose img[src="${src}"]`);
  await expect(img).toBeVisible();
  await expect.poll(() => img.evaluate((el: HTMLImageElement) => el.complete && el.naturalWidth)).toBe(96);
}

test.describe('Importing from another tool', () => {
  test('a Notion export becomes a folder of raw pages with working links and their images', async ({ page }) => {
    // The fixture's picture from the web is at an address that does not
    // resolve, and the browser says so.
    const assertClean = failOnConsoleErrors(page, [/ERR_NAME_NOT_RESOLVED|status\.acme\.example/]);
    await signIn(page);

    await (await openNewMenu(page)).getByRole('menuitem', { name: 'Import from another tool' }).click();
    await expect(page).toHaveURL(/\/import$/);

    // A folder of its own per run: importing into the same one again would
    // update the pages rather than make them.
    const folder = `imports/acme-${Date.now()}`;
    await page.getByLabel('Export archive').setInputFiles(NOTION);
    await page.getByLabel(/Folder in Raw/).fill(folder);
    await page.getByRole('button', { name: 'Import', exact: true }).click();

    // The import runs in the background; the page follows it.
    await expect(page).toHaveURL(/\/import\?id=/);
    const job = page.getByTestId('import-job');
    await expect(job.getByTestId('import-summary')).toContainText('7 pages imported', { timeout: 30_000 });
    await expect(job.getByTestId('import-summary')).toContainText('1 image came with its page');
    await expect(job).toContainText(`raw:${folder}`);

    // What did not come over is listed, with the page it was on.
    const skipped = job.getByTestId('import-skipped');
    await expect(skipped).toContainText('flow.svg');
    await expect(skipped).toContainText('runbook.xlsx');
    await expect(skipped).toContainText('board.png');
    await expect(skipped).not.toContainText('architecture.png');
    await expect(job.getByTestId('import-unresolved')).toContainText('Old process');

    // The folder holds the pages, and a link between them leads where it did
    // in Notion.
    await job.getByRole('link', { name: 'Open the folder' }).click();
    await expect(page).toHaveURL(/\/browse\?space=raw/);
    // The workspace's top page introduces the folder.
    await expect(page.getByRole('link', { name: /About this folder Acme Wiki/ })).toBeVisible();

    await page.goto(`/d/raw:${folder}/engineering`);
    await page.getByRole('link', { name: 'deploy', exact: true }).click();
    await expect(page).toHaveURL(new RegExp(`/d/raw:${folder}/engineering/deploying-the-whole-story`));
    await expect(page.getByRole('heading', { name: 'Deploying: the whole story' }).first()).toBeVisible();

    // The page shows its picture, kept as its own file beside it.
    await expectImageShown(page, `/api/files/raw/${folder}/engineering/deploying-the-whole-story.files/architecture.png`);
    // What it could not keep is a note of its name.
    await expect(page.locator('.prose')).toContainText('[image: flow.svg]');

    // And it is listed among this person's imports.
    await page.goto('/import');
    await expect(page.locator('.history tbody tr').first()).toContainText(`raw:${folder}`);

    assertClean();
  });

  test('a Confluence page shows the image it had', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/import');

    const folder = `imports/eng-${Date.now()}`;
    await page.getByLabel('Export archive').setInputFiles(CONFLUENCE);
    await page.getByLabel(/Folder in Raw/).fill(folder);
    await page.getByRole('button', { name: 'Import', exact: true }).click();
    const job = page.getByTestId('import-job');
    await expect(job.getByTestId('import-summary')).toContainText('4 pages imported', { timeout: 30_000 });
    await expect(job.getByTestId('import-summary')).toContainText('1 image came with its page');

    // Filed under a number in the export; called by its name here.
    await page.goto(`/d/raw:${folder}/deploying`);
    await expect(page.getByRole('heading', { name: 'Deploying' }).first()).toBeVisible();
    await expectImageShown(page, `/api/files/raw/${folder}/deploying.files/pipeline.png`);

    assertClean();
  });

  test('shares the whole import as a folder', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page, [/ERR_NAME_NOT_RESOLVED|status\.acme\.example/]);
    await signIn(page);
    await page.goto('/import');

    const folder = `imports/shared-${Date.now()}`;
    await page.getByLabel('Export archive').setInputFiles(NOTION);
    await page.getByLabel(/Folder in Raw/).fill(folder);
    await page.getByRole('button', { name: 'Import', exact: true }).click();
    const job = page.getByTestId('import-job');
    await expect(job.getByTestId('import-summary')).toContainText('pages imported', { timeout: 30_000 });

    // Imported pages are private until shared; the folder is shared in one go.
    await job.getByRole('button', { name: 'Share this folder…' }).click();
    const dialog = page.getByRole('dialog', { name: 'Share this folder' });
    await expect(dialog).toBeVisible();
    await dialog.getByRole('combobox', { name: 'Share with' }).fill(DANA.email);
    await dialog.getByRole('option', { name: new RegExp(DANA.email.replace('.', '\\.')) }).first().click();
    await dialog.getByRole('button', { name: 'Share folder' }).click();
    await expect(page.getByText(/Shared raw:imports\/shared-\d+ with .*7 pages so far/)).toBeVisible();

    // Dana can read them now.
    await page.context().clearCookies();
    await signInAs(page, DANA);
    await page.goto(`/d/raw:${folder}/engineering`);
    await expect(page.getByRole('heading', { name: 'Engineering' }).first()).toBeVisible();

    assertClean();
  });

  test('refuses a file that is not an export archive', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page, [/400 \(Bad Request\)/]);
    await signIn(page);
    await page.goto('/import');

    await page.getByLabel('Export archive').setInputFiles({
      name: 'notes.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.4 not an archive'),
    });
    await page.getByRole('button', { name: 'Import', exact: true }).click();
    await expect(page.getByRole('alert')).toContainText('not a zip archive');

    assertClean();
  });
});
