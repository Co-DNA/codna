import { autocompletion, type Completion, type CompletionContext, type CompletionResult } from '@codemirror/autocomplete';
import { isolateHistory } from '@codemirror/commands';
import { EditorSelection, Facet, type ChangeSpec, type EditorState, type TransactionSpec } from '@codemirror/state';
import { EditorView } from '@codemirror/view';
import { inLiteral } from './syntax';
import { slashIcon, type SlashIcon } from './slashIcons';

/* The slash menu: "/" at the start of a line, or after a space, offers the
 * blocks a page is made of -- headings, lists, a to-do, a quote, code, a
 * table, a divider, a link to a page -- and typing narrows them. Choosing one
 * turns the line into that block, as markdown: "## " in front, "- [ ] " in
 * front, a fence around. Not in code, nor in "and/or" or an address, where a
 * slash is a slash. "Image" asks for a file and puts it there. */

export interface SlashOptions {
  /** Links to a page: the same picker as ⌘K. */
  onLink?: () => void;
  /** Asks for an image or a PDF to add where the cursor is. */
  onImage?: () => void;
}

const slashOptions = Facet.define<SlashOptions, SlashOptions>({
  combine: (values) => Object.assign({}, ...values),
});

type Apply = (view: EditorView, from: number, to: number) => void;

interface Command {
  label: string;
  /** What it is written as, shown on the right: #, -, [] and so on. */
  hint?: string;
  /** Other words it is found by. */
  aliases: string[];
  /** Its Lucide icon in the menu. */
  icon: SlashIcon;
  /** Which of the menu's groups it is in while nothing is typed. */
  section: 'blocks' | 'insert';
  apply: Apply;
}

/** The menu's groups, in this order, while nothing is typed after the "/";
 *  typing ranks every command in one list, best first. */
const SECTIONS = {
  blocks: { name: 'Basic blocks', rank: 0 },
  insert: { name: 'Insert', rank: 1 },
} as const;

const userEvent = 'input.slash';

function dispatch(view: EditorView, spec: TransactionSpec) {
  view.dispatch({ ...spec, userEvent, annotations: isolateHistory.of('full'), scrollIntoView: true });
}

// What starts a line: a quote's ">" and indentation (kept), then a block's
// own marker -- a heading's #, a list's marker and task box (replaced).
const PREFIX = /^((?:[ \t]*>[ \t]?)*[ \t]*)((?:#{1,6}[ \t]+)|(?:(?:[-*+]|\d{1,9}[.)])[ \t]+(?:\[[ xX]\][ \t]+)?))?/;

/** Turns the line into the block `prefix` starts, and takes the "/query"
 *  away. The cursor stays where the query was typed. */
function blockPrefix(prefix: string | ((state: EditorState, lineFrom: number) => string)): Apply {
  return (view, from, to) => {
    const state = view.state;
    const line = state.doc.lineAt(from);
    const m = PREFIX.exec(line.text)!;
    const at = line.from + m[1].length;
    const existing = m[2] ?? '';
    const insert = typeof prefix === 'function' ? prefix(state, line.from) : prefix;
    const changes: ChangeSpec[] = [{ from, to, insert: '' }, { from: at, to: at + existing.length, insert }];
    const set = state.changes(changes);
    dispatch(view, { changes: set, selection: EditorSelection.cursor(set.mapPos(to, 1)) });
  };
}

/** The next number, after an ordered item on the line above. */
function nextNumber(state: EditorState, lineFrom: number): string {
  if (lineFrom === 0) return '1. ';
  const above = state.doc.lineAt(lineFrom - 1).text;
  const m = /^[ \t]*(\d{1,9})([.)])[ \t]/.exec(above);
  return m ? `${Number(m[1]) + 1}${m[2]} ` : '1. ';
}

/** Whether the line above is prose, which a table or a rule would join. */
function afterProse(state: EditorState, lineFrom: number): boolean {
  if (lineFrom === 0) return false;
  return state.doc.lineAt(lineFrom - 1).text.trim() !== '';
}

/** A block of several lines in place of the "/query": on the line itself if
 *  nothing else is on it, else on the next. `select` says what to select in
 *  what was inserted, as offsets into it. */
function insertBlock(view: EditorView, from: number, to: number, block: string, select: [number, number]) {
  const state = view.state;
  const line = state.doc.lineAt(from);
  const rest = state.sliceDoc(line.from, from) + state.sliceDoc(to, line.to);
  let changes: ChangeSpec[];
  let lead: string;
  let insertAt: number;
  if (rest.trim() === '') {
    // An empty line becomes the block. A rule or table straight after prose
    // would join it -- "---" under a line makes it a heading -- so a blank
    // line goes first.
    lead = afterProse(state, line.from) ? '\n' : '';
    insertAt = line.from;
    changes = [{ from: line.from, to: line.to, insert: lead + block }];
  } else {
    // A line with words on it keeps them; the block goes below.
    lead = '\n\n';
    insertAt = line.to;
    changes = [{ from, to, insert: '' }, { from: line.to, insert: lead + block }];
  }
  const set = state.changes(changes);
  const start = set.mapPos(insertAt, -1) + lead.length;
  dispatch(view, { changes: set, selection: EditorSelection.range(start + select[0], start + select[1]) });
}

const COMMANDS: Command[] = [
  { label: 'Heading 1', hint: '#', aliases: ['h1', 'title'], icon: 'heading-1', section: 'blocks', apply: blockPrefix('# ') },
  { label: 'Heading 2', hint: '##', aliases: ['h2', 'heading'], icon: 'heading-2', section: 'blocks', apply: blockPrefix('## ') },
  { label: 'Heading 3', hint: '###', aliases: ['h3', 'subheading'], icon: 'heading-3', section: 'blocks', apply: blockPrefix('### ') },
  { label: 'Bulleted list', hint: '-', aliases: ['ul', 'bullet', 'list'], icon: 'list', section: 'blocks', apply: blockPrefix('- ') },
  { label: 'Numbered list', hint: '1.', aliases: ['ol', 'number', 'ordered'], icon: 'list-ordered', section: 'blocks', apply: blockPrefix(nextNumber) },
  { label: 'To-do', hint: '[]', aliases: ['todo', 'task', 'checkbox', 'checklist'], icon: 'list-todo', section: 'blocks', apply: blockPrefix('- [ ] ') },
  { label: 'Quote', hint: '>', aliases: ['blockquote', 'citation'], icon: 'text-quote', section: 'blocks', apply: blockPrefix('> ') },
  {
    label: 'Code block',
    hint: '```',
    aliases: ['code', 'fence', 'snippet'],
    icon: 'square-code',
    section: 'blocks',
    apply: (view, from, to) => insertBlock(view, from, to, '```\n\n```', [4, 4]),
  },
  {
    label: 'Table',
    hint: '|',
    aliases: ['grid'],
    icon: 'table',
    section: 'blocks',
    apply: (view, from, to) => insertBlock(view, from, to, '| Column 1 | Column 2 |\n| --- | --- |\n|  |  |', [2, 10]),
  },
  {
    label: 'Divider',
    hint: '---',
    aliases: ['hr', 'rule', 'line', 'separator'],
    icon: 'minus',
    section: 'blocks',
    apply: (view, from, to) => insertBlock(view, from, to, '---\n', [4, 4]),
  },
  {
    label: 'Image',
    hint: '![]',
    aliases: ['picture', 'photo', 'screenshot', 'upload', 'file', 'pdf', 'attachment'],
    icon: 'image',
    section: 'insert',
    apply: (view, from, to) => {
      dispatch(view, { changes: { from, to, insert: '' }, selection: EditorSelection.cursor(from) });
      view.state.facet(slashOptions).onImage?.();
    },
  },
  {
    label: 'Link to a page',
    hint: '[[',
    aliases: ['link', 'page', 'reference'],
    icon: 'file-symlink',
    section: 'insert',
    apply: (view, from, to) => {
      dispatch(view, { changes: { from, to, insert: '' }, selection: EditorSelection.cursor(from) });
      view.state.facet(slashOptions).onLink?.();
    },
  },
];

/** The commands for what was typed after the slash, best first: a label
 *  that starts with it, then a word of a label or an alias that does. */
export function rank(query: string): Command[] {
  const q = query.toLowerCase();
  if (!q) return COMMANDS;
  const score = (c: Command) => {
    const label = c.label.toLowerCase();
    if (label.startsWith(q)) return 0;
    if (c.aliases.some((a) => a === q)) return 1;
    if (label.split(/[\s-]+/).some((w) => w.startsWith(q)) || c.aliases.some((a) => a.startsWith(q))) return 2;
    return -1;
  };
  return COMMANDS.map((c) => ({ c, s: score(c) }))
    .filter(({ s }) => s >= 0)
    .sort((a, b) => a.s - b.s)
    .map(({ c }) => c);
}

function slashSource(ctx: CompletionContext): CompletionResult | null {
  const typed = ctx.matchBefore(/\/[\p{L}\p{N}-]{0,24}$/u);
  if (!typed) return null;
  const line = ctx.state.doc.lineAt(typed.from);
  // At a line's start, or after a space: "and/or" and addresses keep theirs.
  if (typed.from > line.from && !/\s/.test(ctx.state.sliceDoc(typed.from - 1, typed.from))) return null;
  if (inLiteral(ctx.state, typed.from)) return null;
  const query = typed.text.slice(1);
  const found = rank(query);
  if (!found.length) return null;
  const options: Completion[] = found.map((c, i) => ({
    label: c.label,
    detail: c.hint,
    type: c.icon,
    boost: -i,
    // Grouped only while nothing is typed, so typing never reorders the
    // ranking: Enter takes the best match.
    ...(query ? {} : { section: SECTIONS[c.section] }),
    apply: (view, _completion, from, to) => c.apply(view, from, to),
  }));
  // Asked again on each keystroke, so the order is always this ranking.
  return { from: typed.from, options, filter: false };
}

const slashTheme = EditorView.baseTheme({
  // A menu like the app's others: raised, 10px corners, the large shadow.
  '.cm-tooltip.cm-tooltip-autocomplete.cm-slash': {
    border: '1px solid transparent',
    borderRadius: 'var(--radius-lg)',
    backgroundColor: 'var(--bg-raised)',
    boxShadow: 'var(--shadow-lg)',
    fontFamily: 'var(--font-sans)',
    padding: '4px',
  },
  // As specific as CodeMirror's own rules for its menu, which set a
  // typewriter face, and more.
  '.cm-tooltip.cm-tooltip-autocomplete.cm-slash > ul': { fontFamily: 'var(--font-sans)', maxHeight: '18rem', width: '320px', maxWidth: 'calc(100vw - 16px)' },
  // 30px rows; the chosen one gets the fill and the ink bar.
  '.cm-tooltip.cm-tooltip-autocomplete.cm-slash > ul > li': {
    display: 'flex',
    alignItems: 'center',
    gap: '10px',
    minHeight: '30px',
    padding: '0 8px !important',
    borderRadius: 'var(--radius)',
    color: 'var(--text)',
    fontSize: 'var(--step-0)',
  },
  '.cm-tooltip.cm-tooltip-autocomplete.cm-slash > ul > li[aria-selected]': { background: 'var(--ink-bar), var(--bg-hover)', color: 'var(--text)' },
  // A group's heading, as the menus' small labels.
  '.cm-tooltip.cm-tooltip-autocomplete.cm-slash > ul > completion-section': {
    display: 'block',
    padding: '8px 8px 4px',
    border: '0',
    color: 'var(--text-faint)',
    fontSize: 'var(--step--2)',
    fontWeight: '500',
    opacity: '1',
  },
  // Its Lucide icon, 20px in the muted ink, with no tile around it.
  '.cm-slash-icon': {
    display: 'inline-grid',
    placeItems: 'center',
    flex: 'none',
    width: '20px',
    height: '20px',
    color: 'var(--text-muted)',
  },
  '.cm-slash-icon svg': { display: 'block', width: '20px', height: '20px' },
  // What the block is written as, on the right in faint mono.
  '.cm-tooltip.cm-slash .cm-completionDetail': {
    marginLeft: 'auto',
    fontFamily: 'var(--font-mono)',
    fontStyle: 'normal',
    fontWeight: '450',
    fontVariantLigatures: 'none',
    fontSize: 'var(--step--1)',
    color: 'var(--text-faint)',
  },
});

/** The slash menu, for a markdown editor. */
export function slashMenu(options: SlashOptions = {}) {
  return [
    slashOptions.of(options),
    autocompletion({
      override: [slashSource],
      icons: false,
      activateOnTyping: true,
      // At once: the menu is part of typing "/", not a suggestion that
      // arrives later.
      activateOnTypingDelay: 0,
      // CodeMirror holds Enter back briefly after the menu changes, so a
      // suggestion popping up mid-sentence is not taken by accident. This
      // menu opens only on a typed "/", and is re-ranked on every key, so
      // that pause would swallow the Enter of anyone typing "/h2⏎" briskly.
      interactionDelay: 0,
      closeOnBlur: true,
      maxRenderedOptions: 20,
      tooltipClass: () => 'cm-slash',
      addToOptions: [
        {
          render: (completion) => {
            const icon = document.createElement('span');
            icon.className = 'cm-slash-icon';
            icon.setAttribute('aria-hidden', 'true');
            icon.append(slashIcon(completion.type ?? ''));
            return icon;
          },
          position: 20,
        },
      ],
    }),
    slashTheme,
  ];
}
