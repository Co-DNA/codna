/** Dank Mono, for whoever has it installed. app.css names it through
 *  local() only, so its files are never shipped; app.html sets data-mono
 *  before first paint from what was found last time, so its wider cell
 *  does not shift a page as it loads. This asks the browser again once the
 *  page is up and remembers the answer. Safari and Firefox usually hide
 *  fonts a person installed, so there the answer is mostly no. */
const KEY = 'codna.mono';

export function checkMono(fonts: FontFaceSet | undefined = globalThis.document?.fonts): Promise<boolean> {
  if (!fonts?.load) return Promise.resolve(false);
  return fonts.load('16px "CoDNA Dank"').then(
    (faces) => remember(faces.length > 0),
    () => remember(false),
  );
}

function remember(dank: boolean): boolean {
  const root = document.documentElement;
  if (dank) root.dataset.mono = 'dank';
  else delete root.dataset.mono;
  try {
    if (dank) localStorage.setItem(KEY, 'dank');
    else localStorage.removeItem(KEY);
  } catch {
    // Private mode or a full store: found again next time.
  }
  return dank;
}
