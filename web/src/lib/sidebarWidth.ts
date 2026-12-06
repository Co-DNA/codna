/** The sidebar's width, chosen by dragging its edge (SidebarEdge.svelte) and
 *  kept per browser. The choice is --sidebar-chosen on the root: app.html
 *  sets it before first paint, so a page does not shift as it loads, and
 *  app.css narrows what is shown where the window would leave the page
 *  less than PAGE_MIN. Keep these numbers the same in all three. */
const KEY = 'codna.sidebar';
export const DEFAULT_WIDTH = 248;
export const MIN_WIDTH = 200;
export const MAX_WIDTH = 480;
const PAGE_MIN = 560;

/** The widest the sidebar is shown in a window this wide. */
export function widest(windowWidth: number): number {
  return Math.min(MAX_WIDTH, Math.max(DEFAULT_WIDTH, windowWidth - PAGE_MIN));
}

/** The width the sidebar takes when asked for this one, in whole pixels. */
export function fit(width: number, windowWidth: number): number {
  return Math.round(Math.min(widest(windowWidth), Math.max(MIN_WIDTH, width)));
}

/** The width chosen last in this browser, or the usual one. */
export function savedWidth(): number {
  try {
    const width = Number(localStorage.getItem(KEY));
    if (width >= MIN_WIDTH && width <= MAX_WIDTH) return width;
  } catch {
    // Private mode: the usual width.
  }
  return DEFAULT_WIDTH;
}

/** Shows the sidebar this wide, at once. */
export function showWidth(width: number) {
  document.documentElement.style.setProperty('--sidebar-chosen', `${width}px`);
}

/** Keeps the width for next time. The usual width is kept as no choice, so
 *  whoever never chose one follows it if it changes. */
export function saveWidth(width: number) {
  try {
    if (width === DEFAULT_WIDTH) localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, String(width));
  } catch {
    // Private mode or a full store: the usual width next time.
  }
}
