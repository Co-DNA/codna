import { afterEach, describe, expect, it, vi } from 'vitest';
import { forgetHandOffs, mailLink, MAX_COPY_BYTES, mountDashboards, SANDBOX, setMailFollower, tellDashboards } from './dashboard';
import { renderMarkdown } from './markdown';

const PAGE = 'Spend for each campaign.\n\n' +
  '![Campaigns](campaigns.files/dashboard.html)\n\n' +
  '## Data\n\n' +
  '```json stats\n[\n{"day":"2026-11-05","spend":120.5},\n{"day":"2026-11-06","spend":98}\n]\n```\n\n' +
  '```json target\n{\n  "spend": 100\n}\n```\n\n' +
  '```json\n{"an":"ordinary block"}\n```\n';

afterEach(() => document.body.replaceChildren());

function page(src = PAGE): HTMLElement {
  const root = document.createElement('div');
  root.innerHTML = renderMarkdown(src, 'output:dashboards/campaigns').html;
  document.body.append(root);
  return root;
}

describe('a page that shows a dashboard', () => {
  it('holds its place, where its line is, and points at its drawing', () => {
    const rendered = renderMarkdown(PAGE, 'output:dashboards/campaigns');
    expect(rendered.dashboards).toBe(1);
    const root = page();
    const figure = root.querySelector<HTMLElement>('figure.dashboard')!;
    expect(figure.dataset.src).toBe('/api/dashboards/output/dashboards/campaigns.files/dashboard.html');
    expect(figure.dataset.title).toBe('Campaigns');
    expect(PAGE.slice(Number(figure.dataset.mdFrom), Number(figure.dataset.mdTo))).toBe('![Campaigns](campaigns.files/dashboard.html)');
    expect(root.querySelector('img')).toBeNull();
  });

  it('folds its datasets away under their names, and leaves other code alone', () => {
    const root = page();
    const folded = Array.from(root.querySelectorAll('details.dataset > summary')).map((s) => s.textContent);
    expect(folded).toEqual(['stats · 2 rows', 'target · an object']);
    expect(root.querySelectorAll('details.dataset pre')).toHaveLength(2);
    expect(root.querySelector(':scope > .code pre')?.textContent).toContain('ordinary block');
  });

  it('draws only its own drawings, never one written into its HTML', () => {
    const root = page('![Theirs](../other.files/dashboard.html)\n\n' +
      '<figure class="dashboard" data-src="/api/dashboards/output/dashboards/other.files/dashboard.html"><div class="dashboard-frame"></div></figure>\n');
    expect(root.querySelector('[data-src]')).toBeNull();
    expect(root.querySelector('.img-missing')?.textContent).toBe('Theirs');
    mountDashboards(root, { theme: 'light', version: 1, refresher: null })();
    expect(root.querySelector('iframe')).toBeNull();
  });

  it('does not fold a page that shows no dashboard', () => {
    const root = page('```json stats\n[]\n```\n');
    expect(root.querySelector('details.dataset')).toBeNull();
  });

  it('draws nothing in the middle of text: its caption stands for it', () => {
    const root = page('See ![the dashboard](campaigns.files/dashboard.html) for spend.\n');
    expect(root.querySelector('figure.dashboard')).toBeNull();
    expect(root.querySelector('img')).toBeNull();
    expect(root.querySelector('.img-missing')?.textContent).toBe('the dashboard');
  });
});

describe('mountDashboards', () => {
  it('frames each drawing sandboxed, in the page’s colours, at its version', () => {
    const root = page();
    const stop = mountDashboards(root, { theme: 'dark', version: 4, refresher: null });
    const frame = root.querySelector<HTMLIFrameElement>('figure.dashboard iframe')!;
    expect(frame.getAttribute('sandbox')).toBe('allow-scripts');
    expect(SANDBOX).toBe('allow-scripts');
    expect(frame.getAttribute('src')).toBe('/api/dashboards/output/dashboards/campaigns.files/dashboard.html?theme=dark&v=4');
    expect(frame.title).toBe('Campaigns');

    // Mounted again with a new version, the same frame loads it.
    mountDashboards(root, { theme: 'dark', version: 5, refresher: null })();
    expect(root.querySelectorAll('iframe')).toHaveLength(1);
    expect(frame.getAttribute('src')).toContain('v=5');
    stop();
  });

  it('says what refreshes it, and offers its owner Refresh now', () => {
    const root = page();
    let asked = 0;
    const stop = mountDashboards(root, {
      theme: 'light', version: 1,
      refresher: {
        automation: 'Daily campaigns', refreshed_at: new Date().toISOString(), yours: true,
        id: 'a1', url: '/automations/a1', kind: 'schedule',
        last_failure: { at: new Date().toISOString(), error: 'the campaign database is down' },
      },
      onRefresh: () => asked++,
    });
    const caption = root.querySelector('.dashboard-caption')!;
    expect(caption.textContent).toContain('Refreshed just now by the automation “Daily campaigns”');
    expect(caption.querySelector('a[href="/automations/a1"]')).not.toBeNull();
    expect(caption.querySelector('.dashboard-failed')?.textContent).toContain('the campaign database is down');
    caption.querySelector<HTMLButtonElement>('.dashboard-refresh')!.click();
    expect(asked).toBe(1);
    stop();

    // Someone else is told only the automation's name, and when.
    mountDashboards(root, {
      theme: 'light', version: 1,
      refresher: { automation: 'Daily campaigns', refreshed_at: new Date().toISOString(), yours: false },
    })();
    expect(caption.querySelector('.dashboard-refresh')).toBeNull();
    expect(caption.querySelector('a[href^="/automations"]')).toBeNull();
  });

  it('is as tall as its drawing says, only from that drawing', () => {
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-height', height: 900 }, source: window }));
    expect(frame.style.height).not.toBe('900px');
    window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-height', height: 900.4 }, source: frame.contentWindow }));
    expect(frame.style.height).toBe('901px');
    window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-height', height: 99999 }, source: frame.contentWindow }));
    expect(frame.style.height).toBe('20000px');
    stop();
  });

  it('is unloaded while someone types in the page, keeping its place', async () => {
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const field = document.createElement('input');
    document.body.append(field);
    const src = frame.getAttribute('src');
    field.focus();
    expect(frame.style.display).toBe('none');
    expect(frame.getAttribute('src')).toBe('about:blank');
    expect(frame.parentElement!.hasAttribute('data-hidden')).toBe(true);
    // What it says of its height while hidden is not taken.
    window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-height', height: 130 }, source: frame.contentWindow }));
    field.blur();
    await new Promise((r) => setTimeout(r));
    expect(frame.style.display).toBe('');
    expect(frame.getAttribute('src')).toBe(src);
    expect(frame.style.height).not.toBe('130px');
    expect(frame.parentElement!.hasAttribute('data-hidden')).toBe(false);
    stop();
  });

  it('opens a web link it was clicked on in a tab it holds nothing of, and nothing else', async () => {
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const opened = vi.spyOn(window, 'open').mockReturnValue(null);
    const say = (href: unknown, source: MessageEventSource | null = frame.contentWindow) =>
      window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-open', href }, source }));
    clicked(true);
    say('https://example.com/report?q=1');
    say('javascript:alert(1)');
    say('data:text/html,hi');
    say('https://example.com/from-elsewhere', window);
    await new Promise((r) => setTimeout(r));
    expect(opened).toHaveBeenCalledTimes(1);
    expect(opened).toHaveBeenCalledWith('https://example.com/report?q=1', '_blank', 'noopener,noreferrer');
    opened.mockRestore();
    stop();
    clicked(false);
  });

  it("carries a drawing's request to change what the page keeps, and answers it", async () => {
    const root = page();
    const change = vi.fn(async (_drawing: string, changes: unknown[]) =>
      changes.map(() => ({ key: 'done.1', value: true, by: 'Dana', at: '2026-11-11T10:00:00Z' })));
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null, change });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const answered = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {});
    const say = (data: unknown, source: MessageEventSource | null = frame.contentWindow) =>
      window.dispatchEvent(new MessageEvent('message', { data, source }));

    say({ codna: 'dashboard-remember', ask: 1, key: 'done.1', value: true });
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(1));
    // The page says which drawing asked, from the frame it put there: the
    // message names neither a page nor a drawing.
    expect(change).toHaveBeenCalledWith('dashboard.html', [{ key: 'done.1', value: true }], undefined);
    expect(answered).toHaveBeenLastCalledWith(
      { codna: 'dashboard-answer', ask: 1, kept: [{ key: 'done.1', value: true, by: 'Dana', at: '2026-11-11T10:00:00Z' }], value: true }, '*');

    say({ codna: 'dashboard-add', ask: 2, key: 'votes', by: 2 });
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(2));
    expect(change).toHaveBeenLastCalledWith('dashboard.html', [{ key: 'votes', add: 2 }], undefined);

    // What cannot be a change is answered without asking the API, and a
    // request from anywhere but the page's own frame is not heard at all.
    say({ codna: 'dashboard-remember', ask: 3, key: 7, value: true });
    say({ codna: 'dashboard-add', ask: 4, key: 'votes', by: 'two' });
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(4));
    expect(answered.mock.calls[2][0]).toMatchObject({ ask: 3, error: expect.any(String) });
    expect(answered.mock.calls[3][0]).toMatchObject({ ask: 4, error: expect.any(String) });
    say({ codna: 'dashboard-remember', ask: 5, key: 'done.2', value: true }, window);
    say({ codna: 'dashboard-remember', key: 'done.2', value: true });
    await new Promise((r) => setTimeout(r));
    expect(change).toHaveBeenCalledTimes(2);
    expect(answered).toHaveBeenCalledTimes(4);
    stop();
  });

  it('tells a drawing why its change was not taken', async () => {
    const root = page();
    const stop = mountDashboards(root, {
      theme: 'light', version: 1, refresher: null,
      change: async () => { throw new Error('cannot change what this page keeps'); },
    });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const answered = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {});
    window.dispatchEvent(new MessageEvent('message', {
      data: { codna: 'dashboard-remember', ask: 1, key: 'a', value: 1 }, source: frame.contentWindow,
    }));
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(1));
    expect(answered.mock.calls[0][0]).toEqual({ codna: 'dashboard-answer', ask: 1, error: 'cannot change what this page keeps' });
    stop();
    answered.mockRestore();
    document.body.replaceChildren();

    // A page that carries no changes, as when looking as an agent, says so.
    const other = page();
    const stopOther = mountDashboards(other, { theme: 'light', version: 1, refresher: null });
    const otherFrame = other.querySelector<HTMLIFrameElement>('iframe')!;
    const refused = vi.spyOn(otherFrame.contentWindow!, 'postMessage').mockImplementation(() => {});
    window.dispatchEvent(new MessageEvent('message', {
      data: { codna: 'dashboard-remember', ask: 1, key: 'a', value: 1 }, source: otherFrame.contentWindow,
    }));
    await vi.waitFor(() => expect(refused).toHaveBeenCalledTimes(1));
    expect(refused.mock.calls[0][0]).toMatchObject({ ask: 1, error: expect.any(String) });
    stopOther();
  });

  it('passes what the page keeps now on to its drawings', () => {
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const told = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {});
    const state = { state: { 'done.1': true }, changed: { 'done.1': { by: 'Sam', at: '2026-11-11T10:00:00Z' } } };
    tellDashboards(root, state);
    expect(told).toHaveBeenCalledWith({ codna: 'dashboard-state', ...state }, '*');
    stop();
  });
});

describe('a dashboard that draws from data pages (adr/0042)', () => {
  it('says which data page a change is for, by the name the drawing gave, and answers for it', async () => {
    const root = page();
    const change = vi.fn(async () => [{ key: 'done.1', value: true, by: 'Dana', at: '2026-11-11T10:00:00Z' }]);
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null, change });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const answered = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {});
    window.dispatchEvent(new MessageEvent('message', {
      data: { codna: 'dashboard-remember', ask: 1, key: 'done.1', value: true, on: 'issues' }, source: frame.contentWindow,
    }));
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(1));
    expect(change).toHaveBeenCalledWith('dashboard.html', [{ key: 'done.1', value: true }], 'issues');
    expect(answered.mock.calls[0][0]).toMatchObject({ codna: 'dashboard-answer', ask: 1, on: 'issues', value: true });
    // A name that is not text names nothing: the change is for the page itself.
    window.dispatchEvent(new MessageEvent('message', {
      data: { codna: 'dashboard-add', ask: 2, key: 'votes', by: 1, on: { name: 'issues' } }, source: frame.contentWindow,
    }));
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(2));
    expect(change).toHaveBeenLastCalledWith('dashboard.html', [{ key: 'votes', add: 1 }], undefined);
    stop();
  });

  it('loads its drawing again when a data page has a new version', () => {
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 3, refresher: null });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    expect(frame.getAttribute('src')).toMatch(/\?theme=light&v=3$/);
    stop();
    const again = mountDashboards(root, { theme: 'light', version: 3, sources: 2, refresher: null });
    expect(frame.getAttribute('src')).toMatch(/\?theme=light&v=3&s=2$/);
    again();
  });

  it('passes on what its data pages keep, asked for each drawing by its name', async () => {
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const told = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {});
    const own = { state: { a: 1 }, changed: {} };
    const issues = { state: { 'done.1': true }, changed: { 'done.1': { by: 'Sam', at: '2026-11-11T10:00:00Z' } }, editable: true, version: 4 };
    const sourcesFor = vi.fn(async () => ({ ...own, bytes: 0, max_bytes: 1, editable: true, sources: { issues } }));
    await tellDashboards(root, own, sourcesFor);
    expect(sourcesFor).toHaveBeenCalledWith('dashboard.html');
    expect(told).toHaveBeenNthCalledWith(1, { codna: 'dashboard-state', ...own }, '*');
    expect(told).toHaveBeenNthCalledWith(2, { codna: 'dashboard-state', on: 'issues', state: issues.state, changed: issues.changed }, '*');
    stop();
  });
});

/** A dashboard's page at another address, for what is remembered by drawing. */
function pageAt(slug: string): HTMLElement {
  const root = document.createElement('div');
  root.innerHTML = renderMarkdown(`A dashboard.\n\n![Board](${slug}.files/dashboard.html)\n`, `output:dashboards/${slug}`).html;
  document.body.append(root);
  return root;
}

describe('what the review of 2026-11-11 found (adr/0042)', () => {
  afterEach(() => { clicked(false); forgetHandOffs(); });

  it('takes a no as final: the click on Cancel does not let the next request through', async () => {
    const followed: string[] = [];
    const restore = setMailFollower((mail) => followed.push(mail));
    const confirm = vi.fn(async () => false);
    const root = pageAt('refused');
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null, confirm });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const open = () => window.dispatchEvent(new MessageEvent('message', {
      data: { codna: 'dashboard-open', href: 'mailto:sam@example.com' }, source: frame.contentWindow,
    }));
    open();
    await vi.waitFor(() => expect(confirm).toHaveBeenCalledTimes(1));
    await new Promise((r) => setTimeout(r));
    // Pressing Cancel was a click, as the browser sees it.
    clicked(true);
    open();
    open();
    await new Promise((r) => setTimeout(r));
    expect(followed).toEqual([]);
    expect(confirm).toHaveBeenCalledTimes(1);
    stop();
    restore();
  });

  it('does not count a click on the page itself as a click in the drawing', async () => {
    const written: string[] = [];
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (t: string) => { written.push(t); } } });
    const confirm = vi.fn(async () => true);
    const root = pageAt('own-clicks');
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null, confirm });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const answered = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {});
    // The person clicks a control of the page; the browser now says "just
    // clicked", and a drawing asks to copy on the back of it.
    window.dispatchEvent(new Event('pointerdown'));
    clicked(true);
    window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-copy', ask: 'load.1', text: 'by itself' }, source: frame.contentWindow }));
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(1));
    // It was asked about, not done silently; here the person allowed it.
    expect(confirm).toHaveBeenCalledWith('copy');
    expect(written).toEqual(['by itself']);
    expect(answered.mock.calls[0][0]).toEqual({ codna: 'dashboard-answer', ask: 'load.1', value: true });
    stop();
  });

  it('refuses a drawing that asks for changes without end, past a few at once', async () => {
    const root = pageAt('flood');
    let release: (() => void) | undefined;
    const change = vi.fn(() => new Promise<never[]>((resolve) => { release = () => resolve([]); }));
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null, change });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const answered = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {});
    for (let i = 1; i <= 12; i++) {
      window.dispatchEvent(new MessageEvent('message', {
        data: { codna: 'dashboard-remember', ask: `load.${i}`, key: `k${i}`, value: i }, source: frame.contentWindow,
      }));
    }
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(4));
    expect(change).toHaveBeenCalledTimes(8);
    expect(answered.mock.calls[0][0]).toMatchObject({ ask: 'load.9', error: expect.any(String) });
    release?.();
    stop();
  });

  it('shows a publisher the links their drawing was not published to draw, with where each leads', () => {
    const root = pageAt('unnamed');
    const onName = vi.fn();
    const unnamed = {
      'dashboard.html': [
        { name: 'issues', id: '01a1', title: 'Issues <b>', address: 'output:pm/issues' },
        { name: 'beas' },
      ],
    };
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null, unnamed, onName });
    const notes = Array.from(root.querySelectorAll<HTMLElement>('.dashboard-unnamed'));
    expect(notes).toHaveLength(2);
    // The title is text, whatever it holds, and the address is shown beside it.
    expect(notes[0].textContent).toContain('was not published to draw issues. The link leads to output:pm/issues, titled “Issues <b>”.');
    expect(notes[0].querySelector('b')).toBeNull();
    notes[0].querySelector<HTMLButtonElement>('button')!.click();
    expect(onName).toHaveBeenCalledWith('dashboard.html', unnamed['dashboard.html'][0]);
    // One they cannot read is said, and cannot be named.
    expect(notes[1].textContent).toContain('beas, which is not there or which you cannot read');
    expect(notes[1].querySelector('button')).toBeNull();
    stop();

    // A name they had given another page is said to have been pointed
    // elsewhere, with both addresses.
    const moved = pageAt('unnamed-moved');
    const stopMoved = mountDashboards(moved, {
      theme: 'light', version: 1, refresher: null, onName,
      unnamed: { 'dashboard.html': [{ name: 'issues', id: '01a2', title: 'Issues', address: 'output:pm/x9', was_named: true, was: 'output:pm/issues' }] },
    });
    expect(moved.querySelector('.dashboard-unnamed')!.textContent)
      .toContain('You named issues for output:pm/issues. The link now leads to a different page: output:pm/x9, titled “Issues”.');
    stopMoved();

    // Nobody but the drawing's publisher is offered it.
    const other = pageAt('unnamed-reader');
    const stopOther = mountDashboards(other, { theme: 'light', version: 1, refresher: null, unnamed: { 'dashboard.html': unnamed['dashboard.html'] } });
    expect(other.querySelector('.dashboard-unnamed')).toBeNull();
    stopOther();
  });

  it('keeps a recipient given as a field of a mail link', () => {
    expect(mailLink('mailto:?to=dana@example.com&subject=Hello')).toBe('mailto:?to=dana%40example.com&subject=Hello');
  });
});

/** Whether the browser says the person just clicked, as the page asks it. */
function clicked(active: boolean) {
  Object.defineProperty(navigator, 'userActivation', { configurable: true, value: { isActive: active } });
}

describe('what a dashboard hands off (adr/0042)', () => {
  afterEach(() => { clicked(false); forgetHandOffs(); });

  it('keeps of a mail link who it is to, its subject, body, cc and bcc, and nothing else', () => {
    expect(mailLink('mailto:dana@example.com?subject=Report&body=Line%20one%0ALine%20two'))
      .toBe('mailto:dana@example.com?subject=Report&body=Line%20one%0ALine%20two');
    expect(mailLink('mailto:a@example.com,b@example.com?CC=c@example.com&attach=/etc/passwd&subject=1+1&subject=again'))
      .toBe('mailto:a@example.com,b@example.com?cc=c%40example.com&subject=1%2B1');
    expect(mailLink('mailto:dana@example.com')).toBe('mailto:dana@example.com');
    expect(mailLink('https://example.com')).toBeNull();
    expect(mailLink('msteams:/l/chat')).toBeNull();
    expect(mailLink(`mailto:dana@example.com?body=${'x'.repeat(9000)}`)).toBeNull();
  });

  it('opens a mail link right after a click, and asks first when there was none', async () => {
    const followed: string[] = [];
    const restore = setMailFollower((mail) => followed.push(mail));
    const confirm = vi.fn(async () => false);
    const say = vi.fn();
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null, confirm, say });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const open = (href: string) =>
      window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-open', href }, source: frame.contentWindow }));

    clicked(true);
    open('mailto:dana@example.com?subject=Hello&attach=x');
    await vi.waitFor(() => expect(followed).toEqual(['mailto:dana@example.com?subject=Hello']));
    expect(confirm).not.toHaveBeenCalled();

    // No click the browser saw: the person is asked, once, and says no.
    clicked(false);
    open('mailto:sam@example.com');
    open('mailto:sam@example.com');
    await new Promise((r) => setTimeout(r));
    expect(confirm).toHaveBeenCalledTimes(1);
    expect(confirm).toHaveBeenCalledWith('mail');
    expect(followed).toHaveLength(1);

    // Other kinds of link start nothing, clicked or not.
    clicked(true);
    open('msteams:/l/chat/0/0?users=dana@example.com');
    open('file:///etc/passwd');
    open(`mailto:dana@example.com?body=${'x'.repeat(9000)}`);
    await new Promise((r) => setTimeout(r));
    expect(followed).toHaveLength(1);
    expect(say).toHaveBeenCalledTimes(1);
    stop();
    restore();
  });

  it('opens a web page right after a click, and asks first when there was none', async () => {
    const opened = vi.spyOn(window, 'open').mockImplementation(() => null);
    const confirm = vi.fn(async () => false);
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null, confirm });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const open = (href: string) =>
      window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-open', href }, source: frame.contentWindow }));

    clicked(true);
    open('https://example.com/report');
    await vi.waitFor(() => expect(opened).toHaveBeenCalledTimes(1));
    expect(confirm).not.toHaveBeenCalled();

    // No click the browser saw: the person is asked, and says no.
    clicked(false);
    open('https://sign-in.example.net/');
    await new Promise((r) => setTimeout(r));
    expect(confirm).toHaveBeenCalledWith('link');
    expect(opened).toHaveBeenCalledTimes(1);
    stop();
    opened.mockRestore();
  });

  it('copies a drawing’s text after a click, says so, and never without one unless allowed', async () => {
    const written: string[] = [];
    Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (t: string) => { written.push(t); } } });
    const say = vi.fn();
    let allow = false;
    const confirm = vi.fn(async () => allow);
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null, confirm, say });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const answered = vi.spyOn(frame.contentWindow!, 'postMessage').mockImplementation(() => {});
    const copy = (ask: number, text: unknown) =>
      window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-copy', ask, text }, source: frame.contentWindow }));

    clicked(true);
    copy(1, 'Dear Dana,');
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(1));
    expect(written).toEqual(['Dear Dana,']);
    expect(answered.mock.calls[0][0]).toEqual({ codna: 'dashboard-answer', ask: 1, value: true });
    expect(say).toHaveBeenCalledWith('Copied from the dashboard');

    copy(2, 7);
    copy(3, 'x'.repeat(MAX_COPY_BYTES + 1));
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(3));
    expect(written).toHaveLength(1);

    // No click: asked once, refused, and not asked again.
    clicked(false);
    copy(4, 'by itself');
    copy(5, 'again');
    await vi.waitFor(() => expect(answered).toHaveBeenCalledTimes(5));
    expect(confirm).toHaveBeenCalledTimes(1);
    expect(confirm).toHaveBeenCalledWith('copy');
    expect(answered.mock.calls[4][0]).toMatchObject({ ask: 5, error: expect.any(String) });
    expect(written).toHaveLength(1);
    stop();
  });

  it('puts a drawing back where it said it was when it is loaded again', async () => {
    const root = page();
    const stop = mountDashboards(root, { theme: 'light', version: 1, refresher: null });
    const frame = root.querySelector<HTMLIFrameElement>('iframe')!;
    const at = (hash: unknown) =>
      window.dispatchEvent(new MessageEvent('message', { data: { codna: 'dashboard-at', hash }, source: frame.contentWindow }));
    at('#issue-42');
    expect(frame.dataset.src).toMatch(/dashboard\.html\?theme=light&v=1#issue-42$/);
    // What is no place in a page is not kept.
    at('javascript:alert(1)');
    expect(frame.dataset.src).toMatch(/v=1$/);
    at('#issue-42');
    stop();
    // The page at its next version loads it there.
    const again = mountDashboards(root, { theme: 'light', version: 2, refresher: null });
    expect(frame.getAttribute('src')).toMatch(/v=2#issue-42$/);
    at('');
    again();
  });
});
