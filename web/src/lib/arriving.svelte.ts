/** A page opened from a list's row. The row already says the page's title,
 *  so the page can show it at once, before it has loaded; and the row's own
 *  title is what grows into the page's as the page crosses over
 *  (routes/+layout.svelte starts that move, app.css "navigation" draws it).
 *
 *  Kept only for the one navigation the click starts: the next navigation
 *  that is not to that page forgets it. */
class Arriving {
  /** The page being opened, as a path ("/d/wiki:ops/runbook"). */
  path = $state<string | null>(null);
  /** The title its row showed. */
  title = $state('');
  /** The row's title, the end of the move that is on the list. */
  el: HTMLElement | null = null;

  /** A click on the document: remembered when it is a plain one, on a list
   *  row's own link, to a page. Enter on the row is a click too. */
  note(e: MouseEvent) {
    if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const link = (e.target as Element | null)?.closest?.('a.list-row-main');
    if (!(link instanceof HTMLAnchorElement) || link.target === '_blank') return;
    const title = link.querySelector<HTMLElement>('.list-row-title');
    const words = title?.textContent?.trim();
    let path: string;
    try {
      path = new URL(link.href).pathname;
    } catch {
      return;
    }
    if (!title || !words || !path.startsWith('/d/')) return;
    this.path = path;
    this.title = words;
    this.el = title;
  }

  /** Whether a navigation is the one a remembered click started. Any other
   *  navigation forgets the click. */
  to(path: string | undefined): boolean {
    if (path && path === this.path) return true;
    this.forget();
    return false;
  }

  /** The title to show for a page that is still loading, if it is known. */
  titleFor(path: string): string | null {
    return this.path === path && this.title ? this.title : null;
  }

  forget() {
    this.path = null;
    this.title = '';
    this.el = null;
  }
}

export const arriving = new Arriving();
