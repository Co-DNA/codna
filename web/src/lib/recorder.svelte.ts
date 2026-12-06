import { api } from './api';
import { nextPiece, sleep, transient } from './recordings';
import type { Recording } from './types';

/** Recording a meeting in the browser.
 *
 *  A meeting is long, and a phone is not a reliable place to hold one: the tab
 *  is closed, the battery dies, the network drops in a lift. So nothing is
 *  kept only in memory. MediaRecorder hands over a piece every few seconds;
 *  each is written to IndexedDB at once, and sent to the server from there,
 *  in order, as the network allows. A piece leaves the device only once the
 *  server has it. Whatever happens, at most the last few seconds are lost:
 *  pieces on the server are transcribed even if the device never comes back,
 *  and pieces still on the device are sent when the page is opened again. */

/** How often MediaRecorder hands over a piece: the most a crash can lose. */
export const PIECE_MS = 5000;

const DB = 'codna-recorder';
const RECORDINGS = 'recordings';
const PIECES = 'pieces';

/** A recording as this device keeps it. */
export interface LocalRecording {
  localId: string;
  /** The server's id, once it has been told about the recording. */
  serverId?: string;
  title: string;
  mime: string;
  filename: string;
  startedAt: number;
  /** How long it ran, as of its last piece. */
  durationMs: number;
  /** Pieces saved on this device so far, numbered from 0. */
  saved: number;
  /** Pieces the server has. */
  sent: number;
  /** Recording has stopped; nothing more will be saved. */
  stopped: boolean;
  /** The server was told it is complete. */
  finished: boolean;
}

interface StoredPiece {
  localId: string;
  n: number;
  blob: Blob;
}

let dbPromise: Promise<IDBDatabase> | null = null;

function db(): Promise<IDBDatabase> {
  dbPromise ??= new Promise((resolve, reject) => {
    const open = indexedDB.open(DB, 1);
    open.onupgradeneeded = () => {
      const d = open.result;
      if (!d.objectStoreNames.contains(RECORDINGS)) d.createObjectStore(RECORDINGS, { keyPath: 'localId' });
      if (!d.objectStoreNames.contains(PIECES)) d.createObjectStore(PIECES, { keyPath: ['localId', 'n'] });
    };
    open.onsuccess = () => resolve(open.result);
    open.onerror = () => {
      dbPromise = null;
      reject(open.error);
    };
  });
  return dbPromise;
}

function done(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => {
    tx.oncomplete = () => resolve();
    tx.onerror = () => reject(tx.error);
    tx.onabort = () => reject(tx.error);
  });
}

function result<T>(req: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    req.onsuccess = () => resolve(req.result);
    req.onerror = () => reject(req.error);
  });
}

async function put(rec: LocalRecording): Promise<void> {
  const tx = (await db()).transaction(RECORDINGS, 'readwrite');
  tx.objectStore(RECORDINGS).put($state.snapshot(rec));
  await done(tx);
}

async function savePiece(rec: LocalRecording, blob: Blob): Promise<void> {
  // The piece and the count that names it are written together, so a crash
  // between them cannot leave a piece the recording does not know about.
  const n = rec.saved;
  const tx = (await db()).transaction([RECORDINGS, PIECES], 'readwrite');
  tx.objectStore(PIECES).put({ localId: rec.localId, n, blob } satisfies StoredPiece);
  tx.objectStore(RECORDINGS).put({ ...$state.snapshot(rec), saved: n + 1 });
  await done(tx);
  rec.saved = n + 1;
}

async function getPiece(localId: string, n: number): Promise<Blob | undefined> {
  const tx = (await db()).transaction(PIECES, 'readonly');
  const p = (await result(tx.objectStore(PIECES).get([localId, n]))) as StoredPiece | undefined;
  return p?.blob;
}

async function dropPieces(localId: string, below: number): Promise<void> {
  const tx = (await db()).transaction(PIECES, 'readwrite');
  tx.objectStore(PIECES).delete(IDBKeyRange.bound([localId, 0], [localId, below], false, true));
  await done(tx);
}

async function forget(localId: string): Promise<void> {
  const tx = (await db()).transaction([RECORDINGS, PIECES], 'readwrite');
  tx.objectStore(RECORDINGS).delete(localId);
  tx.objectStore(PIECES).delete(IDBKeyRange.bound([localId, 0], [localId, Number.MAX_SAFE_INTEGER]));
  await done(tx);
}

/** Recordings on this device that have not reached the server whole. */
export async function unfinished(): Promise<LocalRecording[]> {
  try {
    const tx = (await db()).transaction(RECORDINGS, 'readonly');
    const all = (await result(tx.objectStore(RECORDINGS).getAll())) as LocalRecording[];
    return all.filter((r) => !r.finished).sort((a, b) => b.startedAt - a.startedAt);
  } catch {
    return [];
  }
}

/** The container this browser records in, best first: WebM with Opus where
 *  it can (Chrome, Firefox, Android), MP4 where it cannot (Safari). */
export function pickMime(): string {
  const options = ['audio/webm;codecs=opus', 'audio/webm', 'audio/mp4;codecs=mp4a.40.2', 'audio/mp4', 'audio/ogg;codecs=opus'];
  if (typeof MediaRecorder === 'undefined') return '';
  return options.find((m) => MediaRecorder.isTypeSupported(m)) ?? '';
}

function extension(mime: string): string {
  if (mime.includes('mp4')) return '.m4a';
  if (mime.includes('ogg')) return '.ogg';
  return '.webm';
}

function stamp(d: Date): string {
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}-${p(d.getHours())}${p(d.getMinutes())}`;
}

/** Sends a recording's saved pieces to the server, in order, for as long as
 *  there are any, and finishes it once it has stopped and all have gone. */
export class Sender {
  rec: LocalRecording = $state({} as LocalRecording);
  /** What the server last said of the recording. */
  server = $state<Recording | null>(null);
  /** Set while the network or the server is in the way; cleared when a piece gets through. */
  trouble = $state<string | null>(null);
  /** Set when the server will not take the recording; sending stops. */
  failed = $state<string | null>(null);
  private running = false;
  private wake: (() => void) | null = null;

  constructor(rec: LocalRecording) {
    this.rec = rec;
  }

  /** Something new to send, or the network came back. */
  nudge() {
    this.wake?.();
    if (!this.running) void this.run();
  }

  private async waitForNudge(ms: number) {
    await Promise.race([sleep(ms), new Promise<void>((r) => (this.wake = r))]);
    this.wake = null;
  }

  private async run() {
    this.running = true;
    let failures = 0;
    try {
      while (!this.failed) {
        const rec = this.rec;
        if (rec.finished) return;
        try {
          if (!rec.serverId) {
            const { recording } = await api.createRecording({ title: rec.title, filename: rec.filename, source: 'browser' });
            rec.serverId = recording.id;
            this.server = recording;
            await put(rec);
          }
          if (rec.sent < rec.saved) {
            const blob = await getPiece(rec.localId, rec.sent);
            if (!blob) throw new Error(`piece ${rec.sent} is missing on this device`);
            this.server = await api.putPiece(rec.serverId, rec.sent, blob);
            rec.sent += 1;
            await put(rec);
            await dropPieces(rec.localId, rec.sent);
          } else if (rec.stopped) {
            const { recording } = await api.finishRecording(rec.serverId, rec.sent);
            this.server = recording;
            rec.finished = true;
            await forget(rec.localId);
            return;
          } else {
            // Caught up with the recorder: wait for its next piece.
            await this.waitForNudge(PIECE_MS * 2);
            continue;
          }
          failures = 0;
          this.trouble = null;
        } catch (err) {
          const next = nextPiece(err);
          if (next !== undefined && rec.serverId) {
            // The server has more, or fewer, than this device thought.
            if (next > rec.sent) {
              rec.sent = Math.min(next, rec.saved);
              await put(rec);
              await dropPieces(rec.localId, rec.sent);
              continue;
            }
            if (next < rec.sent) {
              // Pieces this device let go of never arrived; what the server
              // has is all there will be. Finish with that.
              rec.sent = next;
              rec.saved = Math.min(rec.saved, next);
              rec.stopped = true;
              await put(rec);
              continue;
            }
          }
          if (!transient(err)) {
            this.failed = err instanceof Error ? err.message : String(err);
            return;
          }
          failures++;
          this.trouble = navigator.onLine === false ? 'Offline: pieces are kept on this device until the network is back.' : 'The server could not be reached; trying again.';
          await this.waitForNudge(Math.min(30_000, 1000 * 2 ** Math.min(failures, 5)));
        }
      }
    } finally {
      this.running = false;
    }
  }
}

/** A recording being made now. */
export class Recorder {
  state = $state<'idle' | 'starting' | 'recording' | 'stopping' | 'stopped'>('idle');
  elapsed = $state(0);
  level = $state(0);
  error = $state<string | null>(null);
  sender = $state<Sender | null>(null);

  private media: MediaRecorder | null = null;
  private stream: MediaStream | null = null;
  private audio: AudioContext | null = null;
  private wakeLock: { release(): Promise<void> } | null = null;
  private timer: ReturnType<typeof setInterval> | null = null;
  private started = 0;
  private saving: Promise<void> = Promise.resolve();
  private stoppedSignal: (() => void) | null = null;

  /** Asks for the microphone, and starts. Only ever called from a press of
   *  Record: nothing asks for the microphone before someone means to use it. */
  async start(title: string) {
    this.error = null;
    this.state = 'starting';
    const mime = pickMime();
    if (!mime || !navigator.mediaDevices?.getUserMedia) {
      this.error = 'This browser cannot record audio. Try a recent Chrome, Firefox or Safari.';
      this.state = 'idle';
      return;
    }
    try {
      // In a meeting room the far end of the table matters more than a
      // clean voice close up: no noise suppression, which takes quiet
      // speakers for noise.
      this.stream = await navigator.mediaDevices.getUserMedia({
        audio: { echoCancellation: false, noiseSuppression: false, autoGainControl: true },
      });
    } catch (err) {
      const name = err instanceof DOMException ? err.name : '';
      this.error =
        name === 'NotAllowedError'
          ? 'CoDNA was not allowed to use the microphone. Allow it in the browser’s site settings, then try again.'
          : name === 'NotFoundError'
            ? 'No microphone was found.'
            : `The microphone could not be opened: ${err instanceof Error ? err.message : String(err)}`;
      this.state = 'idle';
      return;
    }

    const now = new Date();
    const rec: LocalRecording = {
      localId: crypto.randomUUID(),
      title: title.trim() || `Meeting, ${now.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })}`,
      mime,
      filename: `recording-${stamp(now)}${extension(mime)}`,
      startedAt: now.getTime(),
      durationMs: 0,
      saved: 0,
      sent: 0,
      stopped: false,
      finished: false,
    };
    try {
      await put(rec);
    } catch {
      this.error = 'This browser will not let CoDNA keep the recording on the device (private browsing?), so it cannot record safely.';
      this.release();
      this.state = 'idle';
      return;
    }
    const sender = new Sender(rec);
    this.sender = sender;

    this.media = new MediaRecorder(this.stream, { mimeType: mime, audioBitsPerSecond: 64_000 });
    this.media.ondataavailable = (e) => {
      if (!e.data || e.data.size === 0) return;
      const blob = e.data;
      // One at a time, in order: piece n is written before piece n+1.
      this.saving = this.saving.then(async () => {
        sender.rec.durationMs = Date.now() - this.started;
        try {
          await savePiece(sender.rec, blob);
          sender.nudge();
        } catch {
          this.error = 'A piece of the recording could not be kept on this device. Stop, and start a new recording.';
        }
      });
    };
    this.media.onstop = () => this.stoppedSignal?.();
    this.media.onerror = () => {
      this.error = 'The browser stopped recording.';
      void this.stop();
    };
    this.started = Date.now();
    this.media.start(PIECE_MS);
    this.state = 'recording';
    this.timer = setInterval(() => (this.elapsed = Date.now() - this.started), 250);
    this.meter();
    void this.keepAwake();
    document.addEventListener('visibilitychange', this.onVisible);
    window.addEventListener('online', this.onOnline);
  }

  /** Stops, keeps the last piece, and leaves the rest to the sender. */
  async stop() {
    if (this.state !== 'recording' || !this.media) return;
    this.state = 'stopping';
    const stopped = new Promise<void>((r) => (this.stoppedSignal = r));
    if (this.media.state !== 'inactive') this.media.stop();
    await Promise.race([stopped, sleep(3000)]);
    await this.saving;
    const sender = this.sender;
    if (sender) {
      sender.rec.stopped = true;
      sender.rec.durationMs = Date.now() - this.started;
      await put(sender.rec).catch(() => {});
      sender.nudge();
    }
    this.release();
    this.state = 'stopped';
  }

  private release() {
    if (this.timer) clearInterval(this.timer);
    this.timer = null;
    this.stream?.getTracks().forEach((t) => t.stop());
    this.stream = null;
    void this.audio?.close().catch(() => {});
    this.audio = null;
    void this.wakeLock?.release().catch(() => {});
    this.wakeLock = null;
    document.removeEventListener('visibilitychange', this.onVisible);
    window.removeEventListener('online', this.onOnline);
    this.level = 0;
  }

  private meter() {
    if (!this.stream || typeof AudioContext === 'undefined') return;
    try {
      this.audio = new AudioContext();
      const source = this.audio.createMediaStreamSource(this.stream);
      const analyser = this.audio.createAnalyser();
      analyser.fftSize = 512;
      source.connect(analyser);
      const data = new Uint8Array(analyser.fftSize);
      const tick = () => {
        if (!this.audio || this.state !== 'recording') return;
        analyser.getByteTimeDomainData(data);
        let peak = 0;
        for (const v of data) peak = Math.max(peak, Math.abs(v - 128));
        this.level = Math.min(1, peak / 64);
        requestAnimationFrame(tick);
      };
      requestAnimationFrame(tick);
    } catch {
      // The meter is reassurance, not the recording.
    }
  }

  // A phone that locks its screen may stop a page recording; keeping the
  // screen on while recording keeps the page in front.
  private async keepAwake() {
    try {
      const nav = navigator as Navigator & { wakeLock?: { request(type: 'screen'): Promise<{ release(): Promise<void> }> } };
      this.wakeLock = (await nav.wakeLock?.request('screen')) ?? null;
    } catch {
      this.wakeLock = null;
    }
  }

  private onVisible = () => {
    if (document.visibilityState === 'visible' && this.state === 'recording') void this.keepAwake();
  };

  private onOnline = () => this.sender?.nudge();
}

/** Picks up a recording this device did not finish sending. */
export function resume(rec: LocalRecording): Sender {
  const sender = new Sender({ ...rec, stopped: true });
  void put(sender.rec).then(() => sender.nudge());
  return sender;
}

/** Throws away a recording this device holds, and what the server has of it. */
export async function discard(rec: LocalRecording): Promise<void> {
  if (rec.serverId) {
    try {
      await api.discardRecording(rec.serverId);
    } catch {
      // Finished already, or gone: either way nothing is left to discard there.
    }
  }
  await forget(rec.localId);
}
