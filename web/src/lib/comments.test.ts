import { describe, expect, it } from 'vitest';
import { locate, markThreads, projectSource, selectionInSource } from './comments';
import { renderLocated } from './markdown';
import type { CommentThread } from './types';

function prose(md: string): HTMLElement {
  const el = document.createElement('div');
  el.innerHTML = renderLocated(md);
  document.body.replaceChildren(el);
  return el;
}

function thread(md: string, quote: string, id = 't1', from = 0): CommentThread {
  const start = md.indexOf(quote, from);
  return {
    id, quote, prefix: '', suffix: '', start, end: start + quote.length, detached: false, version: 1,
    status: 'open', opened_by: { name: 'Dana' }, created_at: '', updated_at: '', can_resolve: true,
    can_delete: true, comments: [],
  };
}

describe('what a reader sees of markdown', () => {
  it('leaves out marks, link addresses and list numbers', () => {
    const md = '1. See **the** [runbook](ops/runbook.md) now';
    const p = projectSource(md);
    expect(p.text).toBe('Seetherunbooknow');
    expect(md[p.pos[0]]).toBe('S');
  });
});

describe('a selection while reading', () => {
  it('is found in the markdown with the marks inside it', () => {
    const md = '# Plan\n\nThe cut-over happens **after** the DNS change.\n\nCheck the DNS change twice.\n';
    const el = prose(md);
    const p = el.querySelectorAll('p')[0];
    const r = document.createRange();
    // "happens after the" across the <strong>.
    const first = p.firstChild as Text;
    r.setStart(first, first.data.indexOf('happens'));
    const last = p.lastChild as Text;
    r.setEnd(last, ' the'.length);
    const got = selectionInSource(el, md, r);
    expect(got?.quote).toBe('happens **after** the');
    expect(got?.start).toBe(md.indexOf('happens'));
  });

  it('picks the occurrence the reader selected, not the first', () => {
    const md = 'the DNS change and the DNS change.\n';
    const el = prose(md);
    const t = el.querySelector('p')!.firstChild as Text;
    const r = document.createRange();
    const second = t.data.lastIndexOf('DNS');
    r.setStart(t, second);
    r.setEnd(t, second + 3);
    expect(selectionInSource(el, md, r)?.start).toBe(md.lastIndexOf('DNS'));
  });
});

describe('marks in the reading view', () => {
  it('wraps the passage, and only the second of two', () => {
    const md = 'A **bold** move.\n\nA bold move.\n';
    const el = prose(md);
    const got = markThreads(el, md, [thread(md, 'bold move', 't2', md.indexOf('\n\n'))]);
    expect(got.has('t2')).toBe(true);
    const marks = el.querySelectorAll('mark.comment-mark');
    expect(Array.from(marks).map((m) => m.textContent).join('')).toBe('bold move');
    expect(marks[0].closest('p')).toBe(el.querySelectorAll('p')[1]);
  });

  it('marks across inline marks, and leaves detached threads alone', () => {
    const md = 'Keep **this** safe.\n';
    const el = prose(md);
    const detached = { ...thread(md, 'safe'), id: 'gone', detached: true };
    markThreads(el, md, [thread(md, 'Keep **this**'), detached]);
    const text = Array.from(el.querySelectorAll('mark')).map((m) => m.textContent).join('');
    expect(text).toBe('Keep this');
    // Marking again first takes the old marks away.
    markThreads(el, md, []);
    expect(el.querySelectorAll('mark').length).toBe(0);
    expect(el.textContent).toContain('Keep this safe.');
  });
});

describe('finding a quote in edited text', () => {
  it('prefers matching surroundings, then nearness', () => {
    const text = 'alpha beta. gamma beta. delta beta.';
    expect(locate(text, 'beta', 'gamma ', '. delta', -1)).toBe(18);
    expect(locate(text, 'beta', '', '', 30)).toBe(30);
    expect(locate(text, 'omega', '', '', 0)).toBe(-1);
  });
});

describe('a quote as a reader reads it', () => {
  it('leaves out inline marks and link addresses', async () => {
    const { readable } = await import('./comments');
    expect(readable('happens **after** the [DNS](ops/dns.md) change')).toBe('happens after the DNS change');
    expect(readable('2. Check `dig` *twice*')).toBe('Check dig twice');
    expect(readable('snake_case stays')).toBe('snake_case stays');
  });
});
