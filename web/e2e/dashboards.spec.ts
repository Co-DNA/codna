import { expect, test } from './fixtures/test';
import { DANA, signIn, signInAs } from './helpers';

/* Dashboards (docs/adr/0036): a page whose drawing, HTML someone wrote, is
 * shown in a sandboxed frame over the data the page holds, as tall as what it
 * draws, and drawn again when the page's numbers change. */

const DRAWING = `<!doctype html>
<html><head><title>Campaigns</title>
<style>table{border-collapse:collapse}td,th{padding:4px 8px;border:1px solid var(--codna-border)}.tall{height:900px}</style>
</head><body>
<h1 id="title"></h1>
<table><thead><tr><th>Day</th><th>Spend</th></tr></thead><tbody id="rows"></tbody></table>
<p id="theme"></p>
<div class="tall"></div>
<script>
  document.getElementById('title').textContent = codna.page.title;
  document.getElementById('theme').textContent = 'theme ' + codna.theme + ', datasets ' + codna.datasets.join(' ');
  for (const row of codna.data('stats')) {
    const tr = document.createElement('tr');
    for (const cell of [row.day, row.spend]) {
      const td = document.createElement('td');
      td.textContent = String(cell);
      tr.append(td);
    }
    document.getElementById('rows').append(tr);
  }
</script>
</body></html>`;

test('a dashboard is drawn in its page, sandboxed, from the data the page holds', async ({ page }) => {
  await signIn(page);
  const slug = `campaigns-${Date.now()}`;
  const res = await page.request.post('/api/dashboards', {
    data: {
      document: `output:e2e/dashboards/${slug}`, title: 'Campaigns',
      description: 'Spend for each campaign over the last two days.',
      html: DRAWING,
      data: { stats: [{ day: '2026-11-05', spend: 120.5 }, { day: '2026-11-06', spend: 98 }] },
    },
  });
  expect(res.status(), await res.text()).toBe(201);
  const { document } = (await res.json()) as { document: { id: string; address: string } };

  await page.goto(`/d/${document.address}`);
  const figure = page.locator('figure.dashboard');
  await expect(figure).toBeVisible();
  const frame = page.frameLocator('figure.dashboard iframe');
  await expect(frame.locator('#title')).toHaveText('Campaigns');
  await expect(frame.locator('#rows tr')).toHaveCount(2);
  await expect(frame.locator('#rows tr').first()).toHaveText('2026-11-05120.5');
  await expect(frame.locator('#theme')).toHaveText(/datasets stats$/);

  // As tall as what it draws: no scrolling inside the frame.
  await expect.poll(async () => (await figure.locator('iframe').boundingBox())?.height ?? 0).toBeGreaterThan(900);

  // Sandboxed: an origin of its own, with nothing of the reader's.
  const drawn = page.frames().find((f) => f.url().includes('/api/dashboards/'))!;
  expect(drawn).toBeTruthy();
  const reach = await drawn.evaluate(() => {
    const tries: Record<string, string> = {};
    const attempt = (name: string, f: () => unknown) => {
      try {
        f();
        tries[name] = 'reached';
      } catch {
        tries[name] = 'refused';
      }
    };
    attempt('cookie', () => document.cookie);
    attempt('storage', () => localStorage.length);
    attempt('parent', () => window.parent.document.title);
    return { ...tries, origin: window.origin };
  });
  expect(reach).toEqual({ cookie: 'refused', storage: 'refused', parent: 'refused', origin: 'null' });

  // Its datasets fold away below it.
  await expect(page.locator('details.dataset > summary')).toHaveText(['stats · 2 rows']);

  // New numbers, published as the page's next version, are drawn at once.
  const again = await page.request.post('/api/dashboards', {
    data: { document: document.address, data: { stats: [{ day: '2026-11-07', spend: 7 }] } },
  });
  expect(again.ok(), await again.text()).toBeTruthy();
  await expect(frame.locator('#rows tr')).toHaveCount(1);
  await expect(frame.locator('#rows tr').first()).toHaveText('2026-11-077');
});

test('a dashboard is shown only to people who can read its page', async ({ page, browser }) => {
  await signIn(page);
  const slug = `private-${Date.now()}`;
  const res = await page.request.post('/api/dashboards', {
    data: { document: `output:e2e/dashboards/${slug}`, title: 'Private', description: 'Mine.', html: '<p id=x>secret</p>' },
  });
  expect(res.status(), await res.text()).toBe(201);

  const other = await browser.newPage();
  await signInAs(other, DANA);
  const drawing = await other.request.get(`/api/dashboards/output/e2e/dashboards/${slug}.files/dashboard.html`, {
    headers: { 'Sec-Fetch-Dest': 'iframe' },
  });
  expect(drawing.status()).toBe(404);
  await other.close();
});

test('an automation keeps a dashboard current, and its owner can refresh it from the page', async ({ page }) => {
  await signIn(page);
  const stamp = Date.now();
  const into = `output:e2e/dashboards/refreshed-${stamp}`;
  const published = await page.request.post('/api/dashboards', {
    data: { document: into, title: 'Refreshed', description: 'Kept current by an automation.', html: DRAWING, data: { stats: [] } },
  });
  expect(published.status(), await published.text()).toBe(201);
  const made = await page.request.post('/api/automations', {
    data: {
      name: `Refreshes ${stamp}`, kind: 'schedule', enabled: false, schedule: '0 9 * * *', timezone: 'UTC',
      script: `export default function ({ state, actions }) {
  const n = (state.n || 0) + 1
  actions.remember('n', n)
  actions.write({ into: '${into}', data: { stats: [{ day: 'run ' + n, spend: n * 10 }] } })
}`,
    },
  });
  expect(made.ok(), await made.text()).toBeTruthy();
  const { automation } = (await made.json()) as { automation: { id: string; name: string } };
  const first = await page.request.post(`/api/automations/${automation.id}/run`, { data: {} });
  expect(first.ok(), await first.text()).toBeTruthy();

  await page.goto(`/d/${into}`);
  const frame = page.frameLocator('figure.dashboard iframe');
  await expect(frame.locator('#rows tr')).toHaveText(['run 110']);
  const caption = page.locator('figure.dashboard .dashboard-caption');
  await expect(caption).toContainText(`Refreshed just now by the automation “${automation.name}”`);
  await expect(caption.getByRole('link', { name: `the automation “${automation.name}”` })).toHaveAttribute('href', `/automations/${automation.id}`);

  await caption.getByRole('button', { name: 'Refresh now' }).click();
  await expect(frame.locator('#rows tr')).toHaveText(['run 220']);
  await expect(caption.getByRole('button', { name: 'Refresh now' })).toBeEnabled();
});

test('what someone types in the page never reaches a dashboard that grabs the focus', async ({ page }) => {
  await signIn(page);
  const res = await page.request.post('/api/dashboards', {
    data: {
      document: `output:e2e/dashboards/grabs-${Date.now()}`, title: 'Grabs', description: 'Takes the focus.',
      html: '<input id="grab"><script>setInterval(function () { document.getElementById("grab").focus() }, 50)</script>',
    },
  });
  expect(res.status(), await res.text()).toBe(201);
  const { document } = (await res.json()) as { document: { address: string } };
  await page.goto(`/d/${document.address}`);
  const frame = page.frameLocator('figure.dashboard iframe');
  await expect(frame.locator('#grab')).toBeAttached();

  // A field of the page, as the share box or the search is.
  await page.evaluate(() => {
    const field = window.document.createElement('input');
    field.id = 'typed-here';
    window.document.querySelector('main')!.prepend(field);
  });
  await page.locator('#typed-here').click();
  await expect(page.locator('figure.dashboard .dashboard-frame')).toHaveAttribute('data-hidden', '');
  await page.keyboard.type('quarterly salaries', { delay: 40 });
  await expect(page.locator('#typed-here')).toHaveValue('quarterly salaries');

  // Typing done, the dashboard is back, and had none of it.
  await page.locator('#typed-here').blur();
  await expect(page.locator('figure.dashboard iframe')).toBeVisible();
  await expect(frame.locator('#grab')).toHaveValue('');
});

test("a dashboard's link opens in a tab the dashboard holds nothing of, and it opens no window itself", async ({ page, context }) => {
  await signIn(page);
  await context.route('https://example.com/**', (route) => route.fulfill({ contentType: 'text/html', body: '<p>elsewhere</p>' }));
  const res = await page.request.post('/api/dashboards', {
    data: {
      document: `output:e2e/dashboards/links-${Date.now()}`, title: 'Links', description: 'Has a link.',
      html: '<a id="source" href="https://example.com/report">Source</a> <button id="pop">Pop</button>' +
        '<p id="said"></p><script>document.getElementById("pop").onclick = function () {' +
        ' document.getElementById("said").textContent = window.open("https://example.com/popup") ? "opened" : "refused" }</script>',
    },
  });
  expect(res.status(), await res.text()).toBe(201);
  const { document } = (await res.json()) as { document: { address: string } };
  await page.goto(`/d/${document.address}`);
  const frame = page.frameLocator('figure.dashboard iframe');

  const tab = context.waitForEvent('page');
  await frame.locator('#source').click();
  const opened = await tab;
  await opened.waitForLoadState();
  expect(opened.url()).toBe('https://example.com/report');
  expect(await opened.evaluate(() => window.opener)).toBeNull();
  await opened.close();

  await frame.locator('#pop').click();
  await expect(frame.locator('#said')).toHaveText('refused');
});

test('a dashboard opens at the full width, and a reader can put any page back to the reading width', async ({ page }) => {
  await signIn(page);
  await page.setViewportSize({ width: 1440, height: 900 });
  const res = await page.request.post('/api/dashboards', {
    data: { document: `output:e2e/dashboards/wide-${Date.now()}`, title: 'Wide', description: 'Spend by day, for the width test.', html: DRAWING, data: { stats: [{ day: '2026-11-05', spend: 1 }] } },
  });
  expect(res.status(), await res.text()).toBe(201);
  const { document } = (await res.json()) as { document: { address: string } };
  const prose = page.locator('.prose');
  const width = async () => (await prose.boundingBox())!.width;

  await page.goto(`/d/${document.address}`);
  await expect(page.locator('figure.dashboard')).toBeVisible();
  const toggle = page.getByRole('button', { name: 'Full width' });
  await expect(toggle).toHaveAttribute('aria-pressed', 'true');
  expect(await width()).toBeGreaterThan(900);

  // Back to the measure, and kept so for this page.
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  expect(await width()).toBeLessThanOrEqual(720);
  await page.reload();
  await expect(page.locator('figure.dashboard')).toBeVisible();
  await expect(toggle).toHaveAttribute('aria-pressed', 'false');
  expect(await width()).toBeLessThanOrEqual(720);

  // No room for it on a narrow window.
  await page.setViewportSize({ width: 800, height: 900 });
  await expect(toggle).toHaveCount(0);
});
