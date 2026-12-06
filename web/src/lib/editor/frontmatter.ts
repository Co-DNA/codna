import { Compartment, EditorState, Text, type Extension } from '@codemirror/state';
import type { BlockContext, Line, MarkdownConfig } from '@lezer/markdown';
import { tags as t } from '@lezer/highlight';

/* A page's frontmatter, as the editor puts it at the top of the text
 * (docs/adr/0049): a --- line, YAML, and the next --- line, the very first
 * thing in the text. Parsed as one block, Frontmatter, so its lines are not
 * read as a rule, a paragraph and a heading, and live preview can show it as
 * what it is. The rule is the server's (markdown.SplitHeader): whatever this
 * marks is what a save takes off and keeps apart. */

const FENCE = /^---[ \t]*$/;
/** How far into the text the closing line is looked for. A block longer than
 *  this is not anybody's frontmatter. */
const LOOK = 64 * 1024;

/** Whether the text opens with a frontmatter block: a --- line first, and
 *  another --- line below it to close it. A lone --- at the top is a rule. */
export function opensWithFrontmatter(doc: Text | string): boolean {
  const text = typeof doc === 'string' ? Text.of(doc.split(/\r\n?|\n/)) : doc;
  if (text.lines < 2 || !FENCE.test(text.line(1).text)) return false;
  for (let n = 2; n <= text.lines; n++) {
    const line = text.line(n);
    if (FENCE.test(line.text)) return true;
    if (line.from > LOOK) return false;
  }
  return false;
}

/** The block, for a text that opens with one: everything from the first
 *  line to the next --- line. A parser reads a line at a time and cannot
 *  look ahead for that line, so it is given only to a text known to have it
 *  (frontmatterAware), and it takes the first such line as the end. */
export const Frontmatter: MarkdownConfig = {
  defineNodes: [
    { name: 'Frontmatter', block: true, style: t.meta },
    { name: 'FrontmatterMark', style: t.processingInstruction },
  ],
  parseBlock: [
    {
      name: 'Frontmatter',
      before: 'LinkReference',
      parse(cx: BlockContext, line: Line) {
        if (cx.lineStart !== 0 || !FENCE.test(line.text)) return false;
        const marks = [cx.elt('FrontmatterMark', 0, line.text.length)];
        let end = line.text.length;
        while (cx.nextLine()) {
          end = cx.lineStart + line.text.length;
          if (FENCE.test(line.text)) {
            marks.push(cx.elt('FrontmatterMark', cx.lineStart, end));
            cx.nextLine();
            break;
          }
        }
        cx.addElement(cx.elt('Frontmatter', 0, end, marks));
        return true;
      },
    },
  ],
};

/** The language for a markdown text, built by `make` with or without the
 *  Frontmatter block as the text opens with one or not, and built again
 *  when that changes: the text is then parsed afresh, since a parse that
 *  carries on from the last one would keep the first line as it was (a rule)
 *  though a --- line far below it now makes it frontmatter. */
export function frontmatterAware(doc: string, make: (withFrontmatter: boolean) => Extension): Extension {
  const slot = new Compartment();
  return [
    slot.of(make(opensWithFrontmatter(doc))),
    EditorState.transactionExtender.of((tr) => {
      if (!tr.docChanged) return null;
      const now = opensWithFrontmatter(tr.newDoc);
      return now === opensWithFrontmatter(tr.startState.doc) ? null : { effects: slot.reconfigure(make(now)) };
    }),
  ];
}
