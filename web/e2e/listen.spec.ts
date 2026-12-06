import type { Server } from 'node:http';
import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';
import { startTranscriber, type Received } from './fixtures/transcriber';

// Reading a page aloud (docs/speech.md). The server under test reads aloud
// through the fake in fixtures/transcriber.ts when it was started with
// CODNA_TRANSCRIBE_URL pointing at it; without one there is no Listen, and
// the spec checks that instead. Whether sound comes out is not looked at:
// some machines' Chromium cannot open audio at all. What is checked is the
// button, the player, and that the first piece arrives as audio.

let transcriber: { server: Server; received: Received[]; spoken: string[] } | null = null;

test.beforeAll(async () => {
  transcriber = await startTranscriber().catch(() => null);
});

test.afterAll(async () => {
  await new Promise<void>((resolve) => (transcriber ? transcriber.server.close(() => resolve()) : resolve()));
});

test('a page is read aloud in the player along the bottom', async ({ page }) => {
  const assertClean = failOnConsoleErrors(page);
  await signIn(page);
  const stamp = Date.now();
  const res = await page.request.post('/api/documents', {
    data: {
      space: 'wiki', path: `e2e/listen-${stamp}`, slug: 'minutes', title: `Minutes ${stamp}`,
      content: `# Minutes ${stamp}\n\nThe board met on Tuesday.\n\n\`\`\`sh\nmake deploy\n\`\`\`\n`,
    },
  });
  expect(res.ok(), await res.text()).toBeTruthy();
  const doc = (await res.json()).document as { id: string; address: string };
  const speaks = Boolean((await (await page.request.get('/api/instance')).json()).speech);

  await page.goto(`/d/${doc.address}`);
  await expect(page.getByRole('heading', { name: `Minutes ${stamp}` }).first()).toBeVisible();
  const listen = page.getByRole('button', { name: 'Listen', exact: true });
  if (!speaks) {
    await expect(listen).toHaveCount(0);
    assertClean();
    return;
  }

  const piece = page.waitForResponse((r) => r.url().includes(`/api/documents/${doc.id}/speech/0`));
  await listen.click();
  const player = page.getByRole('region', { name: 'Reading aloud' });
  await expect(player).toBeVisible();
  await expect(player).toContainText(`Minutes ${stamp}`);
  const answer = await piece;
  expect(answer.status()).toBeLessThan(300);
  expect(answer.headers()['content-type']).toBe('audio/mpeg');
  if (transcriber?.spoken.length) {
    // The title, then the words, and never the code.
    const said = transcriber.spoken.join('\n');
    expect(said).toContain(`Minutes ${stamp}.\n\nThe board met on Tuesday.`);
    expect(said).not.toContain('make deploy');
  }

  await player.getByRole('button', { name: 'Stop reading aloud' }).click();
  await expect(player).toHaveCount(0);
  assertClean();
});
