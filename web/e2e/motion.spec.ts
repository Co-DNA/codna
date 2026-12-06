import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

/** With motion on, as most people have it: a navigation crosses the page over
 *  while the shell stays, and none of it gets in the way of what comes next. */
test.describe('Motion', () => {
  test.use({ contextOptions: { reducedMotion: 'no-preference' } });

  test('a navigation moves only the page, ends where it should, and a key ends it early', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/');
    await expect(page.locator('main#main')).toBeVisible();

    // The page is the part that moves; the rest is the still root.
    expect(await page.evaluate(() => getComputedStyle(document.getElementById('main')!).viewTransitionName)).toBe('page');

    // Forward into a document: the transition runs, and the page is the
    // document when it is done.
    await page.goto('/browse?space=wiki&all=1');
    await expect(page.locator('main a[href^="/d/"]').first()).toBeVisible();
    const ran = page.evaluate(() => new Promise<string>((resolve) => {
      const start = document.startViewTransition.bind(document);
      document.startViewTransition = ((update: () => Promise<void>) => {
        const t = start(update);
        t.finished.then(() => resolve(document.documentElement.dataset.nav ?? ''), () => resolve('skipped'));
        return t;
      }) as typeof document.startViewTransition;
    }));
    await page.locator('main a[href^="/d/"]').first().click();
    await expect(page).toHaveURL(/\/d\//);
    expect(await ran).toBe('forward');
    await expect(page.locator('#main')).toBeFocused();

    // Going back comes down instead, and a key pressed on the way ends the
    // move at once and still does its own work.
    await page.goBack();
    await expect(page).toHaveURL(/\/browse/);
    expect(await page.evaluate(() => document.documentElement.dataset.nav)).toBe('back');
    await page.locator('#main').focus();
    await page.keyboard.press('g');
    await page.keyboard.press('i');
    await page.keyboard.press('?');
    await expect(page).toHaveURL(/\/inbox$/);
    await expect(page.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeVisible();

    // A dialog leaves over a moment, and is gone.
    await page.keyboard.press('Escape');
    await expect(page.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeHidden();
    assertClean();
  });

  test('a row opened grows its title into the page’s, which stands there before the page does', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/browse?space=wiki&all=1');
    const row = page.locator('main .list-rows a.list-row-main[href^="/d/"]').first();
    await expect(row).toBeVisible();
    const title = (await row.locator('.list-row-title').textContent())!.trim();

    // The page itself is held back, to see what stands there meanwhile.
    await page.route('**/api/documents/by-address*', async (route) => {
      await new Promise((r) => setTimeout(r, 700));
      await route.continue();
    });
    // The parts the move was made of.
    const parts = page.evaluate(() => new Promise<string[]>((resolve) => {
      const start = document.startViewTransition.bind(document);
      document.startViewTransition = ((update: () => Promise<void>) => {
        const t = start(update);
        t.ready.then(
          () => resolve(document.getAnimations().map((a) => (a.effect as KeyframeEffect).pseudoElement ?? '')),
          () => resolve([]),
        );
        return t;
      }) as typeof document.startViewTransition;
    }));
    await row.click();
    await expect(page).toHaveURL(/\/d\//);
    // The title was a part of its own, between the row and the page.
    expect(await parts).toContain('::view-transition-group(title)');
    // It is the page's title already, with the text still on its way.
    const heading = page.locator('main h1.page-title');
    await expect(heading).toHaveText(title);
    await expect(page.locator('main .loading')).toBeVisible();
    // The page arrives under the same title, and the naming is over.
    await expect(page.locator('main .loading')).toHaveCount(0);
    await expect(heading).toHaveText(title);
    await expect.poll(() => page.evaluate(() => 'navTitle' in document.documentElement.dataset)).toBe(false);
    assertClean();
  });

  test('the chat takes its room over a moment and the page ends beside it', async ({ page }) => {
    await signIn(page);
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto('/');
    const before = (await page.locator('#main').boundingBox())!.width;
    // The chat's width every frame from the press on: it grows through the
    // widths between, rather than standing there whole at once.
    await page.evaluate(() => {
      const w = window as unknown as { chatWidths: number[] };
      w.chatWidths = [];
      const t0 = performance.now();
      const look = () => {
        const side = document.querySelector('.chat-side');
        if (side) w.chatWidths.push(Math.round(side.getBoundingClientRect().width));
        if (performance.now() - t0 < 1000) requestAnimationFrame(look);
      };
      requestAnimationFrame(look);
    });
    await page.getByRole('button', { name: 'Ask', exact: true }).click();
    const side = page.locator('.chat-side');
    await expect(side).toHaveClass(/docked/);
    await page.waitForTimeout(1000);
    const widths = await page.evaluate(() => (window as unknown as { chatWidths: number[] }).chatWidths);
    const full = Math.max(...widths);
    expect(full).toBeGreaterThanOrEqual(320);
    expect(widths.filter((w) => w > 20 && w < full - 20).length).toBeGreaterThan(0);
    // Once it has settled (the shell says while it is moving) the page is
    // narrower by the chat's width, and the two do not overlap. Both are
    // measured in one look, so neither has moved on since the other.
    await expect(page.locator('.shell')).not.toHaveClass(/shifting/);
    const { main, chat } = await page.evaluate(() => ({
      main: document.getElementById('main')!.getBoundingClientRect().toJSON(),
      chat: document.querySelector('.chat-side')!.getBoundingClientRect().toJSON(),
    }));
    expect(Math.round(chat.width)).toBeGreaterThanOrEqual(320);
    expect(main.width).toBeLessThan(before - 300);
    expect(Math.round(chat.x - (main.x + main.width))).toBeGreaterThanOrEqual(0);
    // The window does not bounce past its ends, which would carry the
    // sidebar and the chat off with it.
    expect(await page.evaluate(() => getComputedStyle(document.documentElement).overscrollBehaviorY)).toBe('none');
  });
});
