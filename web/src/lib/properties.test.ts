import { describe, expect, it } from 'vitest';
import { dateOf, labelOf, propertyRows, showValue, shownProperties } from './properties';

describe('shownProperties', () => {
  it('shows a wiki page’s keys in order, leaving out the empty ones', () => {
    const front = { company: '[Evex](../evex.md)', empty: '', none: null, owner: 'ops', nothing: [], blank: {}, open: false };
    expect(shownProperties(front, 'wiki').map(([k]) => k)).toEqual(['company', 'owner', 'open']);
    expect(shownProperties(undefined, 'wiki')).toEqual([]);
  });

  it('shows nothing on a raw page CoDNA made from a file or a recording', () => {
    const recording = { converter: 'transcription', engine: 'gemini', language: 'ka', length: '5:23', transcription: 'done' };
    expect(shownProperties(recording, 'raw')).toEqual([]);
    expect(shownProperties({ original_filename: 'a.pdf', mime_type: 'application/pdf', pages: 4 }, 'raw')).toEqual([]);
  });

  it('shows an imported note’s own keys, without what the import wrote', () => {
    const imported = {
      imported_from: 'obsidian', source_id: 'People/Ana.md', original_filename: 'People/Ana.md', archive: 'vault.zip',
      import_id: '0190', ingested_at: '2026-11-17T08:00:00Z', company: '[Evex](../evex.md)', role: 'CTO',
    };
    expect(shownProperties(imported, 'raw').map(([k]) => k)).toEqual(['company', 'role']);
  });

  it('keeps a key named like an import’s on a page that was not imported', () => {
    expect(shownProperties({ archive: 'yes' }, 'wiki')).toEqual([['archive', 'yes']]);
  });
});

describe('propertyRows', () => {
  const at = 'wiki:people/ana';
  const kinds = (front: Record<string, unknown>) => propertyRows(front, 'wiki', at).map((r) => `${r.key}:${r.kind}`);

  it('says what each value is', () => {
    expect(kinds({
      a_text: 'Chief technology officer', b_link: '[Evex](../evex.md)', c_url: 'https://evex.ge/team/', d_email: 'ana@evex.ge',
      e_date: '2026-11-10', f_number: 3, g_check: true, h_list: ['cto', 'founder'], i_pages: ['[A](a.md)', '[B](b.md)'],
      j_object: { city: 'Tbilisi' }, k_mixed: 'See https://evex.ge for more',
    })).toEqual([
      'a_text:text', 'b_link:link', 'c_url:url', 'd_email:email', 'e_date:date', 'f_number:number', 'g_check:check',
      'h_list:list', 'i_pages:link', 'j_object:object', 'k_mixed:link',
    ]);
  });

  it('draws a web address without its https://, and an email as a link to write to', () => {
    const [url, email] = propertyRows({ site: 'https://evex.ge/team/', mail: 'ana@evex.ge' }, 'wiki', at);
    expect(url.value).toEqual({ html: '<a href="https://evex.ge/team/" target="_blank" rel="noopener noreferrer">evex.ge/team</a>' });
    expect(email.value).toEqual({ html: '<a href="mailto:ana@evex.ge">ana@evex.ge</a>' });
  });

  it('reads a long value made to look almost like an email at once, as no email', () => {
    const value = 'a@' + 'b.'.repeat(20000) + '@';
    const started = performance.now();
    const [row] = propertyRows({ contact: value }, 'wiki', at);
    expect(performance.now() - started).toBeLessThan(100);
    expect(row.kind).not.toBe('email');
    // Every dot in a label's place, and an address at the most an address may be, are still emails.
    const [dotted, longest] = propertyRows({ a: 'a.b@mail.evex.ge', b: 'a@' + 'b'.repeat(248) + '.ge' }, 'wiki', at);
    expect([dotted.kind, longest.kind]).toEqual(['email', 'email']);
  });

  it('gives a list its items, a check its state, and a date as written beside it', () => {
    const [list, check, date] = propertyRows({ roles: ['cto', '', 'founder'], active: false, when: '2026-11-10' }, 'wiki', at);
    expect(list.items).toEqual([{ text: 'cto' }, { text: 'founder' }]);
    expect(check).toMatchObject({ checked: false, value: { text: 'No' } });
    expect(date).toMatchObject({ written: '2026-11-10', value: { text: dateOf('2026-11-10') } });
  });
});

describe('labelOf', () => {
  it('writes a key as words, the first capitalised', () => {
    expect(labelOf('job_title')).toBe('Job title');
    expect(labelOf('job-title')).toBe('Job title');
    expect(labelOf('jobTitle')).toBe('Job title');
    expect(labelOf('slack_id')).toBe('Slack ID');
    expect(labelOf('website_url')).toBe('Website URL');
  });

  it('keeps a label and a word cased on purpose', () => {
    expect(labelOf('Job Title')).toBe('Job Title');
    expect(labelOf('CoDNA_access')).toBe('CoDNA access');
    expect(labelOf('owner')).toBe('Owner');
  });
});

describe('dateOf', () => {
  it('writes a day and a moment the reader’s way', () => {
    expect(dateOf('2026-11-10', 'en-GB')).toBe('10 Nov 2026');
    expect(dateOf('2026-11-10T09:30:00', 'en-GB')).toMatch(/^10 Nov 2026,? 0?9:30$/);
  });

  it('leaves anything else', () => {
    expect(dateOf('2026-13-40')).toBeNull();
    expect(dateOf('10 November')).toBeNull();
    expect(dateOf('2026')).toBeNull();
  });
});

describe('showValue', () => {
  const at = 'wiki:people/ana';

  it('draws a link to its page, as the text’s links are', () => {
    const shown = showValue('[Evex](../companies/evex.md)', at);
    expect((shown as { html: string }).html).toContain('href="/d/wiki:companies/evex"');
  });

  it('keeps plain words as text, quotes and all', () => {
    expect(showValue('Chief technology officer', at)).toEqual({ text: 'Chief technology officer' });
    expect(showValue("it's <fine> & done", at)).toEqual({ text: "it's <fine> & done" });
  });

  it('does not read a value as a heading or a list', () => {
    expect(showValue('# 1', at)).toEqual({ text: '# 1' });
    expect(showValue('- first', at)).toEqual({ text: '- first' });
  });

  it('writes true and false as Yes and No, and a list one item after another', () => {
    expect(showValue(true, at)).toEqual({ text: 'Yes' });
    expect(showValue(['ops', 'it', ''], at)).toEqual({ text: 'ops, it' });
    const mixed = showValue(['[Evex](../evex.md)', 'a & b'], at) as { html: string };
    expect(mixed.html).toMatch(/^<a [^>]*href="\/d\/wiki:evex"[^>]*>Evex<\/a>, a &amp; b$/);
  });

  it('writes out anything else', () => {
    expect(showValue({ city: 'Tbilisi' }, at)).toEqual({ text: '{"city":"Tbilisi"}' });
  });
});
