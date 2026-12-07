import type { Server } from 'node:http';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn, signInAs } from './helpers';
import { startTranscriber } from './fixtures/transcriber';

// Saying who a transcript's speakers are (docs/adr/0067). The engine calls
// them Speaker 1 and Speaker 2; whoever added the recording, or someone its
// page is shared with, presses a name and types whose voice it is. Needs a server that transcribes: started with
// CODNA_TRANSCRIBE_URL pointing at the fake in fixtures/transcriber.ts.

let transcriber: { server: Server } | null = null;

test.beforeAll(async () => {
  try {
    transcriber = await startTranscriber();
  } catch {
    // The port is taken, most often by another run's fake.
    transcriber = null;
  }
});

test.afterAll(async () => {
  await new Promise<void>((resolve) => (transcriber ? transcriber.server.close(() => resolve()) : resolve()));
});

/** A second of silence as a WAV file. */
function wav(n = 48_000): Buffer {
  const b = Buffer.alloc(44 + n * 2);
  b.write('RIFF', 0);
  b.writeUInt32LE(36 + n * 2, 4);
  b.write('WAVEfmt ', 8);
  b.writeUInt32LE(16, 16);
  b.writeUInt16LE(1, 20);
  b.writeUInt16LE(1, 22);
  b.writeUInt32LE(48_000, 24);
  b.writeUInt32LE(96_000, 28);
  b.writeUInt16LE(2, 32);
  b.writeUInt16LE(16, 34);
  b.write('data', 36);
  b.writeUInt32LE(n * 2, 40);
  return b;
}

test('whoever uploaded a recording, and someone it is shared with, say who its speakers are', async ({ page, browser }) => {
  test.setTimeout(90_000);
  const assertClean = failOnConsoleErrors(page);
  await signIn(page);
  const policy = await (await page.request.get('/api/transcription')).json();
  test.skip(!policy.enabled, 'this server has no transcription service');

  await page.goto('/upload');
  await page.getByLabel('Files to upload').setInputFiles({ name: 'board-call.wav', mimeType: 'audio/wav', buffer: wav() });
  await page.getByRole('button', { name: /^Upload/ }).click();
  await page.getByTestId('upload-result').getByRole('link', { name: 'board-call' }).click();
  await expect(page.getByTestId('recording-status')).toContainText('Transcribed', { timeout: 60_000 });

  // The engine's labels open each paragraph, and can be pressed.
  const names = page.locator('.prose p > strong.speaker-name');
  await expect(names).toHaveCount(2);
  const [first, second] = await names.allTextContents();
  const said = await page.locator('.prose p').first().textContent();

  // Pressed in the transcript: a name is typed, and every line of theirs carries it.
  await names.first().click();
  const dialog = page.getByTestId('speaker-dialog');
  await expect(dialog.getByRole('heading')).toHaveText(`Who is ${first}?`);
  await dialog.getByLabel('Name').fill('Nino Beridze');
  await dialog.getByRole('button', { name: 'Name', exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(page.locator('.prose p').first().locator('strong')).toHaveText('Nino Beridze');
  // The words are the engine's still.
  await expect(page.locator('.prose p').first()).toHaveText(said!.replace(first, 'Nino Beridze'));
  const panel = page.getByTestId('recording-speakers');
  await expect(panel.getByRole('button')).toHaveText([/Nino Beridze/, new RegExp(second)]);

  // From the panel, the other speaker given the same name: the two become one.
  await panel.getByRole('button', { name: new RegExp(second) }).click();
  await dialog.getByLabel('Name').fill('Nino Beridze');
  await expect(page.getByTestId('speaker-joins')).toBeVisible();
  await dialog.getByLabel('Name').press('Enter');
  await expect(dialog).toBeHidden();
  await expect(panel.getByRole('button')).toHaveCount(1);
  await expect(page.locator('.prose')).not.toContainText(second);

  // The page gained a version for each name, and the engine's is in its history.
  const address = decodeURIComponent(new URL(page.url()).pathname.replace(/^\/d\//, ''));
  const doc = (await (await page.request.get(`/api/documents/${encodeURIComponent(address)}`)).json()).document;
  expect(doc.version).toBe(4);
  expect(doc.frontmatter.speakers).toEqual(['Nino Beridze']);
  expect(doc.frontmatter.named_speakers).toEqual({ 'Nino Beridze': [first, second] });

  // Someone it is shared with reads the names and can put one right: the
  // dialog says whose recording it is, and that they are told.
  const shared = await page.request.post('/api/share', {
    data: { documents: [doc.address], recipient: DANA.email, permission: 'read' },
  });
  expect(shared.ok(), await shared.text()).toBeTruthy();
  {
    const other = await browser.newContext();
    const theirs = await other.newPage();
    const theirsClean = failOnConsoleErrors(theirs);
    await signInAs(theirs, DANA);
    await theirs.goto(page.url());
    const theirNames = theirs.locator('.prose p > strong.speaker-name');
    await expect(theirNames.first()).toHaveText('Nino Beridze');
    await expect(theirs.getByTestId('recording-speakers').getByRole('button')).toHaveCount(1);
    await theirNames.first().click();
    const theirDialog = theirs.getByTestId('speaker-dialog');
    await expect(theirDialog.getByTestId('speaker-not-mine')).toBeVisible();
    await theirDialog.getByLabel('Name', { exact: true }).fill('Nino B.');
    await theirDialog.getByRole('button', { name: 'Name', exact: true }).click();
    await expect(theirDialog).toBeHidden();
    await expect(theirs.locator('.prose p').first().locator('strong')).toHaveText('Nino B.');
    theirsClean();
    await other.close();
  }
  // Whoever added the recording is told, and the history says who did it.
  const inbox = (await (await page.request.get('/api/me/notifications')).json()).notifications as
    { type: string; payload: { by_name?: string; document?: { address?: string } } }[];
  const told = inbox.filter((n) => n.type === 'recording.speakers_named');
  expect(told).toHaveLength(1);
  expect(told[0].payload.by_name).toBe('Dana');
  expect(told[0].payload.document?.address).toBe(doc.address);
  await page.goto('/inbox');
  await expect(page.getByText('Dana named speakers in the transcript of your recording')).toBeVisible();
  assertClean();
});

// A named voice is remembered, and named in the next recording (docs/adr/0067).
// The fake sends voiceprints with a file called "voices…": the same two voices
// each time, so the second upload has the first one's speakers in it.
test('a voice named once is named in the next recording, and forgotten when asked', async ({ page }) => {
  test.setTimeout(120_000);
  const assertClean = failOnConsoleErrors(page);
  await signIn(page);
  const policy = await (await page.request.get('/api/transcription')).json();
  test.skip(!policy.enabled, 'this server has no transcription service');
  // An earlier run's voice would name the first upload before anyone did.
  await page.request.post('/api/voices/forget', { data: { name: 'Tamar Lomidze' } });

  const upload = async (name: string) => {
    await page.goto('/upload');
    await page.getByLabel('Files to upload').setInputFiles({ name: `${name}.wav`, mimeType: 'audio/wav', buffer: wav(48_000 + name.length) });
    await page.getByRole('button', { name: /^Upload/ }).click();
    await page.getByTestId('upload-result').getByRole('link', { name }).click();
    await expect(page.getByTestId('recording-status')).toContainText('Transcribed', { timeout: 60_000 });
  };
  const stamp = Date.now().toString(36);

  // Named with the box ticked, as it comes: the voice is kept.
  await upload(`voices-monday-${stamp}`);
  const panel = page.getByTestId('recording-speakers');
  const dialog = page.getByTestId('speaker-dialog');
  await panel.getByRole('button', { name: /Speaker 1/ }).click();
  await expect(dialog.getByRole('heading')).toHaveText('Who is Speaker 1?');
  await expect(dialog.getByTestId('speaker-remember')).toBeChecked();
  await dialog.getByLabel('Name', { exact: true }).fill('Tamar Lomidze');
  await dialog.getByRole('button', { name: 'Name', exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(page.locator('.toast').filter({ hasText: 'Their voice is remembered' })).toBeVisible();

  // The next recording says so by itself, and says it was the voice that did.
  await upload(`voices-friday-${stamp}`);
  await expect(page.locator('.prose p').first().locator('strong')).toHaveText('Tamar Lomidze');
  const guessed = panel.getByRole('button', { name: /Tamar Lomidze/ });
  await expect(guessed).toContainText('by voice');
  await guessed.click();
  await expect(dialog.getByRole('heading')).toHaveText('Is this Tamar Lomidze?');
  await expect(dialog.getByTestId('speaker-by-voice')).toBeVisible();
  await dialog.getByRole('button', { name: 'Confirm', exact: true }).click();
  await expect(dialog).toBeHidden();
  await expect(panel.getByRole('button', { name: /Tamar Lomidze/ })).not.toContainText('by voice');
  const address = decodeURIComponent(new URL(page.url()).pathname.replace(/^\/d\//, ''));
  const doc = (await (await page.request.get(`/api/documents/${encodeURIComponent(address)}`)).json()).document;
  expect(doc.frontmatter.named_speakers).toEqual({ 'Tamar Lomidze': ['Speaker 1'] });
  expect(doc.frontmatter.recognised_speakers).toBeUndefined();

  // Settings lists whose voices are remembered, and forgets one when asked.
  await page.goto('/settings');
  const voices = page.getByTestId('voices');
  await expect(voices).toContainText('Tamar Lomidze · named in 2 recordings');
  await voices.getByRole('button', { name: 'Forget' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Forget', exact: true }).click();
  await expect(voices).toHaveCount(0);
  expect((await (await page.request.get('/api/voices')).json()).voices).toEqual([]);
  assertClean();
});
