import { Facet, Prec, StateEffect, StateField, type EditorState } from '@codemirror/state';
import { EditorView, ViewPlugin, keymap, showTooltip, type Tooltip, type TooltipView } from '@codemirror/view';
import { mount, unmount } from 'svelte';
import { editorFocus, focusTracking } from './focus';
import { headingLevel, indentListItem, isActive, outdentListItem, setHeading, toggleInline, toggleInlineCode } from './format';
import SelectionToolbar from './SelectionToolbar.svelte';
import { inLiteral } from './syntax';
import { toolbarState, type ToolbarAction, type ToolbarState } from './toolbar.svelte';

/* The formatting toolbar that appears over selected text, and the keys that
 * do the same: ⌘B, ⌘I, ⌘E, ⌘⇧X, ⌘⌥0-3, Tab and Shift-Tab in lists. Alt-F10
 * moves to the toolbar from the keyboard. It shows once a selection is made
 * -- after the pointer is let go, not while dragging -- while the editor has
 * focus, and never in code. */

export interface FormattingOptions {
  /** Links to a page: the same picker as ⌘K. */
  onLink?: () => void;
  /** Comments on the selected text (docs/adr/0048). */
  onComment?: (view: EditorView) => void;
  /** Asks the chat about the selected text (docs/adr/0050). */
  onAsk?: (view: EditorView) => void;
}

const formattingOptions = Facet.define<FormattingOptions, FormattingOptions>({
  combine: (values) => Object.assign({}, ...values),
});

/* --- Whether a pointer is selecting -------------------------------------- */

const setPointer = StateEffect.define<boolean>();
const pointerDown = StateField.define<boolean>({
  create: () => false,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(setPointer)) return e.value;
    return value;
  },
});

const pointerTracker = ViewPlugin.fromClass(
  class {
    #gone = false;
    constructor(readonly view: EditorView) {
      view.contentDOM.addEventListener('mousedown', this.#down);
    }
    #down = () => {
      this.view.dispatch({ effects: setPointer.of(true) });
      window.addEventListener('mouseup', this.#up, { once: true });
    };
    #up = () => {
      if (!this.#gone) this.view.dispatch({ effects: setPointer.of(false) });
    };
    destroy() {
      this.#gone = true;
      this.view.contentDOM.removeEventListener('mousedown', this.#down);
      window.removeEventListener('mouseup', this.#up);
    }
  },
);

/* --- The toolbar --------------------------------------------------------- */

function sync(ui: ToolbarState, state: EditorState) {
  ui.bold = isActive(state, 'StrongEmphasis');
  ui.italic = isActive(state, 'Emphasis');
  ui.strike = isActive(state, 'Strikethrough');
  ui.code = isActive(state, 'InlineCode');
  ui.heading = headingLevel(state, state.selection.main.head);
}

function run(view: EditorView, action: ToolbarAction) {
  const target = { state: view.state, dispatch: view.dispatch };
  switch (action) {
    case 'bold': toggleInline('StrongEmphasis')(target); break;
    case 'italic': toggleInline('Emphasis')(target); break;
    case 'strike': toggleInline('Strikethrough')(target); break;
    case 'code': toggleInlineCode(target); break;
    case 'h1': setHeading(1)(target); break;
    case 'h2': setHeading(2)(target); break;
    case 'h3': setHeading(3)(target); break;
    case 'link': view.state.facet(formattingOptions).onLink?.(); return;
    case 'comment': view.state.facet(formattingOptions).onComment?.(view); return;
    case 'ask': view.state.facet(formattingOptions).onAsk?.(view); return;
    case 'escape': view.focus(); return;
  }
  view.focus();
}

// One function, so CodeMirror keeps the same toolbar while the selection
// changes rather than making a new one each time.
function createToolbar(view: EditorView): TooltipView {
  const dom = document.createElement('div');
  dom.className = 'cm-format-toolbar';
  const ui = toolbarState();
  sync(ui, view.state);
  const canComment = Boolean(view.state.facet(formattingOptions).onComment);
  const canAsk = Boolean(view.state.facet(formattingOptions).onAsk);
  const component = mount(SelectionToolbar, { target: dom, props: { ui, canComment, canAsk, run: (action: ToolbarAction) => run(view, action) } });
  return {
    dom,
    update(u) {
      if (u.docChanged || u.selectionSet) sync(ui, u.state);
    },
    destroy() {
      unmount(component);
    },
  };
}

function toolbarFor(state: EditorState): Tooltip | null {
  const r = state.selection.main;
  if (r.empty || !state.field(editorFocus) || state.field(pointerDown) || inLiteral(state, r.head)) return null;
  return { pos: r.from, end: r.to, above: true, arrow: false, create: createToolbar };
}

const toolbarField = StateField.define<Tooltip | null>({
  create: toolbarFor,
  update: (_, tr) => toolbarFor(tr.state),
  provide: (f) => showTooltip.from(f),
});

/** Alt-F10: to the toolbar, if a selection has shown it. */
function focusToolbar(view: EditorView): boolean {
  const first = view.dom.querySelector<HTMLButtonElement>('.cm-format-toolbar button[tabindex="0"]');
  if (!first) return false;
  first.focus();
  return true;
}

const formattingKeys = keymap.of([
  { key: 'Mod-b', run: toggleInline('StrongEmphasis') },
  // Italic, as in every writing tool; CodeMirror's own Mod-i (select the
  // enclosing syntax) means nothing to a writer.
  { key: 'Mod-i', run: toggleInline('Emphasis') },
  { key: 'Mod-e', run: toggleInlineCode },
  { key: 'Mod-Shift-x', run: toggleInline('Strikethrough') },
  { key: 'Mod-Alt-0', run: setHeading(0) },
  { key: 'Mod-Alt-1', run: setHeading(1) },
  { key: 'Mod-Alt-2', run: setHeading(2) },
  { key: 'Mod-Alt-3', run: setHeading(3) },
  // In a list only; elsewhere Tab moves on, as from a text box.
  { key: 'Tab', run: indentListItem },
  { key: 'Shift-Tab', run: outdentListItem },
  { key: 'Alt-F10', run: focusToolbar },
]);

const toolbarTheme = EditorView.baseTheme({
  '.cm-tooltip.cm-format-toolbar': {
    border: '1px solid transparent',
    borderRadius: 'var(--radius-lg)',
    backgroundColor: 'var(--bg-raised)',
    boxShadow: 'var(--shadow-md)',
    fontFamily: 'var(--font-sans)',
  },
});

/** Formatting for a markdown editor: the keys and the toolbar. */
export function formatting(options: FormattingOptions = {}) {
  return [
    formattingOptions.of(options),
    focusTracking,
    pointerDown,
    pointerTracker,
    toolbarField,
    // Before CodeMirror's own keys: Mod-i is italic here.
    Prec.high(formattingKeys),
    toolbarTheme,
  ];
}
