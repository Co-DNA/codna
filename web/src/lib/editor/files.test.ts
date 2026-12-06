import { commonmarkLanguage, markdown } from '@codemirror/lang-markdown';
import { ensureSyntaxTree, syntaxTree } from '@codemirror/language';
import { EditorState } from '@codemirror/state';
import { GFM } from '@lezer/markdown';
import { describe, expect, it } from 'vitest';
import { decorateBlocks, imageSource, lineImages } from './blocks';
import { blockInsert, captionFor, fileMarkdown, transferredFiles } from './files';

function state(doc: string): EditorState {
  const s = EditorState.create({ doc, extensions: [markdown({ base: commonmarkLanguage, extensions: [GFM] })] });
  ensureSyntaxTree(s, s.doc.length, 5000);
  return s;
}

/** What inserting `text` at the | in `doc` writes. */
function inserted(doc: string, text: string): string {
  const pos = doc.indexOf('|');
  const s = state(doc.replace('|', ''));
  const { from, insert, cursor } = blockInsert(s, pos, text);
  const out = s.sliceDoc(0, from) + insert + s.sliceDoc(from);
  return out.slice(0, cursor) + '|' + out.slice(cursor);
}

describe('writing a file into a page', () => {
  it('puts it on a line of its own, apart from any prose', () => {
    const img = '![](p.files/x.png)';
    expect(inserted('|', img)).toBe(`${img}|`);
    expect(inserted('Words.|', img)).toBe(`Words.\n\n${img}|`);
    expect(inserted('|Words.', img)).toBe(`${img}|\n\nWords.`);
    expect(inserted('Some| words.', img)).toBe(`Some\n\n${img}|\n\n words.`);
    // An empty line between paragraphs that touch it.
    expect(inserted('Above.\n|\nBelow.', img)).toBe(`Above.\n\n${img}|\n\nBelow.`);
    // Where there is room already, nothing more.
    expect(inserted('Above.\n\n|\n\nBelow.', img)).toBe(`Above.\n\n${img}|\n\nBelow.`);
  });

  it('captions an image with its name, unless a device made the name up', () => {
    expect(captionFor('deploy-pipeline_v2.png')).toBe('deploy pipeline v2');
    expect(captionFor('Architecture overview.png')).toBe('Architecture overview');
    for (const generic of ['image.png', 'Screenshot 2026-10-15 at 18.30.12.png', 'IMG_4031.jpeg', 'PXL_20261015_1830.jpg', 'pasted image.png', 'untitled.png', '.png']) {
      expect(captionFor(generic)).toBe('');
    }
  });

  it('writes an image as an image and a PDF as a link', () => {
    expect(fileMarkdown({ name: 'x.png', href: 'p.files/x.png', image: true }, 'A [draft] map')).toBe('![A \\[draft\\] map](p.files/x.png)');
    expect(fileMarkdown({ name: 'contract.pdf', href: 'p.files/contract.pdf', image: false }, '')).toBe('[contract.pdf](p.files/contract.pdf)');
  });

  it('takes files from a paste only when it carries no text', () => {
    const file = new File(['x'], 'image.png', { type: 'image/png' });
    const transfer = (text: string) =>
      ({ files: [file], getData: (t: string) => (t === 'text/plain' ? text : '') }) as unknown as DataTransfer;
    expect(transferredFiles(transfer(''), true)).toEqual([file]);
    // A spreadsheet's cells come with a picture of them; the cells win.
    expect(transferredFiles(transfer('a\tb'), true)).toEqual([]);
    expect(transferredFiles(transfer('a\tb'), false)).toEqual([file]);
    expect(transferredFiles(null, true)).toEqual([]);
  });
});

describe('images in live preview', () => {
  const page = 'wiki:engineering/onboarding';

  it('finds a line that is only images, and where each caption is', () => {
    const doc = '![A map](onboarding.files/map.png) ![](onboarding.files/b.png)\n\nText ![inline](x.png) here.\n';
    const s = state(doc);
    const paragraphs: ReturnType<typeof lineImages>[] = [];
    syntaxTree(s).iterate({ enter: (n) => { if (n.name === 'Paragraph') paragraphs.push(lineImages(s, n.node)); } });
    expect(paragraphs[0]?.map((i) => [i.src, i.alt, doc.slice(i.altFrom, i.altTo)])).toEqual([
      ['onboarding.files/map.png', 'A map', 'A map'],
      ['onboarding.files/b.png', '', ''],
    ]);
    // An image in a sentence is part of the sentence.
    expect(paragraphs[1]).toBeNull();
  });

  it('shows a page file from where it is served, and nothing for a path to nowhere', () => {
    expect(imageSource(page, 'onboarding.files/map.png')).toBe('/api/files/wiki/engineering/onboarding.files/map.png');
    expect(imageSource(page, '../ops/deploy.files/flow.png')).toBe('/api/files/wiki/ops/deploy.files/flow.png');
    expect(imageSource(page, 'https://example.com/a.png')).toBe('https://example.com/a.png');
    expect(imageSource(page, 'img/diagram.png')).toBeNull();
  });

  it('draws the line in place of its markdown, and under it while it is written', () => {
    const doc = 'Intro.\n\n![A map](onboarding.files/map.png)\n\nMore.';
    const s = EditorState.create({ doc, extensions: [markdown({ base: commonmarkLanguage, extensions: [GFM] })] });
    ensureSyntaxTree(s, s.doc.length, 5000);
    const name = (r: { value: { spec: { widget?: { constructor: { name: string } } } } }) => r.value.spec.widget?.constructor.name;
    const away = decorateBlocks(s, syntaxTree(s), '', [0]).filter((r) => name(r) === 'ImageBlock');
    expect(away.map((r) => [r.from, r.to])).toEqual([[8, 42]]);
    const on = decorateBlocks(s, syntaxTree(s), '', [12]).filter((r) => name(r) === 'ImageBlock');
    // A widget after the line, the line itself left as text.
    expect(on.map((r) => [r.from, r.to])).toEqual([[42, 42]]);
  });
});
