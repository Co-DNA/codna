import { readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { marked } from 'marked';
import { describe, expect, it } from 'vitest';
import { renderLocated } from './markdown';

// The project's own documentation: long, real markdown with lists, tables,
// code, quotes and links, hard-wrapped the way imported pages often are.
const DOCS = join(process.cwd(), '..', 'docs');
const corpus = [
  ...readdirSync(DOCS).filter((f) => f.endsWith('.md')).map((f) => join(DOCS, f)),
  ...readdirSync(join(DOCS, 'adr')).filter((f) => f.endsWith('.md')).map((f) => join(DOCS, 'adr', f)),
];

const unmarked = (html: string) => html.replace(/ data-md-(from|to)="\d+"/g, '');

function blocks(src: string): { tag: string; text: string }[] {
  const host = document.createElement('div');
  host.innerHTML = renderLocated(src);
  return Array.from(host.querySelectorAll<HTMLElement>('[data-md-from]')).map((el) => ({
    tag: el.tagName.toLowerCase(),
    text: src.slice(Number(el.dataset.mdFrom), Number(el.dataset.mdTo)),
  }));
}

describe('renderLocated', () => {
  it('renders exactly what marked renders, block by block, across the corpus', () => {
    expect(corpus.length).toBeGreaterThan(10);
    for (const file of corpus) {
      const src = readFileSync(file, 'utf8');
      expect(unmarked(renderLocated(src)), file).toBe(marked.parse(src, { async: false }));
    }
  });

  it('marks each top-level block with the markdown it came from', () => {
    const src = '# Title\n\nA paragraph with **bold**.\n\n- one\n- two\n\n> quoted\n\n```js\nlet x = 1;\n```\n\n---\n';
    // A block ends where its text does; the newline after it belongs to the
    // blank line that follows.
    expect(blocks(src)).toEqual([
      { tag: 'h1', text: '# Title' },
      { tag: 'p', text: 'A paragraph with **bold**.' },
      { tag: 'ul', text: '- one\n- two' },
      { tag: 'blockquote', text: '> quoted' },
      { tag: 'pre', text: '```js\nlet x = 1;\n```' },
      { tag: 'hr', text: '---\n' },
    ]);
  });

  it('counts line breaks as the editor does, one character each', () => {
    const src = 'First line\r\nsame paragraph\r\n\r\nSecond paragraph\r\n';
    const lf = src.replace(/\r\n/g, '\n');
    expect(blocks(src).map((b) => b.tag)).toEqual(['p', 'p']);
    const host = document.createElement('div');
    host.innerHTML = renderLocated(src);
    const second = host.querySelectorAll<HTMLElement>('[data-md-from]')[1];
    expect(lf.slice(Number(second.dataset.mdFrom), Number(second.dataset.mdTo))).toBe('Second paragraph\n');
  });

  it('leaves raw HTML unmarked: its first tag is the author’s', () => {
    const src = '<div class="note">\n\nInside.\n\n</div>\n\nAfter.\n';
    const html = renderLocated(src);
    expect(html).toContain('<div class="note">');
    expect(html).not.toMatch(/<div[^>]*data-md-from/);
    expect(blocks(src).map((b) => b.text)).toContain('After.\n');
  });

  it('marks every block of every corpus page, and only with true ranges', () => {
    for (const file of corpus) {
      const src = readFileSync(file, 'utf8').replace(/\r\n?/g, '\n');
      const host = document.createElement('div');
      host.innerHTML = renderLocated(src);
      let last = -1;
      for (const el of Array.from(host.querySelectorAll<HTMLElement>('[data-md-from]'))) {
        const from = Number(el.dataset.mdFrom);
        const to = Number(el.dataset.mdTo);
        expect(from, file).toBeGreaterThan(last);
        expect(to, file).toBeGreaterThan(from);
        expect(to, file).toBeLessThanOrEqual(src.length);
        last = from;
      }
    }
  });
});

describe('task checkboxes', () => {
  it('point at their box in the markdown, nested and quoted alike', async () => {
    const { renderMarkdown } = await import('./markdown');
    const src = 'Intro.\n\n- [ ] one\n- [x] two\n  - [ ] nested\n- plain\n\n> - [X] quoted\n\n1. [ ] numbered\n';
    const host = document.createElement('div');
    host.innerHTML = renderMarkdown(src, 'wiki:e2e/tasks').html;
    const boxes = Array.from(host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'));
    expect(boxes).toHaveLength(5);
    expect(boxes.map((b) => src.slice(Number(b.dataset.mdTask), Number(b.dataset.mdTask) + 3))).toEqual(['[ ]', '[x]', '[ ]', '[X]', '[ ]']);
    expect(boxes.map((b) => b.checked)).toEqual([false, true, false, true, false]);
  });

  it('leave a list alone rather than point at the wrong line', async () => {
    const { renderMarkdown } = await import('./markdown');
    // A task line inside code in the list: three lines look like tasks, two are.
    const src = '- [ ] real\n\n  ```\n  - [ ] not a task\n  ```\n- [x] also real\n';
    const host = document.createElement('div');
    host.innerHTML = renderMarkdown(src, 'wiki:e2e/tasks').html;
    const boxes = Array.from(host.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'));
    expect(boxes.length).toBeGreaterThan(0);
    expect(boxes.every((b) => !b.dataset.mdTask)).toBe(true);
  });
});

describe('images and files in reading', () => {
  it('shows a page file from where it is served, and a caption for a path to nowhere', async () => {
    const { renderMarkdown } = await import('./markdown');
    const body = '![A map](onboarding.files/map.png)\n\n![lost](img/x.png)\n\nThe [contract](onboarding.files/c.pdf).\n';
    const { html } = renderMarkdown(body, 'wiki:engineering/onboarding');
    const doc = new DOMParser().parseFromString(html, 'text/html');
    const img = doc.querySelector('img');
    expect(img?.getAttribute('src')).toBe('/api/files/wiki/engineering/onboarding.files/map.png');
    expect(img?.getAttribute('loading')).toBe('lazy');
    expect(doc.querySelectorAll('img').length).toBe(1);
    expect(doc.querySelector('.img-missing')?.textContent).toBe('lost');
    expect(doc.querySelector('a[data-file]')?.getAttribute('href')).toBe('/api/files/wiki/engineering/onboarding.files/c.pdf');
  });
});

describe('a page loads nothing from this site but its own files', () => {
  // Drawn at this origin, a picture or a sound pointed at the API would have
  // each reader's browser call it, signed in, on opening the page.
  const render = async (body: string) => {
    const { renderMarkdown } = await import('./markdown');
    return new DOMParser().parseFromString(renderMarkdown(body, 'wiki:engineering/onboarding').html, 'text/html');
  };
  const here = window.location.origin;

  it('shows an image of this site\'s API as its caption, and keeps the page\'s own file', async () => {
    const doc = await render(`![export](${here}/api/me/export?spaces=wiki)\n\n![map](onboarding.files/map.png)\n\n![a picture](https://elsewhere.example/p.png)\n`);
    const srcs = Array.from(doc.querySelectorAll('img')).map((i) => i.getAttribute('src'));
    expect(srcs).toEqual(['/api/files/wiki/engineering/onboarding.files/map.png', 'https://elsewhere.example/p.png']);
    expect(doc.querySelector('.img-missing')?.textContent).toBe('export');
  });

  it('takes the address off a sound, a video, a source, a poster, a srcset and a background of this site', async () => {
    const doc = await render([
      '<audio src="/api/documents/x/speech/1"></audio>',
      `<video src="${here}/api/connections/c/oauth/start" poster="/api/me/export"></video>`,
      '<video><source src="/api/documents/x/speech/2"></video>',
      `<img src="https://elsewhere.example/a.png" srcset="${here}/api/me/export 2x">`,
      '<table background="/api/me/export"><tr><td>x</td></tr></table>',
    ].join('\n\n'));
    const html = doc.body.innerHTML;
    expect(html).not.toContain('/api/documents/x/speech');
    expect(html).not.toContain('/api/me/export');
    expect(html).not.toContain('/oauth/start');
    expect(doc.querySelector('img')?.getAttribute('src')).toBe('https://elsewhere.example/a.png');
  });

  it('leaves a sound on another site alone', async () => {
    const doc = await render('<audio src="https://elsewhere.example/a.mp3"></audio>');
    expect(doc.querySelector('audio')?.getAttribute('src')).toBe('https://elsewhere.example/a.mp3');
  });
});

describe('text nobody has read yet loads nothing from another site', () => {
  const render = async (body: string) => {
    const { renderMarkdown } = await import('./markdown');
    return new DOMParser().parseFromString(renderMarkdown(body, 'output:chat', { noRemoteLoads: true }).html, 'text/html');
  };

  it('turns an image on another site into a link that names the site', async () => {
    const doc = await render('Done.\n\n![chart](https://elsewhere.example/p.png?d=what-it-read)\n');
    expect(doc.querySelector('img')).toBeNull();
    const link = doc.querySelector('a.img-remote');
    expect(link?.textContent).toBe('chart (elsewhere.example)');
    expect(link?.getAttribute('href')).toBe('https://elsewhere.example/p.png?d=what-it-read');
    expect(link?.getAttribute('rel')).toBe('noopener noreferrer');
    expect(doc.body.innerHTML).not.toContain('src="https://');
  });

  it('loads no sound or video either', async () => {
    const doc = await render('Listen.\n\n<audio src="https://elsewhere.example/a.mp3" autoplay></audio>\n\n<video src="https://elsewhere.example/v.mp4" poster="https://elsewhere.example/p.png"><track src="https://elsewhere.example/t.vtt"></video>\n\n<audio src="/api/me/notifications"></audio>\n');
    expect(doc.querySelector('audio, video, track')).toBeNull();
    expect(doc.body.innerHTML).not.toContain('elsewhere.example');
    expect(doc.body.innerHTML).not.toContain('/api/me');
  });

  it('keeps the caption alone for an image inside a link', async () => {
    const doc = await render('[![badge](https://elsewhere.example/b.svg)](https://example.org/)\n');
    expect(doc.querySelector('img')).toBeNull();
    expect(doc.querySelectorAll('a').length).toBe(1);
    expect(doc.querySelector('a')?.textContent).toBe('badge');
  });

  it('keeps an inline image and leaves a path to nowhere as its caption', async () => {
    const doc = await render('![dot](data:image/png;base64,iVBORw0KGgo=)\n\n![lost](img/x.png)\n');
    expect(doc.querySelectorAll('img').length).toBe(1);
    expect(doc.querySelector('img')?.getAttribute('src')).toMatch(/^data:image\/png/);
    expect(doc.querySelector('.img-missing')?.textContent).toBe('lost');
  });

  it('takes out the other ways HTML loads an image', async () => {
    const doc = await render([
      '<div style="background:url(https://elsewhere.example/a)">styled</div>',
      '',
      '<table background="https://elsewhere.example/b"><tr><td>cell</td></tr></table>',
      '',
      '<img src="https://elsewhere.example/c" srcset="https://elsewhere.example/d 2x" alt="raw">',
      '',
      '<video poster="https://elsewhere.example/e"></video>',
      '',
      '<picture><source srcset="https://elsewhere.example/f"><img src="https://elsewhere.example/g" alt="pic"></picture>',
      '',
    ].join('\n'));
    const html = doc.body.innerHTML;
    for (const leak of ['/a', '/b', '/d', '/e', '/f']) expect(html).not.toContain(`elsewhere.example${leak}`);
    expect(doc.querySelector('img')).toBeNull();
    expect(doc.querySelector('source')).toBeNull();
    expect(doc.querySelector('[style]')).toBeNull();
    // What is left of the two images is a link each, to open with a click.
    expect(Array.from(doc.querySelectorAll('a.img-remote')).map((a) => a.getAttribute('href'))).toEqual([
      'https://elsewhere.example/c', 'https://elsewhere.example/g',
    ]);
    expect(html).toContain('styled');
    expect(html).toContain('cell');
  });

  it('is off for a page a person reads, where an image elsewhere still shows', async () => {
    const { renderMarkdown } = await import('./markdown');
    const { html } = renderMarkdown('![chart](https://elsewhere.example/p.png)\n', 'wiki:a');
    expect(html).toContain('src="https://elsewhere.example/p.png"');
  });
});

describe('callouts and code blocks', () => {
  // Each page starts with a paragraph: under happy-dom, DOMPurify loses the
  // tag of a page's first element when it is a <pre> or a <blockquote>.
  // Browsers do not.
  const render = async (md: string) => {
    const { renderMarkdown } = await import('./markdown');
    const doc = new DOMParser().parseFromString(renderMarkdown(md, 'wiki:e2e/page').html, 'text/html');
    return doc.body;
  };

  it('renders a note as Claude writes one, with its label and where it is', async () => {
    const md = 'Before.\n\n> [!NOTE]\n> The VPN is only for staging.\n> Pages work without it.\n\nAfter.\n';
    const body = await render(md);
    const note = body.querySelector('.callout.note')!;
    expect(note).not.toBeNull();
    expect(note.getAttribute('role')).toBe('note');
    expect(note.querySelector('.callout-label')?.textContent).toBe('Note');
    expect(note.textContent).toContain('The VPN is only for staging.');
    expect(note.textContent).not.toContain('[!NOTE]');
    expect(body.querySelector('blockquote')).toBeNull();
    const from = Number(note.getAttribute('data-md-from'));
    expect(md.slice(from, Number(note.getAttribute('data-md-to')))).toMatch(/^> \[!NOTE\]/);
  });

  it('frames a table in its own scroll, keeping where it is in the markdown', async () => {
    const md = 'Before.\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nAfter.\n';
    const body = await render(md);
    const frame = body.querySelector(':scope > .table-scroll')!;
    expect(frame).not.toBeNull();
    const table = frame.querySelector(':scope > table')!;
    expect(table).not.toBeNull();
    const from = Number(table.getAttribute('data-md-from'));
    expect(md.slice(from, Number(table.getAttribute('data-md-to')))).toMatch(/^\| a \| b \|/);
  });

  it('knows each kind, in any case, and leaves other quotes and nested markers alone', async () => {
    const body = await render('Intro.\n\n> [!tip]\n> One.\n\n> [!Caution]\n>\n> Two.\n\n> Just a quote [!NOTE].\n\n> > [!WARNING]\n> > Nested.\n');
    expect([...body.querySelectorAll('.callout')].map((c) => c.className)).toEqual(['callout tip', 'callout caution']);
    expect(body.querySelector('.callout.caution p:not(.callout-label)')?.textContent).toBe('Two.');
    expect(body.querySelectorAll('body > blockquote')).toHaveLength(2);
  });

  it('gives a code block its language and Copy beside the code, not in it', async () => {
    const body = await render('Intro.\n\n```js\nlet a = 1;\n```\n\n```\nplain\n```\n');
    const frames = body.querySelectorAll('.code');
    expect(frames).toHaveLength(2);
    expect(frames[0].querySelector('.code-lang')?.textContent).toBe('js');
    expect(frames[0].querySelector('pre')?.textContent).toBe('let a = 1;\n');
    expect(frames[0].querySelector('pre')?.hasAttribute('data-md-from')).toBe(true);
    expect(frames[1].querySelector('.code-lang')).toBeNull();
    expect(frames[1].querySelector('.code-copy')?.getAttribute('aria-label')).toBe('Copy the code');
  });
});

describe('a page is drawn, never submitted', () => {
  const held = async (html: string) => {
    const { holdToAPage } = await import('./markdown');
    const doc = new DOMParser().parseFromString(html, 'text/html');
    holdToAPage(doc);
    return doc;
  };

  it('keeps what a form held as text and none of its controls', async () => {
    const doc = await held([
      '<p>Before.</p>',
      '<form action="/api/folder-shares" method="post" enctype="text/plain">',
      '<input type="hidden" name=\'{"folder":"wiki:x","grantee":"them","a":"\' value=\'"}\'>',
      '<input type="text" name="q"><input type="image" src="/x.png"><input name="untyped">',
      '<button type="submit" style="position:fixed;inset:0">Read more</button>',
      '<select name="s"><option>one</option></select><textarea name="t">kept words</textarea>',
      '<label for="q">a label</label>',
      '</form>',
      '<button form="settings" formaction="/api/logout" formmethod="post">out</button>',
      '<a href="https://example.org/" ping="/api/logout">a link</a>',
    ].join(''));
    for (const tag of ['form', 'button', 'select', 'option', 'textarea', 'label', 'input']) {
      expect(doc.querySelector(tag), tag).toBeNull();
    }
    const html = doc.body.innerHTML;
    for (const attr of ['action', 'method', 'enctype', 'formaction', 'formmethod', 'form=', 'ping', 'name=']) {
      expect(html, attr).not.toContain(attr);
    }
    expect(doc.body.textContent).toContain('Read more');
    expect(doc.body.textContent).toContain('kept words');
    expect(doc.querySelector('a')?.getAttribute('href')).toBe('https://example.org/');
  });

  it('draws no dialog or popover of its own, and keeps their words', async () => {
    const doc = await held('<dialog open>Your session expired. <a href="https://example.org/">Sign in again</a></dialog><div popover id="p">over</div><p popovertarget="p">open</p>');
    expect(doc.querySelector('dialog, [popover], [popovertarget]')).toBeNull();
    expect(doc.body.textContent).toContain('Your session expired.');
    const { renderMarkdown } = await import('./markdown');
    const html = renderMarkdown('<dialog open>Your session expired.</dialog>\n\n<div popover>over</div>\n', 'wiki:x').html;
    expect(html).not.toContain('<dialog');
    expect(html).not.toContain('popover');
    expect(html).toContain('Your session expired.');
  });

  it('keeps a style that says how its own text looks, and none that moves it over the app', async () => {
    const doc = await held([
      '<div id="over" style="position:fixed; inset:0; z-index:9999; background-color:#fff; color: rgb(10, 20, 30)">Your session expired</div>',
      '<p id="plain" style="text-align:center;font-weight:bold;width:50%">centred</p>',
      '<p id="sly" style="POSITION : absolute; top:0; transform:translate(-50%); margin:-100vh; opacity:0">moved</p>',
      '<p id="loads" style="background-color:url(https://elsewhere.example/a); color:red /* */; width: expression(1)">loads</p>',
      '<p id="escaped" style="p\\6fsition:fixed; color:\\72 ed; background:#000 url(x)">escaped</p>',
      '<p id="vars" style="color:var(--danger); width:calc(100% - 2rem); height:attr(x)">vars</p>',
    ].join(''));
    const style = (id: string) => doc.getElementById(id)?.getAttribute('style');
    expect(style('over')).toBe('background-color: #fff; color: rgb(10, 20, 30)');
    expect(style('plain')).toBe('text-align: center; font-weight: bold; width: 50%');
    expect(style('sly')).toBeNull();
    expect(style('loads')).toBeNull();
    expect(style('escaped')).toBeNull();
    expect(style('vars')).toBe('width: calc(100% - 2rem)');
    expect(doc.body.textContent).toContain('Your session expired');
  });

  it('keeps a checkbox, and nothing on it that sends or names it', async () => {
    const doc = await held('<ul><li><input type="CHECKBOX" checked disabled name="grantee" value="them" form="f" id="b"> done</li></ul>');
    const box = doc.querySelector('input');
    expect(box?.getAttributeNames().sort()).toEqual(['checked', 'disabled', 'type']);
  });

  it('takes out a style block, wherever it sits', async () => {
    const doc = await held('<p>Text.</p><style>nav { display: none } a[href*="secret"] { background: url(https://elsewhere.example/seen) }</style><div><style>p{}</style>in</div>');
    expect(doc.querySelector('style')).toBeNull();
    expect(doc.body.innerHTML).not.toContain('elsewhere.example');
    expect(doc.body.textContent).toBe('Text.in');
  });

  it('takes out the marks the app writes for itself, and keeps where a block sits', async () => {
    const doc = await held('<p data-md-from="0" data-md-to="9">x</p><img src="https://elsewhere.example/p.png" data-file="true"><a href="/d/wiki/x" data-internal="true" data-sheet="1" data-src="/api/x" data-md-task="4">y</a>');
    expect(doc.querySelector('p')?.getAttributeNames().sort()).toEqual(['data-md-from', 'data-md-to']);
    expect(doc.querySelector('img')?.getAttributeNames()).toEqual(['src']);
    expect(doc.querySelector('a')?.getAttributeNames()).toEqual(['href']);
  });

  it('holds back an image from another site that says it is the page’s own file', async () => {
    const { renderMarkdown } = await import('./markdown');
    const html = renderMarkdown('Done.\n\n<img src="https://elsewhere.example/p.png?d=what-it-read" data-file="true" alt="chart">\n', 'output:chat', { noRemoteLoads: true }).html;
    const doc = new DOMParser().parseFromString(html, 'text/html');
    expect(doc.querySelector('img')).toBeNull();
    expect(html).not.toContain('src="https://');
  });

  it('draws a page that carries a form as its words, with its tasks still tasks', async () => {
    const { renderMarkdown } = await import('./markdown');
    const src = 'Notes.\n\n- [ ] one\n- [x] two\n\n<form action="/api/folder-shares" method="post"><input type="hidden" name="folder" value="wiki:x"><button>Read more</button></form>\n\n<style>.sidebar { display: none }</style>\n';
    const doc = new DOMParser().parseFromString(renderMarkdown(src, 'wiki:e2e/form').html, 'text/html');
    expect(doc.querySelector('form, button, style, input:not([type="checkbox"])')).toBeNull();
    const boxes = Array.from(doc.querySelectorAll<HTMLInputElement>('input[type="checkbox"]'));
    expect(boxes.map((b) => src.slice(Number(b.dataset.mdTask), Number(b.dataset.mdTask) + 3))).toEqual(['[ ]', '[x]']);
    expect(doc.body.textContent).toContain('Read more');
  });
});
