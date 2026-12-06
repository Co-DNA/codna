import { isolateHistory } from '@codemirror/commands';
import { Facet, StateEffect, StateField, type EditorState } from '@codemirror/state';
import { Decoration, EditorView, WidgetType, type DecorationSet } from '@codemirror/view';

/* Images and PDFs in a page (docs/adr/0015): pasted, dropped, or chosen from
 * the slash menu. Each file is uploaded to the page, and when it is stored the
 * markdown that shows it goes where it was put -- an image as ![caption](href),
 * a PDF as a link -- on a line of its own, as a block. While it uploads, a
 * placeholder holds its place; nothing is written into the text until there is
 * something to link to, so saving mid-upload saves no half-written link. */

/** What an upload answers with: enough to write the link. */
export interface Uploaded {
  name: string;
  href: string;
  image: boolean;
}

export interface FileOptions {
  /** Adds a file to the page. Absent when the page cannot hold files yet:
   *  a new page has none until it is saved. */
  upload?: (file: File) => Promise<Uploaded>;
  /** Says why a file was not added. */
  refuse?: (message: string) => void;
}

export const fileOptions = Facet.define<FileOptions, FileOptions>({
  combine: (values) => Object.assign({}, ...values),
});

/** What a page can hold, for a file picker. */
export const ACCEPT = 'image/png,image/jpeg,image/gif,image/webp,application/pdf';

/* --- Placeholders -------------------------------------------------------- */

const addPending = StateEffect.define<{ id: number; pos: number; label: string }>({
  map: (value, change) => ({ ...value, pos: change.mapPos(value.pos, 1) }),
});
const removePending = StateEffect.define<number>();

class Pending extends WidgetType {
  constructor(readonly id: number, readonly label: string) {
    super();
  }
  eq(other: Pending) {
    return other.id === this.id;
  }
  toDOM() {
    const span = document.createElement('span');
    span.className = 'cm-md-uploading';
    span.setAttribute('role', 'status');
    span.textContent = this.label;
    return span;
  }
}

const pending = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update: (deco, tr) => {
    deco = deco.map(tr.changes);
    for (const e of tr.effects) {
      if (e.is(addPending)) {
        deco = deco.update({
          add: [Decoration.widget({ widget: new Pending(e.value.id, e.value.label), side: 1, id: e.value.id }).range(e.value.pos)],
        });
      } else if (e.is(removePending)) {
        deco = deco.update({ filter: (_from, _to, d) => d.spec.id !== e.value });
      }
    }
    return deco;
  },
  provide: (f) => EditorView.decorations.from(f),
});

/** Where a placeholder is now, if it is still there. */
function pendingAt(state: EditorState, id: number): number | null {
  let at: number | null = null;
  state.field(pending, false)?.between(0, state.doc.length, (from, _to, d) => {
    if (d.spec.id === id) {
      at = from;
      return false;
    }
  });
  return at;
}

/* --- What is written ----------------------------------------------------- */

// Names a camera, a phone or a screenshot tool gives, which say nothing
// about what is in the picture.
const GENERIC = /^(image|img|screenshot|screen shot|pasted|clipboard|untitled|photo|picture|scan|dsc|pxl|cleanshot|capture)\b|^(img|dsc|pxl|mvimg)[_-]?\d/i;

/** The caption a file is written with: its name in words, unless the name
 *  is one a device made up, which would only be noise to a reader. */
export function captionFor(filename: string): string {
  const stem = filename.replace(/\.[^.]*$/, '').trim();
  if (!stem || GENERIC.test(stem)) return '';
  return stem.replace(/[-_]+/g, ' ').replace(/\s+/g, ' ').trim();
}

/** The markdown for an uploaded file. */
export function fileMarkdown(file: Uploaded, caption: string): string {
  const text = (caption || (file.image ? '' : file.name)).replace(/[[\]\\]/g, (c) => `\\${c}`);
  return file.image ? `![${text}](${file.href})` : `[${text}](${file.href})`;
}

/** Where `text` goes to stand as a block of its own at `pos`: blank lines
 *  around it where there is prose, so it neither joins a paragraph nor
 *  takes one into itself. `cursor` is just after it. */
export function blockInsert(state: EditorState, pos: number, text: string): { from: number; insert: string; cursor: number } {
  const doc = state.doc;
  const line = doc.lineAt(pos);
  const before = state.sliceDoc(line.from, pos);
  const after = state.sliceDoc(pos, line.to);
  let prefix = '';
  if (before.trim()) prefix = '\n\n';
  else if (line.number > 1 && doc.line(line.number - 1).text.trim()) prefix = '\n';
  let suffix = '';
  if (after.trim()) suffix = '\n\n';
  else if (line.number < doc.lines && doc.line(line.number + 1).text.trim()) suffix = '\n';
  return { from: pos, insert: prefix + text + suffix, cursor: pos + prefix.length + text.length };
}

/* --- Uploading ----------------------------------------------------------- */

let nextId = 1;

/** Uploads files to the page and writes each at `pos`, in the order given. */
export async function addFiles(view: EditorView, files: File[], pos: number): Promise<void> {
  const options = view.state.facet(fileOptions);
  if (files.length === 0) return;
  if (!options.upload) {
    options.refuse?.('Save the page first: a page holds images once it exists.');
    return;
  }
  const ids = files.map((file) => ({ file, id: nextId++ }));
  view.dispatch({
    effects: ids.map(({ file, id }) => addPending.of({ id, pos, label: `Uploading ${file.name || 'image'}…` })),
  });
  for (const { file, id } of ids) {
    let uploaded: Uploaded;
    try {
      uploaded = await options.upload(file);
    } catch (err) {
      if (view.dom.isConnected) view.dispatch({ effects: removePending.of(id) });
      options.refuse?.(err instanceof Error ? err.message : String(err));
      continue;
    }
    // Editing may have ended while it uploaded; the file stays with the page
    // until it is used or collected.
    if (!view.dom.isConnected) return;
    const at = pendingAt(view.state, id);
    if (at === null) continue;
    const { from, insert, cursor } = blockInsert(view.state, at, fileMarkdown(uploaded, captionFor(file.name)));
    // The cursor follows only if it was waiting where the file was put.
    const head = view.state.selection.main;
    const follow = head.empty && head.head === at;
    view.dispatch({
      changes: { from, insert },
      effects: removePending.of(id),
      selection: follow ? { anchor: cursor } : undefined,
      annotations: isolateHistory.of('full'),
      userEvent: 'input.file',
      scrollIntoView: follow,
    });
  }
}

/** The files a paste or drop carries. A paste that also carries text is
 *  text: a spreadsheet's cells come with a picture of them, and the cells
 *  are what was meant. */
export function transferredFiles(data: DataTransfer | null, pasting: boolean): File[] {
  if (!data) return [];
  const files = Array.from(data.files ?? []);
  if (files.length === 0) return [];
  if (pasting && (data.getData('text/plain') ?? '').trim()) return [];
  return files;
}

const handlers = EditorView.domEventHandlers({
  paste(e, view) {
    const files = transferredFiles(e.clipboardData, true);
    if (files.length === 0) return false;
    e.preventDefault();
    const range = view.state.selection.main;
    if (!range.empty) view.dispatch({ changes: { from: range.from, to: range.to }, userEvent: 'delete' });
    void addFiles(view, files, view.state.selection.main.head);
    return true;
  },
  dragover(e) {
    if (!e.dataTransfer?.types.includes('Files')) return false;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
    return false;
  },
  drop(e, view) {
    const files = transferredFiles(e.dataTransfer, false);
    if (files.length === 0) return false;
    e.preventDefault();
    const pos = view.posAtCoords({ x: e.clientX, y: e.clientY }) ?? view.state.selection.main.head;
    void addFiles(view, files, pos);
    return true;
  },
});

/** Paste, drop and upload, with their placeholders. */
export function fileHandling(options: FileOptions) {
  return [fileOptions.of(options), pending, handlers];
}
