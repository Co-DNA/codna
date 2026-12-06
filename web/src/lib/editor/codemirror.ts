import { Compartment, EditorState, StateEffect, Transaction, type Extension } from '@codemirror/state';
import { EditorView, drawSelection, keymap, placeholder as placeholderOf, tooltips } from '@codemirror/view';
import { defaultKeymap, history, historyKeymap } from '@codemirror/commands';
import { bracketMatching, forceParsing, indentOnInput, syntaxHighlighting } from '@codemirror/language';
import { commonmarkLanguage, markdown } from '@codemirror/lang-markdown';
import { javascript } from '@codemirror/lang-javascript';
import { languages } from '@codemirror/language-data';
import { classHighlighter, tagHighlighter, tags as t } from '@lezer/highlight';
import { GFM } from '@lezer/markdown';
import { Frontmatter, frontmatterAware } from './frontmatter';
import type { TextAnchor } from './anchor';
import { exitAnchorOf, resolveAnchor, visibleStart } from './clickmap';
import { livePreview } from './livePreview';
import { liveBlocks, setTitle, startPast } from './blocks';
import { formatting } from './selectionToolbar';
import { addFiles, fileHandling, type Uploaded } from './files';
import { slashMenu } from './slash';
import { liveTheme } from './liveTheme';
import { inLiteral } from './syntax';
import { commentMarks, revealComment, setComments } from './comments';
import { theme } from './theme';

/** Loaded on demand by Editor.svelte, so the reading path never pays for it. */

export type Language = 'markdown' | 'javascript';

/** How markdown is shown while it is written: as it reads (live), or as the
 *  plain text it is (source). */
export type Appearance = 'live' | 'source';

export interface EditorOptions {
  parent: HTMLElement;
  doc: string;
  language: Language;
  label: string;
  placeholder?: string;
  onChange: (value: string) => void;
  onSave?: () => void;
  onEscape?: () => void;
  /** Insert a link: ⌘K inside the editor, or typing "[[". The caller picks a
   *  document and calls back with the text to insert. */
  onLink?: (trigger: 'key' | 'brackets') => void;
  /** Markdown only: live (the default) or source. */
  appearance?: Appearance;
  /** Where the text lives, to resolve its links in live preview. */
  address?: string;
  /** Follows an in-app link the writer ⌘-clicked. */
  onFollow?: (href: string) => void;
  /** Where the reader clicked to start editing: the cursor goes there, and
   *  that line stays where it was on screen. */
  anchor?: TextAnchor | null;
  /** The document's title, whose repeat as a first heading is not shown in
   *  live preview. */
  title?: string;
  /** Adds a pasted, dropped or chosen file to the page (docs/adr/0015).
   *  Absent for a page that does not exist yet. */
  upload?: (file: File) => Promise<Uploaded>;
  /** Says why a file was not added. */
  refuse?: (message: string) => void;
  /** The slash menu's Image: ask for a file. */
  onImage?: () => void;
  /** Comment on the selected text (docs/adr/0048): the selection, and a
   *  little of the text either side of it. */
  onComment?: (sel: { from: number; to: number; text: string; prefix: string; suffix: string }) => void;
  /** Ask the chat about the selected text (docs/adr/0050). */
  onAsk?: (text: string) => void;
  /** A comment's mark was clicked. */
  onCommentClick?: (id: string) => void;
  /** Which threads' passages are not in the text now. */
  onCommentsPlaced?: (unplaced: string[]) => void;
}

export { addFiles, exitAnchorOf, setTitle, setComments, revealComment };

const appearanceSlot = new Compartment();

/** In live preview only code is coloured, as in reading; markdown's own
 *  structure is shown by the preview itself, not by token colours. */
const codeOnly = tagHighlighter([
  { tag: t.keyword, class: 'tok-keyword' },
  { tag: [t.string, t.regexp], class: 'tok-string' },
  { tag: t.comment, class: 'tok-comment' },
  { tag: [t.number, t.bool, t.atom, t.null], class: 'tok-number' },
  { tag: [t.typeName, t.className, t.tagName], class: 'tok-typeName' },
]);

type AppearanceOptions = Pick<EditorOptions, 'language' | 'appearance' | 'address' | 'onFollow' | 'title'>;

function appearanceExtensions(o: AppearanceOptions): Extension {
  if (o.language !== 'markdown' || o.appearance === 'source') {
    return [theme, syntaxHighlighting(classHighlighter), bracketMatching()];
  }
  return [
    livePreview({ source: o.address, follow: o.onFollow, title: o.title }),
    liveBlocks(),
    liveTheme,
    syntaxHighlighting(codeOnly),
    // Prose is checked as it is written; code and addresses opt out.
    EditorView.contentAttributes.of({ spellcheck: 'true', autocorrect: 'on', autocapitalize: 'sentences' }),
  ];
}

/** Switches a markdown editor between live and source, keeping its text,
 *  cursor and history. */
/** Someone else's changes, merged in (editor/merge.ts): applied where they
 *  belong, so the cursor keeps its place in this person's own words, and
 *  kept out of the undo history -- undoing what one typed must not take out
 *  what someone else saved. */
export function applyMerged(view: EditorView, changes: { from: number; to: number; insert: string }[]) {
  view.dispatch({ changes, annotations: Transaction.addToHistory.of(false) });
}

export function setAppearance(view: EditorView, o: AppearanceOptions) {
  view.dispatch({ effects: appearanceSlot.reconfigure(appearanceExtensions(o)) });
}

/** A body written with Windows line endings throughout keeps them: the
 *  editor joins its lines the same way, so saving changes only what was typed.
 *  Mixed endings are left to the editor's default, a plain newline. */
function crlfOnly(text: string): boolean {
  return text.includes('\r\n') && !/(^|[^\r])\n/.test(text) && !/\r(?!\n)/.test(text);
}

/** A click into the reading view opens the editor; when that click was the
 *  first of a double-click, the second lands in the editor as the page
 *  settles under the pointer. It selects the word that was clicked -- the
 *  one the cursor was put on -- rather than whatever is under the pointer
 *  by then. Once, just after opening; every later click is CodeMirror's. */
function doubleClickOnEntry(openedAt: number): Extension {
  let armed = true;
  return EditorView.domEventHandlers({
    mousedown(e, view) {
      if (!armed) return false;
      armed = false;
      if (e.detail !== 2 || performance.now() - openedAt > 800) return false;
      const word = view.state.wordAt(view.state.selection.main.head);
      if (!word) return false;
      e.preventDefault();
      view.dispatch({ selection: { anchor: word.from, head: word.to }, userEvent: 'select.pointer' });
      return true;
    },
  });
}

export function createEditor(o: EditorOptions): EditorView {
  // CommonMark with GitHub's extensions: the dialect the reading view renders
  // with marked, so what looks struck through or tabled while writing is what
  // reads that way. (The fuller markdownLanguage also takes ~x~ as subscript.)
  // And the page's frontmatter, when the editor has put some at the top of
  // the text.
  const language =
    o.language === 'javascript'
      ? javascript()
      : frontmatterAware(o.doc, (front) =>
          markdown({ base: commonmarkLanguage, extensions: front ? [GFM, Frontmatter] : [GFM], codeLanguages: languages, addKeymap: true, completeHTMLTags: false }),
        );

  const state = EditorState.create({
    doc: o.doc,
    extensions: [
      crlfOnly(o.doc) ? EditorState.lineSeparator.of('\r\n') : [],
      keymap.of([
        { key: 'Mod-s', run: () => { o.onSave?.(); return true; } },
        // Escape lets go of a selection first, then of editing.
        {
          key: 'Escape',
          run: (view) => {
            const r = view.state.selection.main;
            if (!r.empty) {
              view.dispatch({ selection: { anchor: r.head } });
              return true;
            }
            o.onEscape?.();
            return true;
          },
        },
        // Inside the editor ⌘K inserts a link, as in most writing tools,
        // instead of opening quick open and leaving the page mid-edit. The
        // keymap runs first and marks the event handled, so the page's own
        // ⌘K never sees it.
        ...(o.onLink ? [{ key: 'Mod-k', run: () => { o.onLink?.('key'); return true; } }] : []),
        // Tab is not bound: it leaves the editor, as it would a textarea.
        ...defaultKeymap,
        ...historyKeymap,
      ]),
      history(),
      drawSelection(),
      // The toolbar over a selection and the slash menu stay over the
      // editor's own column: with the chat docked beside the page, the
      // window's right edge is under the panel.
      tooltips({
        tooltipSpace: (view) => {
          const r = view.dom.getBoundingClientRect();
          return { top: 0, bottom: innerHeight, left: Math.max(0, r.left), right: Math.min(innerWidth, r.right) };
        },
      }),
      EditorView.lineWrapping,
      indentOnInput(),
      language,
      o.language === 'markdown'
        ? [
            formatting({
              onLink: o.onLink ? () => o.onLink?.('key') : undefined,
              onComment: o.onComment
                ? (view) => {
                    const r = view.state.selection.main;
                    o.onComment?.({
                      from: r.from, to: r.to, text: view.state.sliceDoc(r.from, r.to),
                      prefix: view.state.sliceDoc(Math.max(0, r.from - 64), r.from),
                      suffix: view.state.sliceDoc(r.to, Math.min(view.state.doc.length, r.to + 64)),
                    });
                  }
                : undefined,
              onAsk: o.onAsk
                ? (view) => {
                    const r = view.state.selection.main;
                    const text = view.state.sliceDoc(r.from, r.to).trim();
                    if (text) o.onAsk?.(text);
                  }
                : undefined,
            }),
            commentMarks({ onClick: o.onCommentClick, onPlaced: o.onCommentsPlaced }),
            slashMenu({ onLink: o.onLink ? () => o.onLink?.('key') : undefined, onImage: o.onImage }),
            fileHandling({ upload: o.upload, refuse: o.refuse }),
          ]
        : [],
      // Class-based, so the colours live in app.css beside the reading view's.
      appearanceSlot.of(appearanceExtensions(o)),
      EditorView.contentAttributes.of({ 'aria-label': o.label }),
      // "[[" opens the same picker: the two brackets go, and a link takes
      // their place (or they come back if nothing is picked). Not in code,
      // HTML or an address, where "[[" is just two brackets: TOML's [[bin]].
      o.onLink
        ? EditorView.inputHandler.of((view, from, to, text) => {
            if (text !== '[' || from !== to || view.state.sliceDoc(from - 1, from) !== '[') return false;
            if (inLiteral(view.state, from)) return false;
            view.dispatch({ changes: { from: from - 1, to, insert: '' } });
            o.onLink?.('brackets');
            return true;
          })
        : [],
      o.placeholder ? placeholderOf(o.placeholder) : [],
      EditorView.updateListener.of((update) => {
        // sliceDoc joins lines as the document did, where toString always
        // uses a plain newline.
        if (update.docChanged) o.onChange(update.state.sliceDoc());
      }),
    ],
  });
  // Markdown opens with the cursor where the reader clicked, or on the first
  // character they would see; set without a user event, so live preview
  // still holds its syntax hidden and nothing moves on entry.
  if (o.language !== 'markdown') return new EditorView({ state, parent: o.parent });
  const at = o.anchor
    ? resolveAnchor(state, o.anchor)
    : o.appearance === 'source' ? 0 : visibleStart(state, startPast(state, o.title ?? ''));
  const view = new EditorView({
    state: state.update({
      selection: { anchor: at },
      effects: o.anchor ? StateEffect.appendConfig.of(doubleClickOnEntry(performance.now())) : [],
    }).state,
    parent: o.parent,
    scrollTo: o.anchor ? EditorView.scrollIntoView(at, { y: 'start', yMargin: o.anchor.top }) : undefined,
  });
  // Decorated down to the click before the first paint, however far into a
  // long page it is.
  forceParsing(view, Math.min(view.state.doc.length, at + 3000), 50);
  return view;
}
