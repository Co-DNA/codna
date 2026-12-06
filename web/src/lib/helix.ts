/** The sign-in's helix ("Condense and meet", dna.js): a Svelte action on its
 *  canvas. The engine is fetched only by the page that draws it, and stopped
 *  when the canvas goes -- a password sign-in's goto('/'), or leaving -- so
 *  nothing of it is left running.
 *
 *  The pane is never left empty. If the engine cannot be fetched or started,
 *  `failed` is called, for the page to show the still helix in its place.
 *  If it started but its clock has not after WAIT ms on a page that is
 *  showing -- the browser never said the canvas was on screen -- the
 *  finished frame is drawn.
 *
 *  The gathering is played once a day on a browser: whoever has watched it
 *  today finds the helix formed, and it turns with their pointer as it does
 *  for everyone once the play has ended. */
export const WAIT = 2500;
export const SEEN = 'codna:helix-seen';

const today = () => new Date().toDateString();
function seenToday(): boolean {
  try {
    return localStorage.getItem(SEEN) === today();
  } catch {
    return false;
  }
}

export function helix(canvas: HTMLCanvasElement, failed?: () => void) {
  let dna: { stop(): void; seek(seconds: number): void } | undefined;
  let gone = false;
  let state = '';
  let played = false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const onstate = (s: string) => {
    state = s;
    if (s === 'playing') played = true;
    if (s === 'ended' && played) {
      try {
        localStorage.setItem(SEEN, today());
      } catch {
        // Played again next time.
      }
    }
  };
  void import('$lib/dna.js')
    .then(({ start, signin }) => {
      if (gone) return;
      dna = start(canvas, { scene: signin, tokens: { bg: '--bg-sunken' }, onstate });
      if (seenToday()) dna.seek(Infinity);
      timer = setTimeout(() => {
        if (state === 'waiting' && !document.hidden) dna?.seek(Infinity);
      }, WAIT);
    })
    // Not fetched, or it could not start on this canvas.
    .catch(() => {
      if (!gone) failed?.();
    });
  return {
    destroy() {
      gone = true;
      clearTimeout(timer);
      dna?.stop();
    },
  };
}
