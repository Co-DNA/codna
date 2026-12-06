import { StateEffect, StateField } from '@codemirror/state';
import { ViewPlugin, type EditorView } from '@codemirror/view';

/** Whether focus is anywhere in the editor, its tooltips included -- the
 *  selection toolbar among them. Tracked here rather than read from
 *  CodeMirror, whose idea of focus is the text alone, and flickers when the
 *  window loses focus to another app. Live preview hides its syntax while
 *  the editor is unfocused; the toolbar shows only while it is focused. */

const setFocus = StateEffect.define<boolean>();

export const editorFocus = StateField.define<boolean>({
  create: () => false,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(setFocus)) return e.value;
    return value;
  },
});

const focusTracker = ViewPlugin.fromClass(
  class {
    #gone = false;
    constructor(readonly view: EditorView) {
      view.dom.addEventListener('focusin', this.#in);
      view.dom.addEventListener('focusout', this.#out);
      if (view.dom.contains(document.activeElement)) queueMicrotask(this.#in);
    }
    #in = () => {
      if (!this.#gone && !this.view.state.field(editorFocus)) this.view.dispatch({ effects: setFocus.of(true) });
    };
    #out = () => {
      setTimeout(() => {
        // Another app took focus: the editor is as it was when it comes back.
        if (this.#gone || !document.hasFocus()) return;
        if (!this.view.dom.contains(document.activeElement) && this.view.state.field(editorFocus)) {
          this.view.dispatch({ effects: setFocus.of(false) });
        }
      }, 0);
    };
    destroy() {
      this.#gone = true;
      this.view.dom.removeEventListener('focusin', this.#in);
      this.view.dom.removeEventListener('focusout', this.#out);
    }
  },
);

/** The field and what keeps it current; added once, whoever needs it. */
export const focusTracking = [editorFocus, focusTracker];
