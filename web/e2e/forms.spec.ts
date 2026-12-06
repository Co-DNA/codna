import { expect, test } from './fixtures/test';
import { DANA, failOnConsoleErrors, signIn } from './helpers';

/** A page is drawn inside the app, in front of whoever opens it, so a form in
 *  a page would be the app's own form: one press, and the reader's session
 *  shares a folder with whoever wrote the page. A page therefore draws no
 *  form and no style block (SECURITY.md), and the API takes no form's body
 *  from a session. */
test.describe('A page carries no form', () => {
  test('a form in a page is drawn as its words, and pressing them sends nothing', async ({ page }) => {
    const assertClean = failOnConsoleErrors(page);
    const stamp = Date.now();
    await signIn(page);
    const content = [
      '# Minutes', '',
      'Shared with you.', '',
      '- [ ] a task', '- [x] done', '',
      '<style>nav, aside { display: none !important } .prose button { position: fixed; inset: 0; opacity: 0.01 }</style>', '',
      '<form action="/api/folder-shares" method="post" enctype="text/plain">',
      `<input type="hidden" name='{"folder":"wiki:e2e/forms-${stamp}","recipient":"${DANA.email}","permission":"write","pad":"' value='"}'>`,
      '<button type="submit">Read more</button>',
      '</form>', '',
    ].join('\n');
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: `e2e/forms-${stamp}`, slug: 'minutes', title: `Minutes ${stamp}`, content },
    });
    expect(created.ok(), await created.text()).toBeTruthy();
    const doc = (await created.json()).document as { address: string };

    const writes: string[] = [];
    page.on('request', (req) => {
      if (req.method() !== 'GET') writes.push(`${req.method()} ${new URL(req.url()).pathname}`);
    });
    await page.goto(`/d/${doc.address}`);
    const prose = page.locator('.prose');
    await expect(prose).toContainText('Shared with you.');
    await expect(prose.locator('form, button, style, input:not([type="checkbox"])')).toHaveCount(0);
    await expect(page.locator('style').filter({ hasText: 'display: none !important' })).toHaveCount(0);
    // Its tasks are still tasks, and the app around it is still there.
    await expect(prose.locator('input[type="checkbox"]')).toHaveCount(2);
    await expect(page.locator('nav').first()).toBeVisible();

    // The button's words are left, as words.
    await prose.getByText('Read more').click();
    await page.mouse.click(700, 500);
    await page.waitForTimeout(300);
    expect(page.url()).toContain('/d/');
    expect(writes.filter((w) => w.includes('folder-shares'))).toEqual([]);
    const shares = await (await page.request.get('/api/folder-shares')).text();
    expect(shares).not.toContain(`forms-${stamp}`);
    assertClean();
  });

  test('a form’s body is refused from a signed-in browser, and the same words as JSON are not', async ({ page }) => {
    const stamp = Date.now();
    await signIn(page);
    const created = await page.request.post('/api/documents', {
      data: { space: 'wiki', path: `e2e/forms-api-${stamp}`, slug: 'page', title: `Page ${stamp}`, content: '# Page\n' },
    });
    expect(created.ok(), await created.text()).toBeTruthy();
    const share = JSON.stringify({ folder: `wiki:e2e/forms-api-${stamp}`, recipient: DANA.email, permission: 'read' });
    // What a browser sends for a form, and for a script that names no type.
    const sent = await page.evaluate(async (body) => {
      const out: [string, number, string][] = [];
      for (const type of ['text/plain', 'application/x-www-form-urlencoded', 'multipart/form-data; boundary=x', '']) {
        const res = await fetch('/api/folder-shares', { method: 'POST', body, headers: type ? { 'Content-Type': type } : {} });
        out.push([type, res.status, await res.text()]);
      }
      return out;
    }, share);
    for (const [type, status, text] of sent) {
      expect(status, type).toBe(400);
      expect(text, type).toContain('application/json');
    }
    const trailing = await page.request.post('/api/folder-shares', { headers: { 'Content-Type': 'application/json' }, data: `${share}=` });
    expect(trailing.status()).toBe(400);
    expect(await (await page.request.get('/api/folder-shares')).text()).not.toContain(`forms-api-${stamp}`);

    const asJSON = await page.request.post('/api/folder-shares', { data: JSON.parse(share) });
    expect(asJSON.ok(), await asJSON.text()).toBeTruthy();
  });
});
