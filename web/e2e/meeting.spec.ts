import type { Server } from 'node:http';
import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, openNewMenu, signIn, signInAs } from './helpers';
import { GUEST, startMeet, type FakeMeeting } from './fixtures/meet';
import { startTranscriber, type Received } from './fixtures/transcriber';

// Online meetings, against the fake meetings service in fixtures/meet.ts: the
// server under test holds meetings through it when it was started with
// CODNA_MEET_URL pointing at it, and without one offers no meetings, so the
// spec has nothing to check. It transcribes through the fake in
// fixtures/transcriber.ts when started with CODNA_TRANSCRIBE_URL; without one,
// the meeting's recording is kept untranscribed, and the spec checks that.

let meet: { server: Server; meetings: FakeMeeting[] } | null = null;
let transcriber: { server: Server; received: Received[] } | null = null;

test.beforeAll(async () => {
  // A port that is taken is most often another run's fake: the server talks
  // to whichever is there, and the checks on what the fake saw are skipped.
  meet = await startMeet().catch(() => null);
  transcriber = await startTranscriber().catch(() => null);
});

test.afterAll(async () => {
  for (const fake of [meet, transcriber]) {
    await new Promise<void>((resolve) => (fake ? fake.server.close(() => resolve()) : resolve()));
  }
});

test.describe('Meetings', () => {
  test.setTimeout(120_000);

  test('starts at once, invites a colleague, and files its recording with who said what', async ({ page, context, browser }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const instance = await (await page.request.get('/api/instance')).json();
    test.skip(instance.meetings !== true, 'the server under test has no meetings service (CODNA_MEET_URL)');
    const policy = await (await page.request.get('/api/transcription')).json();

    // New → Start a meeting starts it: the call opens in a new tab, and this
    // one goes to the meeting's page, named for when it started.
    const opened = context.waitForEvent('page');
    await (await openNewMenu(page)).getByRole('menuitem', { name: 'Start a meeting' }).click();
    const call = await opened;
    await call.waitForURL(/\/j\/ticket-/);
    await expect(call.getByRole('heading', { name: 'In the call' })).toBeVisible();
    await call.close();

    await expect(page).toHaveURL(/\/d\/raw:/, { timeout: 15_000 });
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(/^Meeting, \d{1,2} [A-Z][a-z]{2} \d\d:\d\d$/);
    await expect(page.locator('.prose')).toContainText('This meeting is in progress');
    const panel = page.getByTestId('recording-panel');
    await expect(panel.getByTestId('meeting-status')).toContainText(/Waiting for people to join|In the call/);
    await expect(panel.getByTestId('meeting-guest-link')).toContainText('/j/guest-');
    // The training notice is said on the meeting app's camera check, not here.
    if (policy.notice) await expect(panel).not.toContainText(policy.notice);

    // Renamed by whoever started it.
    const title = `Design review ${Date.now()}`;
    await panel.getByRole('button', { name: 'Rename the meeting' }).click();
    await panel.getByLabel("The meeting's name").fill(title);
    await panel.getByRole('button', { name: 'Rename', exact: true }).click();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);

    const started = meet?.meetings.at(-1);
    if (meet) {
      expect(started!.joins).toHaveLength(1);
      // The link the call shows members leads back to this page, with the
      // invite picker open.
      expect(started!.page_url).toMatch(/\/meetings\/[0-9a-f-]{36}\?invite$/);
      const link = new URL(started!.page_url);
      await page.goto(link.pathname + link.search);
      await expect(page).toHaveURL(/\/d\/raw:[^?]*$/);
      await expect(page.getByRole('dialog', { name: /Invite people/ })).toBeVisible();
    } else {
      await panel.getByRole('button', { name: 'Invite people' }).click();
    }

    // Inviting Dana shares the page with her and tells her.
    const dialog = page.getByRole('dialog', { name: /Invite people/ });
    await dialog.getByRole('combobox', { name: 'Whom to invite' }).fill(DANA.email);
    await dialog.getByRole('button', { name: 'Invite', exact: true }).click();
    await expect(dialog.getByTestId('invited')).toContainText('Invited: Dana.');
    await dialog.getByRole('button', { name: 'Close' }).click();

    // Wherever she is in CoDNA, a banner offers her the call.
    const other = await browser.newContext();
    const dana = await other.newPage();
    const danaClean = failOnConsoleErrors(dana);
    await signInAs(dana, DANA);
    const banner = dana.getByTestId('meeting-invite').filter({ hasText: title });
    await expect(banner).toContainText(`invites you to ${title}`);
    const danaCall = other.waitForEvent('page');
    await banner.getByRole('button', { name: 'Join' }).click();
    await (await danaCall).waitForURL(/\/j\/ticket-/);
    await expect(banner).toHaveCount(0);
    if (meet) expect(started!.joins.at(-1)).toBe('Dana');
    await dana.goto('/inbox');
    await expect(dana.locator('.feed li').filter({ hasText: `invited you to the meeting ${title}` })).toBeVisible();
    danaClean();
    await other.close();

    // While the call is on, what was said so far is transcribed onto the page
    // at once, for an AI tool to start on.
    if (meet && policy.enabled) {
      await panel.getByRole('button', { name: 'Transcribe so far' }).click();
      await expect(panel.getByTestId('meeting-parts')).toContainText('What was said up to 0:08 is transcribed below.', { timeout: 30_000 });
      await expect(page.locator('.prose')).toContainText('What was said up to 0:08 is transcribed below');
      expect(started!.asked).toEqual([started!.host.name]);
    }

    // Ending it for everyone brings the recording, and the transcript after it.
    await page.getByTestId('recording-panel').getByRole('button', { name: 'End for everyone' }).click();
    await page.getByRole('dialog', { name: /End the meeting/ }).getByRole('button', { name: 'End for everyone' }).click();
    const status = page.getByTestId('recording-status');
    if (policy.enabled) {
      await expect(status).toContainText('Transcribed', { timeout: 60_000 });
      if (meet && transcriber?.received.some((r) => r.speakers?.includes(GUEST))) {
        // Each person on their own track, so the transcript names them.
        await expect(page.locator('.prose')).toContainText(`This is ${GUEST} speaking.`);
        await expect(page.locator('.prose strong').filter({ hasText: started!.host.name }).first()).toBeVisible();
      }
    } else {
      await expect(status).toContainText('Kept, not transcribed', { timeout: 60_000 });
    }
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
    await expect(panel.locator('audio, video')).toHaveCount(1);
    await expect(panel.getByRole('button', { name: 'Join the call' })).toHaveCount(0);
    if (meet) {
      await expect.poll(() => started!.released).toBe(true);
      expect(started!.fetched).toContain('files/mix.wav');
    }
    assertClean();
  });

  test('is planned, moved to another day on the same link, then started now', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const instance = await (await page.request.get('/api/instance')).json();
    test.skip(instance.meetings !== true, 'the server under test has no meetings service (CODNA_MEET_URL)');

    await (await openNewMenu(page)).getByRole('menuitem', { name: 'Schedule a meeting' }).click();
    const plan = page.getByRole('dialog', { name: 'Schedule a meeting' });
    const title = `Review ${Date.now()}`;
    await plan.getByLabel('Name').fill(title);
    await plan.getByLabel('Time').fill('14:00');
    await plan.getByRole('button', { name: 'Schedule', exact: true }).click();
    await expect(page).toHaveURL(/\/d\/raw:/, { timeout: 15_000 });
    const panel = page.getByTestId('recording-panel');
    await expect(panel.getByTestId('meeting-status')).toHaveText('Planned for tomorrow at 14:00');
    const link = (await panel.getByTestId('meeting-guest-link').textContent()) ?? '';

    // Change time: the time it has now, to change; a day later, the same link.
    await panel.getByRole('button', { name: 'Change time' }).click();
    const move = page.getByRole('dialog', { name: 'Change the time' });
    await expect(move.getByLabel('Name')).toHaveCount(0);
    await expect(move.getByLabel('Time')).toHaveValue('14:00');
    const dayAfter = new Date();
    dayAfter.setDate(dayAfter.getDate() + 2);
    const two = (n: number) => String(n).padStart(2, '0');
    await move.getByLabel('Day').fill(`${dayAfter.getFullYear()}-${two(dayAfter.getMonth() + 1)}-${two(dayAfter.getDate())}`);
    await move.getByLabel('Time').fill('16:30');
    await move.getByRole('button', { name: 'Move', exact: true }).click();
    await expect(move).toBeHidden();
    await expect(panel.getByTestId('meeting-status')).toContainText('16:30', { timeout: 15_000 });
    await expect(panel.getByTestId('meeting-status')).not.toContainText('tomorrow');
    await expect(page.locator('.prose')).toContainText('16:30', { timeout: 15_000 });
    expect((await panel.getByTestId('meeting-guest-link').textContent()) ?? '').toBe(link);
    if (meet) {
      dayAfter.setHours(16, 30, 0, 0);
      expect(meet.meetings.at(-1)!.starts_at).toBe(dayAfter.toISOString());
    }

    // Start now: the call opens at once, and Join is there.
    await panel.getByRole('button', { name: 'Change time' }).click();
    await page.getByRole('dialog', { name: 'Change the time' }).getByRole('button', { name: 'Start now' }).click();
    await expect(panel.getByRole('button', { name: 'Join the call' })).toBeVisible({ timeout: 15_000 });
    await expect(page.locator('.prose')).toContainText('This meeting is in progress', { timeout: 15_000 });
    await expect(panel.getByRole('button', { name: 'Change time' })).toHaveCount(0);
    assertClean();
  });

  test('is planned for tomorrow, hands out its guest link now, and is called off', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    const instance = await (await page.request.get('/api/instance')).json();
    test.skip(instance.meetings !== true, 'the server under test has no meetings service (CODNA_MEET_URL)');

    // New → Schedule a meeting asks when: tomorrow at ten, to begin with.
    await (await openNewMenu(page)).getByRole('menuitem', { name: 'Schedule a meeting' }).click();
    const dialog = page.getByRole('dialog', { name: 'Schedule a meeting' });
    await expect(dialog.getByTestId('schedule-when')).toContainText('Tomorrow at 10:00, in your time zone');
    const title = `Budget review ${Date.now()}`;
    await dialog.getByLabel('Name').fill(title);
    await dialog.getByLabel('Time').fill('15:30');
    await expect(dialog.getByTestId('schedule-when')).toContainText('Tomorrow at 15:30');
    await dialog.getByRole('button', { name: 'Schedule', exact: true }).click();

    // Its page is there at once: when it is, the guest link, people to
    // invite; no call to join until it opens.
    await expect(page).toHaveURL(/\/d\/raw:/, { timeout: 15_000 });
    await expect(page.getByRole('heading', { level: 1 })).toHaveText(title);
    await expect(page.locator('.prose')).toContainText('This meeting is planned for');
    const panel = page.getByTestId('recording-panel');
    await expect(panel.getByTestId('meeting-status')).toHaveText('Planned for tomorrow at 15:30');
    await expect(panel.getByTestId('meeting-opens')).toContainText('The call opens at 15:20');
    await expect(panel.getByTestId('meeting-guest-link')).toContainText('/j/guest-');
    await expect(panel.getByRole('button', { name: 'Invite people' })).toBeVisible();
    await expect(panel.getByRole('button', { name: 'Join the call' })).toHaveCount(0);
    const planned = meet?.meetings.at(-1);
    if (meet) {
      const tomorrow = new Date();
      tomorrow.setDate(tomorrow.getDate() + 1);
      tomorrow.setHours(15, 30, 0, 0);
      expect(planned!.title).toBe(title);
      expect(planned!.starts_at).toBe(tomorrow.toISOString());
      expect(planned!.joins).toHaveLength(0);
    }

    // Called off: the page says so, and its link is let go of.
    await panel.getByRole('button', { name: 'Call off' }).click();
    await page.getByRole('dialog', { name: /Call off the meeting/ }).getByRole('button', { name: 'Call it off' }).click();
    await expect(page.locator('.prose')).toContainText('This meeting was called off before it began.', { timeout: 30_000 });
    await expect(panel.getByTestId('meeting-guest-link')).toHaveCount(0);
    if (meet) {
      expect(planned!.ended).toBe(true);
      await expect.poll(() => planned!.released).toBe(true);
    }
    assertClean();
  });
});
