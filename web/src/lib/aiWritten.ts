import type { AiWritten } from '$lib/types';

/** The strand margin: which blocks of a page still stand as an AI wrote
 *  them. A block is lit when every line of it with words in it, as stored,
 *  is a line an accepted suggestion put in, or a version a person's AI tool
 *  saved as them over MCP (docs/adr/0033); a person's later edit to it
 *  changes a line, and the mark goes. Consecutive lit blocks from the same
 *  version are one run, with one button in the margin; any block between
 *  them that is not lit -- a person's table, raw HTML -- ends it. People's
 *  own edits never get a mark. */

export interface StrandRun {
  /** The first and last block of the run, as indexes into the blocks given. */
  first: number;
  last: number;
  written: AiWritten;
  /** Some of its text replaced what was there: the AI changed it, rather
   *  than wrote it fresh. */
  changed: boolean;
}

// A line with something written in it: not a rule, a code fence (its
// language with it) or a table's dashes, which any page has and no AI need
// have written -- so they neither light a block nor keep one dark: an AI
// that rewrote a code block's lines left its fences as they were.
const WORDY = /[\p{L}\p{N}]/u;
const FENCE = /^(`{3,}|~{3,})/;
const says = (line: string) => WORDY.test(line) && !FENCE.test(line);

/** Where a block's markdown is. */
export interface SourceRange {
  from: number;
  to: number;
}

/** The reading view's blocks, in order, each with where its markdown is: a
 *  code block's and a table's is on the <pre> or <table> inside the frame
 *  the renderer puts it in (markdown.ts). A block with none (raw HTML) is
 *  given as null: no AI is known to have written it, so a run stops there. */
export function proseBlocks(prose: Element): { el: HTMLElement; at: SourceRange | null }[] {
  return Array.from(prose.children)
    .filter((c): c is HTMLElement => c instanceof HTMLElement)
    .map((el) => {
      const marked = el.dataset.mdFrom !== undefined ? el : el.matches('.code, .table-scroll') ? el.querySelector<HTMLElement>(':scope > [data-md-from]') : null;
      const from = Number(marked?.dataset.mdFrom);
      const to = Number(marked?.dataset.mdTo);
      return { el, at: marked && Number.isFinite(from) && Number.isFinite(to) ? { from, to } : null };
    });
}

/** The runs of AI-written blocks among a page's blocks, given in order as
 *  the source ranges the renderer marks them with (data-md-from,
 *  data-md-to), or null for a block with none. Where the same line came from
 *  more than one suggestion, the latest wins. */
export function strandRuns(content: string, blocks: (SourceRange | null)[], accepted: AiWritten[]): StrandRun[] {
  const src = content.replace(/\r\n?/g, '\n');
  const byLine = new Map<string, { written: AiWritten; replaced: boolean }>();
  for (const w of [...accepted].sort((a, b) => b.version - a.version)) {
    for (const line of w.lines) {
      const key = line.text.trim();
      if (key && !byLine.has(key)) byLine.set(key, { written: w, replaced: Boolean(line.replaced) });
    }
  }
  if (byLine.size === 0) return [];

  const runs: StrandRun[] = [];
  blocks.forEach((b, i) => {
    if (!b) return;
    const lines = src.slice(b.from, b.to).split('\n').map((l) => l.trim()).filter(says);
    if (lines.length === 0) return;
    const found = lines.map((l) => byLine.get(l));
    if (found.some((f) => !f)) return;
    const hits = found as { written: AiWritten; replaced: boolean }[];
    const written = hits.reduce((a, b) => (b.written.version > a.written.version ? b : a)).written;
    const changed = hits.some((h) => h.replaced);
    const prev = runs[runs.length - 1];
    if (prev && prev.last === i - 1 && prev.written.version === written.version) {
      prev.last = i;
      prev.changed ||= changed;
    } else {
      runs.push({ first: i, last: i, written, changed });
    }
  });
  return runs;
}
