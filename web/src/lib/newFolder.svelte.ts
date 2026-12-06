import { normalizePath, parseAddress } from './address';
import type { Space } from './types';

/** Making a folder is asked for from two places, a folder's own screen and
 *  the palette, and answered by one dialog (NewFolderDialog). This is what
 *  they share: whether it is open, and where the folder would be made. */
class NewFolder {
  open = $state(false);
  space = $state<Space>('wiki');
  /** The folder it is made in; "" is the top of the space. */
  path = $state('');

  ask(where: { space: Space; path: string }) {
    this.space = where.space;
    this.path = where.path;
    this.open = true;
  }

  close() {
    this.open = false;
  }
}

export const newFolder = new NewFolder();

/** Where something new starts from wherever the person is: in the folder
 *  they are browsing, or beside the document they are reading. Raw is never
 *  written by hand, so from there, and from any other screen, it is the top
 *  of Wiki. The same rule the sidebar's New menu starts a document by. */
export function placeHere(at: { url: URL; route: { id: string | null }; params: Record<string, string> }): { space: Space; path: string } {
  let space: string | null = null;
  let path = '';
  if (at.url.pathname === '/browse') {
    space = at.url.searchParams.get('space');
    path = normalizePath(at.url.searchParams.get('path') ?? '');
  } else if (at.route.id === '/d/[...address]') {
    const a = parseAddress(at.params.address ?? '');
    space = a?.space ?? null;
    path = a?.path ?? '';
  }
  return space === 'wiki' || space === 'output' ? { space, path } : { space: 'wiki', path: '' };
}
