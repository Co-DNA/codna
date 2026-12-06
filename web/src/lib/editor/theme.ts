import { EditorView } from '@codemirror/view';

/** The editor's look, in tokens. One theme serves light and dark because
 *  every colour is a CSS variable that already follows the scheme. */
export const theme = EditorView.theme({
  '&': {
    backgroundColor: 'var(--bg-raised)',
    color: 'var(--text)',
    border: '1px solid var(--border-strong)',
    borderRadius: 'var(--radius)',
    fontSize: 'var(--step-0)',
    minHeight: 'var(--editor-min-height, 60vh)',
  },
  '&.cm-focused': { outline: '2px solid var(--focus)', outlineOffset: '-1px' },
  '.cm-scroller': { fontFamily: 'var(--font-mono)', fontWeight: '450', fontSynthesis: 'none', fontVariantLigatures: 'none', lineHeight: '1.6', padding: 'var(--space-3) 0' },
  '.cm-content': { padding: '0 var(--space-4)', caretColor: 'var(--text)' },
  '.cm-line': { padding: '0' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--text)' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': {
    backgroundColor: 'var(--selection)',
  },
  '.cm-matchingBracket': { outline: '1px solid var(--border-strong)', backgroundColor: 'transparent' },
  '.cm-placeholder': { color: 'var(--text-faint)', fontStyle: 'normal' },
});
