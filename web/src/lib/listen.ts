/** Reading aloud (docs/speech.md): what the player works out without
 *  playing anything, kept apart from it so it is tested on its own. */

export type ListenKind = 'page' | 'answer';

/** What is read aloud: a page, at the version on screen, or one of the
 *  person's chat answers. */
export interface ListenSource {
  kind: ListenKind;
  id: string;
  /** Shown in the player while it plays. */
  title: string;
  /** A page's version; a piece of another version is refused. */
  version?: number;
}

/** The speeds offered, in the order the speed button steps through them. */
export const SPEEDS = [1, 1.25, 1.5, 2] as const;

const SPEED_KEY = 'codna.listen.speed';

/** Where a page's or an answer's pieces are asked about. */
export function speechBase(kind: ListenKind, id: string): string {
  return kind === 'page'
    ? `/api/documents/${encodeURIComponent(id)}/speech`
    : `/api/chat/messages/${encodeURIComponent(id)}/speech`;
}

/** Where piece n is fetched as audio: a page's carries its version, so a
 *  page that changed since answers 409 rather than mix two versions. A
 *  version of null asks for the page as it is now. */
export function pieceUrl(source: ListenSource, n: number, version: number | null = source.version ?? null): string {
  const url = `${speechBase(source.kind, source.id)}/${n}`;
  return source.kind === 'page' && version !== null ? `${url}?version=${version}` : url;
}

/** The speed after this one, round to the first. */
export function nextSpeed(speed: number): number {
  const i = SPEEDS.findIndex((s) => s === speed);
  return SPEEDS[(i + 1) % SPEEDS.length];
}

/** How a speed is written on its button: 1×, 1.25×. */
export function speedLabel(speed: number): string {
  return `${speed}×`;
}

/** The speed chosen last in this browser, or 1×. */
export function savedSpeed(): number {
  try {
    const s = Number(localStorage.getItem(SPEED_KEY));
    if ((SPEEDS as readonly number[]).includes(s)) return s;
  } catch {
    // Private mode: the usual speed.
  }
  return 1;
}

/** Keeps the speed for next time. */
export function saveSpeed(speed: number) {
  try {
    if (speed === 1) localStorage.removeItem(SPEED_KEY);
    else localStorage.setItem(SPEED_KEY, String(speed));
  } catch {
    // Private mode: not kept.
  }
}

/** What went wrong, from an error answer's body: the API's own words, or
 *  the status's when it gave none. */
export async function refusalOf(response: Response): Promise<{ status: number; code: string; message: string }> {
  let code = 'unknown';
  let message = '';
  try {
    const body = await response.json();
    code = body?.error?.code ?? code;
    message = body?.error?.message ?? '';
  } catch {
    // Not JSON: the status says it.
  }
  if (!message) {
    message = response.status >= 500 ? 'The voice could not be reached; try again in a minute.' : 'This cannot be read aloud.';
  }
  return { status: response.status, code, message };
}
