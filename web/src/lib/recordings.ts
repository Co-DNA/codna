import { api } from './api';
import { ApiError, type Recording } from './types';

/** Recordings are sent in pieces: each request stays under what a proxy in
 *  front of CoDNA takes, and an upload cut off part-way picks up where it
 *  stopped rather than starting again. */
export const PIECE_BYTES = 8 * 1024 * 1024;

/** Whether a file is one the upload page sends as a recording. The server
 *  sniffs the bytes again; this only routes it. */
export function isRecording(file: File): boolean {
  if (file.type.startsWith('audio/') || file.type.startsWith('video/')) return true;
  return /\.(mp3|m4a|wav|ogg|oga|opus|webm|mp4|mov|mkv|aac|flac|amr|3gp|wma|avi)$/i.test(file.name);
}

/** The piece the server waits for, from a 409 it answered. */
export function nextPiece(err: unknown): number | undefined {
  return err instanceof ApiError && err.status === 409 ? (err as ApiError & { next?: number }).next : undefined;
}

/** Whether a failed request is worth sending again: the network, or the
 *  server busy or restarting. Anything else is the server's answer. */
export function transient(err: unknown): boolean {
  if (!(err instanceof ApiError)) return true;
  return err.status === 0 || err.status === 408 || err.status === 429 || err.status >= 500;
}

export const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

const resumeKey = (file: File) => `codna.recording-upload:${file.name}:${file.size}:${file.lastModified}`;

/** Sends a file as a recording, a piece at a time, and finishes it. The same
 *  file picked again after an interrupted upload carries on from the last
 *  piece the server has. */
export async function uploadRecording(
  file: File,
  onProgress: (sent: number, total: number) => void,
  signal?: AbortSignal,
): Promise<Recording> {
  let pieceBytes = PIECE_BYTES;
  let rec: Recording | null = null;
  try {
    const saved = JSON.parse(localStorage.getItem(resumeKey(file)) ?? 'null') as { id: string; piece: number } | null;
    if (saved) {
      const { recording } = await api.recording(saved.id);
      if (recording.status === 'uploading') {
        rec = recording;
        pieceBytes = saved.piece;
      }
    }
  } catch {
    // Nothing to pick up from: start afresh.
  }
  if (!rec) {
    ({ recording: rec } = await api.createRecording({ filename: file.name, source: 'upload', size: file.size }));
    try {
      localStorage.setItem(resumeKey(file), JSON.stringify({ id: rec.id, piece: pieceBytes }));
    } catch {
      // Without storage an interrupted upload starts again; nothing worse.
    }
  }

  const count = Math.max(1, Math.ceil(file.size / pieceBytes));
  let n = rec.pieces;
  let failures = 0;
  onProgress(Math.min(n * pieceBytes, file.size), file.size);
  while (n < count) {
    if (signal?.aborted) throw new DOMException('Stopped', 'AbortError');
    const piece = file.slice(n * pieceBytes, Math.min((n + 1) * pieceBytes, file.size));
    try {
      await api.putPiece(rec.id, n, piece, signal);
      n++;
      failures = 0;
      onProgress(Math.min(n * pieceBytes, file.size), file.size);
    } catch (err) {
      const next = nextPiece(err);
      if (next !== undefined) {
        n = next;
        continue;
      }
      if (!transient(err) || ++failures > 8 || signal?.aborted) throw err;
      await sleep(Math.min(30_000, 1000 * 2 ** failures));
    }
  }
  const { recording } = await api.finishRecording(rec.id, count);
  try {
    localStorage.removeItem(resumeKey(file));
  } catch {
    // Left behind, it finds the upload finished and starts afresh.
  }
  return recording;
}

/** Waits for a finished recording's page to be filed, which the server does
 *  in the background a moment after the last piece. */
export async function waitForPage(id: string, timeoutMs = 60_000): Promise<Recording> {
  const until = Date.now() + timeoutMs;
  for (;;) {
    const { recording } = await api.recording(id);
    if (recording.address || Date.now() > until) return recording;
    await sleep(1000);
  }
}

/** A time in a recording as people write it: 0:05, 12:40, 1:02:34. */
export function clock(ms: number): string {
  const t = Math.max(0, Math.floor(ms / 1000));
  const h = Math.floor(t / 3600);
  const m = Math.floor(t / 60) % 60;
  const s = String(t % 60).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${s}` : `${m}:${s}`;
}

/** A file's size as a file manager shows it: 81 KB, 12 MB, 336 MB, 1.2 GB. */
export function fileSize(bytes: number): string {
  if (bytes >= 1e9) return `${(bytes / 1e9).toFixed(1)} GB`;
  if (bytes >= 10e6) return `${Math.round(bytes / 1e6)} MB`;
  if (bytes >= 1e6) return `${(bytes / 1e6).toFixed(1)} MB`;
  return `${Math.max(1, Math.round(bytes / 1e3))} KB`;
}

const seconds = (s: number) => clock(s * 1000);

/** What to tell whoever sent a file that arrived cut short, a download that stopped
 *  part-way: how much of it is here, and what to do. Null for a whole file. */
export function cutShortWords(r: Pick<Recording, 'cut_short' | 'bytes'>): string | null {
  const c = r.cut_short;
  if (!c) return null;
  const length = c.length_seconds ? seconds(c.length_seconds) : '';
  const sound = c.sound_seconds != null ? seconds(c.sound_seconds) : '';
  let what: string;
  if (length && sound && c.sound_seconds! < 1) what = `it says it is ${length} long, but none of its sound is here`;
  else if (length && sound) what = `it says it is ${length} long, but only its first ${sound} is here`;
  else if (sound) what = `only its first ${sound} is here`;
  else if (length) what = `it says it is ${length} long, but only part of it is here`;
  else what = 'part of it is missing';
  if (c.whole_bytes) {
    const whole = fileSize(c.whole_bytes);
    return `This file is cut short: ${what} (${fileSize(r.bytes)} of ${whole}). ` +
      `Download it again, check it comes to about ${whole}, and upload that.`;
  }
  return `This file is cut short: ${what}. Download it again, and upload the whole file.`;
}

/** The same, as a recording's page says it above its transcript, which opens with the
 *  whole of it: a few words. */
export function cutShortBrief(r: Pick<Recording, 'cut_short' | 'bytes'>): string | null {
  const c = r.cut_short;
  if (!c) return null;
  if (c.sound_seconds != null && c.length_seconds) {
    return c.sound_seconds < 1
      ? `Cut short: none of its sound is in this file`
      : `Cut short: only the first ${seconds(c.sound_seconds)} of ${seconds(c.length_seconds)} is in this file`;
  }
  if (c.sound_seconds != null) return `Cut short: only the first ${seconds(c.sound_seconds)} is in this file`;
  if (c.whole_bytes) return `Cut short: only ${fileSize(r.bytes)} of ${fileSize(c.whole_bytes)} is in this file`;
  return 'Cut short: part of this file is missing';
}

/** Where a recording's transcript stands, in words. */
export function transcriptionWords(r: Pick<Recording, 'status' | 'progress' | 'error'>): string {
  switch (r.status) {
    case 'uploading':
      return 'Still arriving';
    case 'meeting':
      return 'Meeting in progress';
    case 'queued':
      return 'Waiting to be transcribed';
    case 'transcribing':
      return r.progress != null ? `Being transcribed, ${Math.round(r.progress * 100)}%` : 'Being transcribed';
    case 'done':
      return 'Transcribed';
    case 'failed':
      return r.error ? `Not transcribed: ${r.error}` : 'Not transcribed';
    case 'untranscribed':
      return 'Kept, not transcribed';
  }
}

/** Opens a call in a new tab. The tab is opened at once, while the click that
 *  asked for it still counts, and pointed at the call once the server has
 *  given a link: a tab opened only after waiting on the server is one a
 *  browser blocks as a pop-up. Gives back whether a tab could be opened. */
export async function openCall(link: () => Promise<string | undefined>): Promise<boolean> {
  const tab = window.open('', '_blank');
  if (tab) tab.opener = null;
  try {
    const url = await link();
    if (!url) {
      tab?.close();
      return false;
    }
    if (!tab) return false;
    tab.location.href = url;
    return true;
  } catch (err) {
    tab?.close();
    throw err;
  }
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** What a meeting is called until someone renames it: when it started, in
 *  the person's own time, as "Meeting, 19 Oct 15:30". */
export function meetingTitle(at: Date): string {
  return `Meeting, ${at.getDate()} ${MONTHS[at.getMonth()]} ${clockTime(at)}`;
}

const DAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];

/** A time of day in the person's own time, as the call's pages show it: 15:30. */
export function clockTime(at: Date): string {
  return `${String(at.getHours()).padStart(2, '0')}:${String(at.getMinutes()).padStart(2, '0')}`;
}

/** When a planned meeting is, in the person's own time: "today at 15:00",
 *  "tomorrow at 15:00", "Tue 10 Nov at 15:00", with the year when it is not
 *  this one. */
export function plannedFor(at: Date, now = new Date()): string {
  const day = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const days = Math.round((day(at) - day(now)) / 86_400_000);
  if (days === 0) return `today at ${clockTime(at)}`;
  if (days === 1) return `tomorrow at ${clockTime(at)}`;
  const year = at.getFullYear() === now.getFullYear() ? '' : ` ${at.getFullYear()}`;
  return `${DAYS[at.getDay()]} ${at.getDate()} ${MONTHS[at.getMonth()]}${year} at ${clockTime(at)}`;
}

/** The speakers a transcript's frontmatter lists, as the page calls them now. */
export function speakersOf(frontmatter: Record<string, unknown> | undefined): string[] {
  const list = frontmatter?.speakers;
  return Array.isArray(list) ? list.filter((s): s is string => typeof s === 'string' && s !== '') : [];
}

/** The names a transcript's speakers were given by voice (adr/0067): nobody said so, the
 *  voice was close to one this person named before. Theirs to confirm or put right. */
export function namedByVoice(frontmatter: Record<string, unknown> | undefined): string[] {
  const given = frontmatter?.recognised_speakers;
  return given && typeof given === 'object' && !Array.isArray(given) ? Object.keys(given) : [];
}

/** Marks each paragraph's opening speaker in a rendered transcript as something to press,
 *  for whoever may name them (adr/0067), and calls `pick` with the speaker pressed. A
 *  transcript's paragraph opens with the speaker in bold, so only a bold that opens a
 *  paragraph and reads as one of `speakers` is marked. Gives back how to undo it. */
export function markSpeakers(prose: HTMLElement, speakers: string[], pick: (speaker: string) => void): () => void {
  const known = new Set(speakers);
  const marked: HTMLElement[] = [];
  for (const el of prose.querySelectorAll<HTMLElement>(':scope > p > strong:first-child')) {
    const who = el.textContent ?? '';
    if (el.previousSibling || !known.has(who)) continue;
    el.classList.add('speaker-name');
    el.setAttribute('role', 'button');
    el.setAttribute('tabindex', '0');
    el.setAttribute('title', `Say who ${who} is`);
    marked.push(el);
  }
  const pressed = (event: Event) => {
    const el = event.target instanceof Element ? event.target.closest<HTMLElement>('strong.speaker-name') : null;
    if (!el) return;
    if (event instanceof KeyboardEvent && event.key !== 'Enter' && event.key !== ' ') return;
    event.preventDefault();
    event.stopPropagation();
    pick(el.textContent ?? '');
  };
  prose.addEventListener('click', pressed);
  prose.addEventListener('keydown', pressed);
  return () => {
    prose.removeEventListener('click', pressed);
    prose.removeEventListener('keydown', pressed);
    for (const el of marked) {
      el.classList.remove('speaker-name');
      el.removeAttribute('role');
      el.removeAttribute('tabindex');
      el.removeAttribute('title');
    }
  };
}
