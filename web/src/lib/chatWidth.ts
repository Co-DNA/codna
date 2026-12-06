/** The docked chat's width, chosen by dragging its edge (ChatEdge.svelte) and
 *  kept per browser. The choice is --chat-chosen on the root: app.html sets
 *  it before first paint, so a page opened with the chat beside it does not
 *  shift as it loads, and the shell (routes/+layout.svelte) narrows what is
 *  shown where the window would leave the page less than PAGE_MIN. With no
 *  choice the chat follows the window, as it always has. Keep these numbers
 *  the same in all three. */
const KEY = 'codna.chat-width';
export const MIN_WIDTH = 320;
export const MAX_WIDTH = 720;
const PAGE_MIN = 480;

/** The widest the chat is shown in a window this wide, beside a sidebar this
 *  wide (0 when it is put away). */
export function widest(windowWidth: number, sidebarWidth: number): number {
  return Math.min(MAX_WIDTH, Math.max(MIN_WIDTH, windowWidth - sidebarWidth - PAGE_MIN));
}

/** The width the chat takes when asked for this one, in whole pixels. */
export function fit(width: number, windowWidth: number, sidebarWidth: number): number {
  return Math.round(Math.min(widest(windowWidth, sidebarWidth), Math.max(MIN_WIDTH, width)));
}

/** The width chosen last in this browser, or null: the window decides. */
export function savedWidth(): number | null {
  try {
    const width = Number(localStorage.getItem(KEY));
    if (width >= MIN_WIDTH && width <= MAX_WIDTH) return width;
  } catch {
    // Private mode: no choice.
  }
  return null;
}

/** Shows the chat this wide at once, or as the window has it (null). */
export function showWidth(width: number | null) {
  const root = document.documentElement.style;
  if (width === null) root.removeProperty('--chat-chosen');
  else root.setProperty('--chat-chosen', `${width}px`);
}

/** Keeps the width for next time; null forgets the choice. */
export function saveWidth(width: number | null) {
  try {
    if (width === null) localStorage.removeItem(KEY);
    else localStorage.setItem(KEY, String(width));
  } catch {
    // Private mode or a full store: the window decides next time.
  }
}
