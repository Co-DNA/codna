<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import type { EditorView } from '@codemirror/view';
  import LinkIcon from '@lucide/svelte/icons/link';
  import FileCode from '@lucide/svelte/icons/file-code';
  import type { Language } from '$lib/editor/codemirror';
  import type { ExitAnchor, TextAnchor } from '$lib/editor/anchor';
  import { editorAppearance } from '$lib/editor/appearance.svelte';
  import { loadEditor, loadedEditor } from '$lib/editor/load';
  import { minimalChange } from '$lib/editor/diff';
  import { parseAddress, relativeHref } from '$lib/address';
  import { palette } from '$lib/palette-store.svelte';
  import { keyLabel } from '$lib/shortcuts.svelte';
  import { api } from '$lib/api';
  import { toast } from '$lib/toast.svelte';

  /** A code-aware text editor. Renders a plain textarea until CodeMirror has
   *  loaded, so the first keystroke is never lost, then hands over -- at once,
   *  on the first frame, when the module was loaded ahead (editor/load.ts). */
  let {
    value = $bindable(''),
    language = 'markdown',
    label = 'Content',
    placeholder = '',
    minHeight = '60vh',
    onsave,
    oncancel,
    onfollow,
    linkFrom,
    anchor = null,
    toolbar = true,
    title = '',
    uploadTo,
    comments,
    activeComment = null,
    oncomment,
    onask,
    oncommentclick,
    oncommentsplaced,
  }: {
    value?: string;
    language?: Language;
    label?: string;
    placeholder?: string;
    minHeight?: string;
    onsave?: () => void;
    oncancel?: () => void;
    /** Follows an in-app link that was ⌘- or Ctrl-clicked in live preview. */
    onfollow?: (href: string) => void;
    /** Where the reader clicked to start editing (editor/anchor.ts). Read
     *  once, when the editor is made. */
    anchor?: TextAnchor | null;
    /** The Link and Source buttons above the text. A page that puts them in
     *  its own row of actions, where the reading view has its buttons, turns
     *  these off, so the text starts where it did when read. */
    toolbar?: boolean;
    /** Where the text being written lives (its address, or where it will).
     *  Given, the editor can link to other documents: a Link button, ⌘K, or
     *  "[[" picks one and writes the relative link from here. */
    linkFrom?: string;
    /** The title as its field says now. Live preview leaves out a first
     *  heading that only repeats it, as reading does. */
    title?: string;
    /** The page's id, once it exists: images and PDFs pasted, dropped or
     *  chosen are added to it (docs/adr/0015). A page being written for the
     *  first time has none, and says so when a file is given to it. */
    uploadTo?: string;
    /** The page's open comment threads, marked in the text (adr/0048): each
     *  found again in the text as it is now, and moved as it is typed. */
    comments?: { id: string; quote: string; prefix: string; suffix: string; hint: number }[];
    activeComment?: string | null;
    /** Comment on the selected text: given, the selection toolbar has
     *  Comment. Read once, when the editor is made. */
    oncomment?: (sel: { from: number; to: number; text: string; prefix: string; suffix: string }) => void;
    oncommentclick?: (id: string) => void;
    /** Ask the chat about the selected text: given, the selection toolbar
     *  has Ask. Read once, when the editor is made. */
    onask?: (text: string) => void;
    /** Which threads' passages are not in the text now. */
    oncommentsplaced?: (unplaced: string[]) => void;
  } = $props();

  let picker = $state<HTMLInputElement>();

  let host = $state<HTMLDivElement>();
  let fallback = $state<HTMLTextAreaElement>();
  let view: EditorView | undefined;
  let ready = $state(false);
  let wantFocus = false;

  let editorModule: NonNullable<ReturnType<typeof loadedEditor>> | undefined;
  // Markdown is shown live or as source, as the writer last chose; other
  // languages are always code.
  const appearance = $derived(language === 'markdown' ? editorAppearance.value : 'source');

  function create(module: NonNullable<ReturnType<typeof loadedEditor>>) {
    if (!host || view) return;
    editorModule = module;
    const typing = Boolean(fallback) && document.activeElement === fallback;
    const hadFocus = wantFocus || typing;
    // What was typed into the textarea while the module loaded is in value;
    // where its cursor was carries over too -- only if someone was in it: an
    // untouched textarea reports its caret at the end of the text, which
    // would undo where a click into the page put it.
    const caret = typing && fallback ? { anchor: fallback.selectionStart, head: fallback.selectionEnd } : null;
    view = module.createEditor({
      parent: host,
      doc: value,
      language,
      label,
      placeholder,
      onChange: (next) => (value = next),
      onSave: () => onsave?.(),
      onEscape: () => oncancel?.(),
      onLink: linkFrom !== undefined ? (trigger) => void insertLink(trigger) : undefined,
      appearance,
      address: linkFrom,
      onFollow: (href) => onfollow?.(href),
      anchor: untrack(() => anchor),
      title: untrack(() => title),
      upload: uploadTo !== undefined ? (file) => api.uploadFile(uploadTo!, file) : undefined,
      refuse: (message) => toast.error(message),
      onImage: () => picker?.click(),
      onComment: oncomment ? (sel) => oncomment?.(sel) : undefined,
      onAsk: onask ? (text) => onask?.(text) : undefined,
      onCommentClick: (id) => oncommentclick?.(id),
      onCommentsPlaced: (ids) => oncommentsplaced?.(ids),
    });
    pushComments();
    if (caret && caret.head <= view.state.doc.length) view.dispatch({ selection: caret });
    ready = true;
    if (hadFocus) wantFocus = true;
  }

  onMount(() => {
    let cancelled = false;
    // Already loaded: made before the first paint, so no textarea flashes.
    const now = loadedEditor();
    if (now) create(now);
    else {
      loadEditor().then((module) => {
        if (!cancelled) create(module);
      });
    }
    return () => {
      cancelled = true;
      view?.destroy();
      view = undefined;
    };
  });

  // The host is hidden until Svelte has flushed the DOM, and a hidden element
  // cannot take focus, so focus is handed over once it shows.
  $effect(() => {
    if (!ready || !wantFocus) return;
    wantFocus = false;
    tick().then(() => view?.focus());
  });

  // Live or source, switched in place: the text, cursor and history stay.
  $effect(() => {
    const now = appearance;
    if (view && editorModule) {
      editorModule.setAppearance(view, {
        language, appearance: now, address: linkFrom, onFollow: (href) => onfollow?.(href),
        title: untrack(() => title),
      });
    }
  });

  // The threads to mark, again whenever they change.
  function pushComments() {
    if (!view || !editorModule || language !== 'markdown') return;
    view.dispatch({ effects: editorModule.setComments.of({ list: untrack(() => comments) ?? [], active: untrack(() => activeComment) }) });
  }
  $effect(() => {
    void comments;
    void activeComment;
    if (ready) pushComments();
  });

  /** Brings a thread's passage into view, marked as the one in hand. */
  export function revealComment(id: string) {
    if (view && editorModule) editorModule.revealComment(view, id);
  }

  // A retitled page shows or hides its opening heading to match.
  $effect(() => {
    const now = title;
    if (view && editorModule) view.dispatch({ effects: editorModule.setTitle.of(now) });
  });

  // Changes from outside -- a restored draft, "reload theirs" -- reach the
  // view as the smallest edit that makes them, so the cursor and undo history
  // survive. Comparing first is what keeps bind:value from looping; line
  // endings are compared as the editor counts them.
  $effect(() => {
    const next = value;
    if (!view || next === view.state.sliceDoc()) return;
    const change = minimalChange(view.state.doc.toString(), next.replace(/\r\n?/g, '\n'));
    if (change) view.dispatch({ changes: change });
  });

  /** Picks a document and writes a link to it at the cursor, around the
   *  selected words if there are any, otherwise as its title. */
  export async function insertLink(trigger: 'key' | 'brackets' | 'button') {
    const source = linkFrom ? parseAddress(linkFrom) : null;
    if (!view || !source) return;
    const at = view.state.selection.main;
    const selected = view.state.sliceDoc(at.from, at.to);
    const row = await palette.pick();
    if (!view) return;
    if (!row) {
      // Nothing picked: "[[" was typing after all.
      if (trigger === 'brackets') view.dispatch({ changes: { from: at.from, insert: '[[' }, selection: { anchor: at.from + 2 } });
      view.focus();
      return;
    }
    const target = parseAddress(row.address);
    if (!target) return;
    const text = (selected || row.title).replace(/[[\]]/g, (c) => `\\${c}`);
    const insert = `[${text}](${relativeHref(source, target)})`;
    view.dispatch({ changes: { from: at.from, to: at.to, insert }, selection: { anchor: at.from + insert.length } });
    view.focus();
  }

  /** Adds what the file picker was given where the cursor is. */
  function picked() {
    const files = Array.from(picker?.files ?? []);
    if (picker) picker.value = '';
    if (!view || !editorModule || files.length === 0) return;
    void editorModule.addFiles(view, files, view.state.selection.main.head);
    view.focus();
  }

  /** Where the cursor is, for the reading view to show the same line. */
  export function exitAnchor(): ExitAnchor | null {
    return view && editorModule && language === 'markdown' ? editorModule.exitAnchorOf(view) : null;
  }

  /** Applies someone else's changes, merged with this text, where they
   *  belong (editor/merge.ts). False when there is no CodeMirror to apply
   *  them to -- the plain textarea -- and the caller sets the value instead. */
  export function applyMerged(changes: { from: number; to: number; insert: string }[]): boolean {
    if (!view || !editorModule) return false;
    editorModule.applyMerged(view, changes);
    return true;
  }

  /** Puts markdown where the cursor is, in place of any selected text, as
   *  paragraphs of its own: an answer from the chat (docs/adr/0050). */
  export function insertBlock(markdown: string) {
    const text = markdown.trim();
    if (!text) return;
    if (!view) {
      value = value.trimEnd() + (value.trim() ? '\n\n' : '') + text + '\n';
      return;
    }
    const { from, to } = view.state.selection.main;
    const doc = view.state.doc;
    const before = doc.sliceString(Math.max(0, from - 2), from);
    const after = doc.sliceString(to, Math.min(doc.length, to + 2));
    const lead = from === 0 || before.endsWith('\n\n') ? '' : before.endsWith('\n') ? '\n' : '\n\n';
    const trail = to === doc.length ? '\n' : after.startsWith('\n\n') ? '' : after.startsWith('\n') ? '\n' : '\n\n';
    const insert = lead + text + trail;
    view.dispatch({ changes: { from, to, insert }, selection: { anchor: from + insert.length }, scrollIntoView: true });
    view.focus();
  }

  /** Where the cursor is, as an offset into the text. */
  export function cursor(): number | null {
    return view ? view.state.selection.main.head : null;
  }

  /** Puts the cursor at an offset, as near as the text allows. */
  export function placeCursor(pos: number) {
    if (!view) return;
    view.dispatch({ selection: { anchor: Math.max(0, Math.min(pos, view.state.doc.length)) }, scrollIntoView: true });
  }

  export function focus() {
    if (view) view.focus();
    else if (fallback) fallback.focus();
    else wantFocus = true;
  }
</script>

<!-- One root: a page lays the editor out beside its preview as one item. -->
<div class="editor-wrap">
{#if linkFrom !== undefined && toolbar}
  <div class="toolbar">
    <button type="button" class="btn small" onclick={() => insertLink('button')} disabled={!ready}>
      <LinkIcon /> Link to a page
    </button>
    <span class="faint small"><kbd>{keyLabel('mod')}K</kbd> or <kbd>[[</kbd> while writing</span>
    {#if language === 'markdown'}
      <!-- The markdown as it is, for whoever would rather see it. -->
      <button type="button" class="btn small source" aria-pressed={appearance === 'source'} onclick={() => editorAppearance.toggle()} title="Show the markdown as it is written">
        <FileCode /> Source
      </button>
    {/if}
  </div>
{/if}
{#if language === 'markdown'}
  <!-- The slash menu's Image asks through this. -->
  <input bind:this={picker} type="file" class="picker" accept="image/png,image/jpeg,image/gif,image/webp,application/pdf" multiple hidden onchange={picked} />
{/if}
<div class="editor-shell" style="--editor-min-height: {minHeight}">
  {#if !ready}
    <textarea class="editor" bind:this={fallback} bind:value aria-label={label} {placeholder} spellcheck="false"></textarea>
  {/if}
  <div class="host" bind:this={host} hidden={!ready}></div>
</div>
</div>

<style>
  .editor {
    width: 100%;
    min-height: var(--editor-min-height);
    padding: var(--space-4);
    font-family: var(--font-mono);
    font-weight: 450;
    font-synthesis: none;
    font-variant-ligatures: none;
    font-size: var(--step-0);
    line-height: 1.6;
    border: 1px solid var(--border-strong);
    border-radius: var(--radius);
    background: var(--bg-raised);
    resize: vertical;
  }
  .editor:focus { outline: 2px solid var(--focus); outline-offset: -1px; }
  .host[hidden] { display: none; }
  .editor-wrap { min-width: 0; }
  .toolbar { display: flex; align-items: center; gap: var(--space-3); margin-bottom: var(--space-2); flex-wrap: wrap; }
  .source { margin-left: auto; }
</style>
