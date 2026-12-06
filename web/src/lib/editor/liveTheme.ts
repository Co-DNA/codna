import { EditorView } from '@codemirror/view';

/** The live editor's look: the reading view's, so that clicking into a page
 *  to edit it changes nothing but the cursor. Mirrors `.prose` in app.css
 *  (the "rendered markdown" section); a change to one belongs in the other.
 *
 *  It does not borrow the `prose` class itself: the reading view is the one
 *  element called that on a page, and much assumes so. */
export const liveTheme = EditorView.theme({
  '&': {
    color: 'var(--text)',
    backgroundColor: 'transparent',
    fontSize: 'var(--step-1)',
  },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'var(--font-sans)', lineHeight: 'var(--leading-page)', padding: '0' },
  // A blank line, or a quote's ">" alone, is the reading view's block gap:
  // 1rem, Notion's 16px, in every language (livePreview.ts marks them).
  '.cm-line.cm-md-blank': { lineHeight: '1rem' },
  // A hidden ">" leaves CodeMirror's 1em widget buffer, which sits on the
  // text-top and would make the line a pixel taller.
  '.cm-line.cm-md-blank .cm-widgetBuffer': { verticalAlign: 'top' },
  // A drawn table wraps as reading does. CodeMirror's line wrapping breaks
  // words anywhere, which would squeeze every column to a few letters; this
  // lets a wide table keep its columns and scroll in its frame instead.
  '.cm-md-table-block': { whiteSpace: 'normal', wordBreak: 'normal', overflowWrap: 'normal' },
  // The content reaches down, so a click below the last line lands in it.
  '.cm-content': { padding: '0', caretColor: 'var(--text)', minHeight: 'var(--editor-min-height, 40vh)' },
  '.cm-line': { padding: '0' },
  '.cm-cursor, .cm-dropCursor': { borderLeftColor: 'var(--text)', borderLeftWidth: '1.5px' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, .cm-content ::selection': {
    backgroundColor: 'var(--selection)',
  },
  '.cm-placeholder': { color: 'var(--text-faint)', fontStyle: 'normal' },

  // Headings, as .prose h1-h6 in app.css. Above one, the blank line before
  // it and this padding make reading's margin (the block gap, plus 1.25rem
  // for h1, 1rem for h2 and 0.5rem for h3); below, 4px, then the blank line
  // after it.
  '.cm-line.cm-md-h': { fontWeight: '600', lineHeight: 'var(--leading-heading)', paddingTop: '0', paddingBottom: 'var(--space-1)' },
  '.cm-line.cm-md-h1': { fontSize: 'var(--step-4)', letterSpacing: '-0.01em', paddingTop: '1.25rem' },
  '.cm-line.cm-md-h2': { fontSize: 'var(--step-3)', paddingTop: '1rem' },
  '.cm-line.cm-md-h3': { fontSize: 'var(--step-2)', paddingTop: '0.5rem' },
  '.cm-line.cm-md-h4, .cm-line.cm-md-h5, .cm-line.cm-md-h6': { fontSize: 'var(--step-1)' },
  // A page that starts with a heading starts at its top, as reading does --
  // and so does one whose first heading follows the title heading it hides
  // (blocks.ts), which reading leaves out.
  '.cm-content > .cm-line.cm-md-h:first-child, .cm-content > .cm-md-title-hidden:first-child + .cm-line.cm-md-h': { paddingTop: '0' },
  // And so does one under the page's frontmatter, drawn as its properties
  // (blocks.ts), which reading puts above the text.
  '.cm-content > .cm-md-front-block:first-child + .cm-line.cm-md-h, .cm-content > .cm-md-front-block:first-child + .cm-md-title-hidden + .cm-line.cm-md-h': { paddingTop: '0' },
  '.cm-line.cm-md-h:lang(ka)': { letterSpacing: '0' },
  '.cm-line.cm-md-h2:lang(ka)': { fontWeight: '700' },
  '.cm-line.cm-md-setext': { fontSize: 'var(--step--1)', color: 'var(--text-faint)', lineHeight: '1.4' },

  // Syntax while it shows: there, but out of the way.
  '.cm-md-mark': { color: 'var(--text-faint)', fontWeight: 'normal', fontStyle: 'normal', textDecoration: 'none' },
  '.cm-md-url': { color: 'var(--text-faint)', fontFamily: 'var(--font-mono)', fontWeight: '450', fontSynthesis: 'none', fontVariantLigatures: 'none', fontSize: '0.85em' },

  '.cm-md-em': { fontStyle: 'italic' },
  '.cm-md-strong': { fontWeight: '600' },
  '.cm-md-strike': { textDecoration: 'line-through' },
  // As .prose :not(pre) > code: ink on a quiet fill.
  '.cm-md-code-inline': {
    fontFamily: 'var(--font-mono)',
    fontWeight: '450',
    fontSynthesis: 'none',
    fontVariantLigatures: 'none',
    fontSize: '0.95em',
    lineHeight: '1',
    padding: '0.1em 0.3em',
    background: 'var(--code-inline-bg)',
    borderRadius: 'var(--radius-sm)',
    color: 'var(--text)',
  },
  // As links read: text, with a solid underline.
  '.cm-md-link': {
    color: 'var(--text)',
    textDecoration: 'underline',
    textDecorationColor: 'var(--link-line)',
    textDecorationThickness: '1px',
    textUnderlineOffset: '3px',
    cursor: 'text',
  },
  '.cm-md-image': { color: 'var(--text-muted)', fontStyle: 'italic' },

  '.cm-line.cm-md-quote': {
    borderLeft: '3px solid currentColor',
    paddingLeft: '14px',
    color: 'var(--text)',
  },
  // A callout ("> [!NOTE]") is drawn in app.css, beside .prose .callout, so
  // each kind's fill and icon are written once.

  // Lists hang as in reading (ul and ol pad by 26px): the bullet sits in
  // the margin, wrapped lines align with the text.
  '.cm-line.cm-md-li': { textIndent: '-26px' },
  '.cm-line.cm-md-li-1': { paddingLeft: '26px' },
  '.cm-line.cm-md-li-2': { paddingLeft: '52px' },
  '.cm-line.cm-md-li-3': { paddingLeft: '78px' },
  '.cm-line.cm-md-li-4': { paddingLeft: '104px' },
  '.cm-line.cm-md-li-next': { paddingTop: 'var(--space-1)' },
  '.cm-md-bullet': { display: 'inline-block', width: '26px', textIndent: '0', paddingLeft: '6px' },
  '.cm-md-listnum': { color: 'var(--text-muted)' },
  '.cm-md-task': { margin: '0 0.45em 0 0', verticalAlign: '-0.1em', cursor: 'pointer', accentColor: 'var(--accent)' },

  '.cm-line.cm-md-code': {
    fontFamily: 'var(--font-mono)',
    fontWeight: '450',
    fontSynthesis: 'none',
    fontVariantLigatures: 'contextual',
    fontSize: 'var(--step-code)',
    lineHeight: '1.6',
    background: 'var(--bg-code)',
    borderLeft: '1px solid var(--border)',
    borderRight: '1px solid var(--border)',
    padding: '0 var(--space-4)',
  },
  '.cm-line.cm-md-code-first': {
    borderTop: '1px solid var(--border)',
    borderTopLeftRadius: 'var(--radius)',
    borderTopRightRadius: 'var(--radius)',
    paddingTop: 'var(--space-2)',
  },
  '.cm-line.cm-md-code-last': {
    borderBottom: '1px solid var(--border)',
    borderBottomLeftRadius: 'var(--radius)',
    borderBottomRightRadius: 'var(--radius)',
    paddingBottom: 'var(--space-2)',
  },
  // The fences read like a language label, small and faint.
  '.cm-line.cm-md-fence': { color: 'var(--text-faint)', fontSize: '0.8em' },

  '.cm-md-rule': { display: 'inline-block', width: '100%', borderTop: '1px solid var(--border)', verticalAlign: 'middle' },

  // Tables stay as written, in a typewriter face so their columns line up.
  '.cm-line.cm-md-table': { fontFamily: 'var(--font-mono)', fontWeight: '450', fontSynthesis: 'none', fontVariantLigatures: 'none', fontSize: '0.85em' },
  '.cm-line.cm-md-table-head': { fontWeight: '600' },
  // The page's frontmatter, at the top (docs/adr/0049): as written, set apart.
  '.cm-line.cm-md-front': { fontFamily: 'var(--font-mono)', fontWeight: '450', fontSynthesis: 'none', fontVariantLigatures: 'none', fontSize: '0.85em', color: 'var(--text-muted)' },
  '.cm-line.cm-md-front-fence': { color: 'var(--text-faint)' },
  '.cm-line.cm-md-front-last': { paddingBottom: 'var(--space-3)' },
  '.cm-line.cm-md-html': { fontFamily: 'var(--font-mono)', fontWeight: '450', fontSynthesis: 'none', fontVariantLigatures: 'none', fontSize: '0.85em', color: 'var(--text-muted)' },
});
