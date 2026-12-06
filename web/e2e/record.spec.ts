import type { Server } from 'node:http';
import type { Page } from '@playwright/test';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, openNewMenu, signIn } from './helpers';
import { startTranscriber, type Received } from './fixtures/transcriber';

// Recording a meeting in the browser, with Chromium's fake microphone: a tone,
// granted without a prompt. The server under test transcribes through the
// fake service in fixtures/transcriber.ts when it was started with
// CODNA_TRANSCRIBE_URL pointing at it; without one, recordings are kept and
// their pages say they were not transcribed, and the specs check that instead.

test.use({
  permissions: ['microphone'],
  launchOptions: { args: ['--use-fake-ui-for-media-stream', '--use-fake-device-for-media-stream'] },
});

let transcriber: { server: Server; received: Received[] } | null = null;

test.beforeAll(async () => {
  try {
    transcriber = await startTranscriber();
  } catch {
    // The port is taken, most often by another run's fake: the server talks
    // to whichever is there.
    transcriber = null;
  }
});

test.afterAll(async () => {
  await new Promise<void>((resolve) => (transcriber ? transcriber.server.close(() => resolve()) : resolve()));
});

/** What the server under test says of transcription: whether it transcribes,
 *  and the notice people are shown while its service keeps recordings. */
async function policyOf(page: Page): Promise<{ enabled: boolean; mustTell: boolean; notice: string }> {
  const p = await (await page.request.get('/api/transcription')).json();
  return { enabled: Boolean(p.enabled), mustTell: Boolean(p.retained && p.notice), notice: p.notice ?? '' };
}

async function expectFiled(page: Page, enabled: boolean) {
  await expect(page).toHaveURL(/\/d\/raw:/, { timeout: 30_000 });
  const panel = page.getByTestId('recording-panel');
  await expect(panel).toBeVisible();
  await expect(panel.locator('audio, video')).toHaveCount(1);
  if (enabled) {
    // The page asks again while the transcript is on its way. Whatever the
    // service, each turn opens with who spoke and when.
    await expect(page.getByTestId('recording-status')).toContainText('Transcribed', { timeout: 60_000 });
    await expect(page.locator('.prose p').first()).toContainText(/\(\d+:\d\d\)/);
    await expect(page.locator('.prose p strong').first()).toBeVisible();
    // The fake here answers with this; a real service says what was said.
    if (transcriber?.received.length) {
      await expect(page.locator('.prose')).toContainText('Shall we start with the roadmap?');
    }
  } else {
    await expect(page.locator('.prose')).toContainText('not transcribed');
  }
}

test.describe('Recording a meeting', () => {
  test.setTimeout(90_000);

  test('records, keeps it in pieces as it goes, and files the transcript', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const { enabled, mustTell, notice } = await policyOf(page);

    await (await openNewMenu(page)).getByRole('menuitem', { name: 'Record a meeting' }).click();
    await expect(page).toHaveURL(/\/record$/);

    const title = `Roadmap sync ${Date.now()}`;
    await page.getByLabel('What is it').fill(title);
    const record = page.getByRole('button', { name: 'Record' });
    if (mustTell) {
      // The service keeps recordings, so the people in the room are told
      // first, and Record waits until whoever records says they were.
      await expect(page.getByTestId('recording-notice')).toContainText(notice);
      await expect(record).toBeDisabled();
      await page.getByLabel('I have told the people I am recording').check();
    }
    await record.click();

    await expect(page.getByRole('button', { name: 'Stop' })).toBeVisible();
    // A piece every five seconds, each sent as it comes.
    await expect(page.getByTestId('recording-sent')).toContainText(/^[2-9]\d* of/, { timeout: 20_000 });
    await expect(page.getByTestId('recording-clock')).not.toHaveText('0:00');
    await page.getByRole('button', { name: 'Stop' }).click();

    await expectFiled(page, enabled);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
    if (enabled && transcriber?.received.length) {
      const sent = transcriber.received.at(-1)!;
      expect(sent.type).toMatch(/^(audio|video)\/(webm|ogg|mp4)/);
      expect(sent.bytes).toBeGreaterThan(1000);
    }
    assertClean();
  });

  test('a recording whose tab closed is picked up where it stopped', async ({ page, context }) => {
    const assertClean = failOnConsoleErrors(page, [/Failed to fetch|ERR_INTERNET_DISCONNECTED|net::ERR/]);
    await signIn(page);
    const { enabled, mustTell } = await policyOf(page);
    await page.goto('/record');
    const title = `Offline standup ${Date.now()}`;
    await page.getByLabel('What is it').fill(title);
    if (mustTell) await page.getByLabel('I have told the people I am recording').check();
    await page.getByRole('button', { name: 'Record' }).click();
    await expect(page.getByTestId('recording-sent')).toContainText(/^[1-9]\d* of/, { timeout: 15_000 });

    // The network goes, the recording goes on, and its pieces stay on the
    // device. Then the tab is closed with them unsent.
    await context.setOffline(true);
    await expect(page.getByText(/Offline: pieces are kept on this device|could not be reached/)).toBeVisible({ timeout: 20_000 });
    await page.waitForTimeout(6000);
    assertClean();
    await page.close();
    await context.setOffline(false);

    const again = await context.newPage();
    await again.goto('/record');
    const left = again.getByTestId('unfinished-here').getByRole('listitem').filter({ hasText: title });
    await expect(left).toBeVisible();
    await expect(left).toContainText(/[1-9]\d* pieces to send/);
    await left.getByRole('button', { name: 'Send the rest' }).click();
    await again.getByRole('link', { name: 'Open its page' }).click({ timeout: 30_000 });
    await expectFiled(again, enabled);
    await expect(again.getByRole('heading', { level: 1 })).toHaveText(title);
  });

  test('an audio file uploaded with the rest becomes a recording', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const { enabled, notice } = await policyOf(page);
    await page.goto('/upload');
    await page.getByLabel('Files to upload').setInputFiles({ name: 'interview.wav', mimeType: 'audio/wav', buffer: wav(48_000) });
    if (notice) await expect(page.getByTestId('recording-notice')).toContainText(notice);
    await page.getByRole('button', { name: /^Upload/ }).click();
    const result = page.getByTestId('upload-result');
    await result.getByRole('link', { name: 'interview' }).click();
    await expectFiled(page, enabled);
    assertClean();
  });
});

/** A second of silence as a WAV file, n samples long. */
function wav(n: number): Buffer {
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
