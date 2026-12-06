import { expect, test } from './fixtures/test';
import { failOnConsoleErrors, signIn } from './helpers';

/** The shell by keyboard alone: going somewhere, putting the sidebar away,
 *  moving between the window's zones, and where focus is after a navigation.
 *  And the chat's place: beside the page, never over it, on anything wider
 *  than a phone. */
test.describe('The shell by keyboard', () => {
  test('G then a letter goes to a section, and says what may follow', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/');
    await page.locator('#main').focus();

    await page.keyboard.press('g');
    const hint = page.getByRole('status').filter({ hasText: 'Go to' });
    await expect(hint).toContainText('Inbox');
    await page.keyboard.press('i');
    await expect(page).toHaveURL(/\/inbox$/);
    await expect(hint).toHaveCount(0);

    // The page has focus after a navigation: the next Tab is in it, not
    // above the sidebar, and plain keys still work.
    await expect(page.locator('#main')).toBeFocused();
    await page.keyboard.press('g');
    await page.keyboard.press('a');
    await expect(page).toHaveURL(/\/automations$/);

    // A second key that completes nothing is a key of its own.
    await page.keyboard.press('g');
    await page.keyboard.press('/');
    await expect(page.locator('dialog[open] input').first()).toBeFocused();
    await page.keyboard.press('Escape');

    // The list of shortcuts shows the sequence as two keys in turn.
    await page.keyboard.press('?');
    await expect(page.getByRole('dialog', { name: 'Keyboard shortcuts' })).toContainText('then');
    assertClean();
  });

  test('a letter typed on a Georgian layout is read by its key', async ({ page }) => {
    await signIn(page);
    await page.goto('/');
    await page.locator('#main').focus();
    // What a Georgian layout sends for the G and I keys.
    const press = (key: string, code: string) =>
      page.evaluate(([k, c]) => window.dispatchEvent(new KeyboardEvent('keydown', { key: k, code: c, bubbles: true, cancelable: true })), [key, code]);
    await press('გ', 'KeyG');
    await press('ი', 'KeyI');
    await expect(page).toHaveURL(/\/inbox$/);
  });

  test('the sidebar is put away and brought back, and stays as it was left', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.goto('/');
    const sidebar = page.locator('#sidebar');
    await expect(sidebar).toBeVisible();

    await page.keyboard.press('ControlOrMeta+\\');
    await expect(sidebar).toHaveCount(0);
    const toggle = page.getByRole('button', { name: 'Show the sidebar' });
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    // The page takes the room.
    expect((await page.locator('#main').boundingBox())!.x).toBeLessThan(2);

    await page.reload();
    await expect(page.locator('main#main')).toBeVisible();
    await expect(sidebar).toHaveCount(0);

    await page.getByRole('button', { name: 'Show the sidebar' }).click();
    await expect(sidebar).toBeVisible();
    await expect(page.getByRole('button', { name: 'Hide the sidebar' })).toHaveAttribute('aria-expanded', 'true');
    assertClean();
  });

  test('F6 moves between the sidebar and the page', async ({ page }) => {
    await signIn(page);
    await page.goto('/inbox');
    await page.locator('#main').focus();
    await page.keyboard.press('F6');
    await expect(page.locator('#sidebar').getByRole('link', { name: /Inbox/ })).toBeFocused();
    await page.keyboard.press('F6');
    await expect(page.locator('#main')).toBeFocused();
  });

  test('the chat has its own column beside the page, and the sidebar gives way to it', async ({ page }) => {
    await signIn(page);
    const side = page.locator('.chat-side');
    const beside = async () => {
      const [m, c] = [(await page.locator('#main').boundingBox())!, (await side.boundingBox())!];
      return { page: Math.round(m.width), gap: Math.round(c.x - (m.x + m.width)) };
    };

    // Room for all three: nothing gives way.
    await page.setViewportSize({ width: 1280, height: 800 });
    await page.goto('/');
    await page.getByRole('button', { name: 'Ask', exact: true }).click();
    await expect(side).toHaveClass(/docked/);
    await expect(page.locator('#sidebar')).toBeVisible();
    expect((await beside()).gap).toBeGreaterThanOrEqual(0);
    await page.keyboard.press('ControlOrMeta+j');
    await expect(side).toHaveCount(0);

    // A smaller window: the chat still has its column, the sidebar steps
    // aside for it, and comes back when the chat closes.
    for (const width of [1000, 860, 760]) {
      await page.setViewportSize({ width, height: 800 });
      await page.getByRole('button', { name: 'Ask', exact: true }).click();
      await expect(side).toHaveClass(/docked/);
      await expect(page.locator('#sidebar')).toHaveCount(0);
      const at = await beside();
      expect(at.gap, `${width}px: the chat is beside the page`).toBeGreaterThanOrEqual(0);
      expect(at.page, `${width}px: the page keeps its room`).toBeGreaterThanOrEqual(400);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth), `${width}px: no sideways scroll`).toBe(true);
      await page.keyboard.press('ControlOrMeta+j');
      await expect(side).toHaveCount(0);
      if (width >= 800) await expect(page.locator('#sidebar')).toBeVisible();
    }

    // Only a phone has no room for both: there the chat is over the page.
    await page.setViewportSize({ width: 600, height: 800 });
    await page.getByRole('button', { name: 'Ask', exact: true }).click();
    await expect(side).toBeVisible();
    await expect(side).not.toHaveClass(/docked/);
  });

  test('the chat is made wider by its edge, keeps that width, and gives it back on a double click', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    await signIn(page);
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/');
    await page.getByRole('button', { name: 'Ask', exact: true }).click();
    const side = page.locator('.chat-side');
    await expect(side).toHaveClass(/docked/);
    const width = async () => Math.round((await side.boundingBox())!.width);
    const usual = await width();
    const edge = page.getByRole('separator', { name: 'Chat width' });
    await expect(edge).toHaveAttribute('aria-valuenow', String(usual));

    // Dragged leftward, it is wider, and the page beside it narrower.
    const box = (await edge.boundingBox())!;
    await page.mouse.move(box.x + box.width / 2, box.y + 300);
    await page.mouse.down();
    await page.mouse.move(box.x + box.width / 2 - 120, box.y + 300, { steps: 6 });
    await page.mouse.up();
    await expect.poll(width).toBe(usual + 120);
    expect(await page.evaluate(() => localStorage.getItem('codna.chat-width'))).toBe(String(usual + 120));
    const [m, c] = [(await page.locator('#main').boundingBox())!, (await side.boundingBox())!];
    expect(Math.round(c.x - (m.x + m.width))).toBeGreaterThanOrEqual(0);

    // From the keyboard: a step narrower.
    await edge.focus();
    await page.keyboard.press('ArrowRight');
    await expect.poll(width).toBe(usual + 104);

    // Kept: opened again after a reload, the chat has that width at once.
    // Closed first, so the page does not reopen it while the test opens it.
    await page.keyboard.press('ControlOrMeta+j');
    await expect(side).toHaveCount(0);
    await page.reload();
    const ask = page.getByRole('button', { name: 'Ask', exact: true });
    await expect(ask).toBeVisible();
    await ask.click();
    await expect(side).toHaveClass(/docked/);
    await expect.poll(width).toBe(usual + 104);

    // Never so wide that the page has less than 480px.
    const again = (await edge.boundingBox())!;
    await page.mouse.move(again.x + again.width / 2, again.y + 300);
    await page.mouse.down();
    await page.mouse.move(40, again.y + 300, { steps: 6 });
    await page.mouse.up();
    await expect.poll(async () => Math.round((await page.locator('#main').boundingBox())!.width)).toBeGreaterThanOrEqual(480);
    expect(await width()).toBeLessThanOrEqual(720);

    // A double click gives the width back to the window.
    await edge.dblclick();
    await expect.poll(width).toBe(usual);
    expect(await page.evaluate(() => localStorage.getItem('codna.chat-width'))).toBeNull();
    assertClean();
  });

  test("a document's outline stays on the page when the chat is beside it", async ({ page }) => {
    await signIn(page);
    await page.setViewportSize({ width: 1440, height: 900 });
    await page.goto('/d/wiki:codna/permissions');
    const outline = page.getByRole('navigation', { name: 'On this page' });
    await expect(outline).toBeVisible();
    await page.getByRole('button', { name: 'Ask', exact: true }).click();
    const side = page.locator('.chat-side');
    await expect(side).toHaveClass(/docked/);
    // At the page's right edge, not the window's, where the chat now is.
    const [o, c] = [(await outline.boundingBox())!, (await side.boundingBox())!];
    expect(Math.round(c.x - (o.x + o.width))).toBeGreaterThanOrEqual(0);
  });
});
