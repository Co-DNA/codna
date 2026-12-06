/** Loads the editor module once, for whoever is likely to write.
 *
 * CodeMirror stays off the reading path: it is fetched only for a person who
 * can edit the page in front of them, and only after it has rendered -- when
 * the browser is idle, when the pointer comes over the text, or when Edit
 * takes focus. By the time they click into the text it is usually there, and
 * the editor opens on the same frame. */

type EditorModule = typeof import('./codemirror');

let pending: Promise<EditorModule> | undefined;
let loaded: EditorModule | undefined;

export function loadEditor(): Promise<EditorModule> {
  pending ??= import('./codemirror').then((m) => (loaded = m));
  return pending;
}

/** The module if it has already arrived, so an editor can be made at once. */
export function loadedEditor(): EditorModule | undefined {
  return loaded;
}

/** Starts loading, unless the connection asks to save data. A failure is
 *  forgotten, so the next attempt tries again. */
export function preloadEditor(): void {
  const connection = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
  if (connection?.saveData) return;
  loadEditor().catch(() => (pending = undefined));
}
