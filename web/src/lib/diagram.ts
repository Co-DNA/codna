/* Diagrams: a fenced ```mermaid block drawn as the picture it describes, as
 * GitHub draws it (docs/adr/0019). The page keeps the text -- an agent reads
 * and changes it like any other, and every change is in the page's history
 * -- and only its look is a picture.
 *
 * Mermaid is large, so drawing is a chunk of its own (diagram-draw.ts),
 * fetched the first time a page has a diagram to draw; a page with none
 * loads only this. Mermaid draws with securityLevel strict and no HTML
 * labels, and what it draws is sanitised again before it reaches the page,
 * its stylesheet kept to rules about the diagram itself. A block it cannot
 * read shows its text, with what was wrong under it. */

/** Whether a fence's info string names a diagram: its first word, as marked
 *  and the editor read it, is mermaid. */
export function isDiagramFence(info: string): boolean {
  return /^mermaid$/i.test(info.trim().split(/\s/, 1)[0] ?? '');
}

/** The figure a diagram is shown in, before it is drawn: its text, which
 *  shows if it is never drawn and when it cannot be. The reading view
 *  (markdown.ts) and the editor (editor/blocks.ts) both make it here. */
export function diagramFigure(doc: Document, source: string): HTMLElement {
  const figure = doc.createElement('div');
  figure.className = 'diagram';
  const pre = doc.createElement('pre');
  pre.className = 'diagram-source';
  const code = doc.createElement('code');
  code.textContent = source;
  pre.append(code);
  figure.append(pre);
  return figure;
}

type Drawer = typeof import('./diagram-draw');

let drawer: Promise<Drawer> | undefined;

/** Draws every diagram under `root` that is not drawn in the colours the
 *  page has now. The drawing code is fetched only for a page that has one. */
export async function drawDiagrams(root: HTMLElement): Promise<void> {
  const figures = Array.from(root.querySelectorAll<HTMLElement>('.diagram'));
  if (figures.length === 0) return;
  // Its place is held at once, rather than its text shown until it is drawn.
  for (const figure of figures) figure.dataset.diagram ??= 'pending';
  let draw: Drawer;
  try {
    draw = await (drawer ??= import('./diagram-draw'));
  } catch {
    drawer = undefined; // the next page tries again
    for (const figure of figures) {
      if (figure.dataset.diagram !== 'pending') continue;
      const error = document.createElement('p');
      error.className = 'diagram-error';
      error.textContent = 'Diagrams could not be loaded. Reload the page to try again.';
      figure.querySelector(':scope > .diagram-error')?.remove();
      figure.append(error);
      figure.dataset.diagram = 'error';
    }
    return;
  }
  await draw.drawAll(root);
}

/** Calls `redraw` whenever the page may have changed colours -- the theme
 *  chosen in CoDNA, or the system's when it follows that -- and returns how
 *  to stop. */
export function onSchemeChange(redraw: () => void): () => void {
  const media = matchMedia('(prefers-color-scheme: dark)');
  const observer = new MutationObserver(redraw);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
  media.addEventListener('change', redraw);
  return () => {
    observer.disconnect();
    media.removeEventListener('change', redraw);
  };
}
