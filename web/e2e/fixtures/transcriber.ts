import { createServer, type Server } from 'node:http';

/** A transcription service for the browser tests: the contract in
 *  docs/transcription.md, answering every job with the same transcript at
 *  once, and a meeting sent as tracks with a line from each speaker. A file
 *  whose name has "voices" in it comes back with a voiceprint of each speaker,
 *  the same two voices every time (adr/0067). It reads
 *  text aloud too (docs/speech.md), as a second of silence. Start CoDNA with CODNA_TRANSCRIBE_URL=http://127.0.0.1:<port> and
 *  CODNA_TRANSCRIBE_TOKEN=e2e-transcribe-token to use it. */
export const TRANSCRIBE_PORT = Number(process.env.CODNA_E2E_TRANSCRIBE_PORT ?? 8099);
/** 0.0.0.0 when the browser runs in a container and CoDNA outside it. */
const TRANSCRIBE_HOST = process.env.CODNA_E2E_TRANSCRIBE_HOST ?? '127.0.0.1';
export const TRANSCRIBE_TOKEN = 'e2e-transcribe-token';
export const NOTICE = 'Recordings on this workspace are kept to improve speech recognition.';

/** A second of silent MP3: MPEG-1 Layer III frames at 128 kbit/s, 44.1 kHz,
 *  with nothing in them. */
export const SILENCE = Buffer.concat(
  Array.from({ length: 38 }, () => {
    const frame = Buffer.alloc(417);
    frame.set([0xff, 0xfb, 0x90, 0x64]);
    return frame;
  }),
);

export interface Received {
  id: string;
  filename: string;
  type: string;
  bytes: number;
  /** The speakers of a meeting sent as tracks, in the order listed. */
  speakers?: string[];
}

interface TrackEntry {
  part: string;
  speaker: string;
  offset: number;
}

/** The list of tracks, the first part of a multipart job. */
function trackList(body: Buffer, contentType: string): TrackEntry[] | null {
  const m = contentType.match(/boundary=(?:"([^"]+)"|([^;\s]+))/);
  if (!m) return null;
  const boundary = `--${m[1] ?? m[2]}`;
  const text = body.toString('latin1');
  const head = text.indexOf('\r\n\r\n', text.indexOf(boundary));
  const end = text.indexOf(`\r\n${boundary}`, head);
  if (head < 0 || end < 0) return null;
  return JSON.parse(Buffer.from(text.slice(head + 4, end), 'latin1').toString('utf8'));
}

const SEGMENTS = [
  { start: 0, end: 4, speaker: 'Speaker 1', text: 'Shall we start with the roadmap?' },
  { start: 4.5, end: 9, speaker: 'Speaker 2', text: 'Yes, the import work landed on Friday.' },
];

/** A voiceprint as a service sends one: numbers of length one that point one
 *  way for one voice, as base64 of little-endian floats. */
function voiceprint(voice: number): string {
  const v = new Float32Array(32);
  v[voice] = 1;
  return Buffer.from(v.buffer).toString('base64');
}

export function startTranscriber(): Promise<{ server: Server; received: Received[]; spoken: string[] }> {
  const received: Received[] = [];
  const spoken: string[] = [];
  const tracks = new Map<string, TrackEntry[]>();
  const server = createServer((req, res) => {
    const reply = (status: number, body?: unknown) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(body === undefined ? undefined : JSON.stringify(body));
    };
    if (req.headers.authorization !== `Bearer ${TRANSCRIBE_TOKEN}`) return reply(401, { error: 'unknown token' });
    const url = new URL(req.url ?? '/', 'http://localhost');
    if (req.method === 'GET' && url.pathname === '/v1/policy') {
      return reply(200, { retained: true, notice: NOTICE, tracks: true, speech: true, speech_engine: 'e2e-tts', speech_voice: 'Quiet' });
    }
    if (req.method === 'POST' && url.pathname === '/v1/speech') {
      const chunks: Buffer[] = [];
      req.on('data', (chunk: Buffer) => chunks.push(chunk));
      req.on('end', () => {
        spoken.push(JSON.parse(Buffer.concat(chunks).toString('utf8')).text);
        res.writeHead(200, { 'Content-Type': 'audio/mpeg', 'Content-Length': SILENCE.length, 'X-Speech-Engine': 'e2e-tts' });
        res.end(SILENCE);
      });
      return;
    }
    if (req.method === 'POST' && url.pathname === '/v1/jobs') {
      const chunks: Buffer[] = [];
      req.on('data', (chunk: Buffer) => chunks.push(chunk));
      req.on('end', () => {
        const body = Buffer.concat(chunks);
        const type = String(req.headers['content-type']);
        const id = `e2e-${received.length + 1}`;
        const list = type.startsWith('multipart/form-data') ? trackList(body, type) : null;
        if (list) tracks.set(id, list);
        received.push({ id, filename: url.searchParams.get('filename') ?? '', type, bytes: body.length, speakers: list?.map((t) => t.speaker) });
        reply(202, { id, status: 'queued' });
      });
      return;
    }
    const job = url.pathname.match(/^\/v1\/jobs\/(.+)$/);
    if (job && req.method === 'DELETE') return reply(204);
    if (job && req.method === 'GET') {
      const list = tracks.get(job[1]);
      const segments = list
        ? [...list].sort((a, b) => a.offset - b.offset)
          .map((t) => ({ start: t.offset, end: t.offset + 3, speaker: t.speaker, text: `This is ${t.speaker} speaking.` }))
        : SEGMENTS;
      const voiced = !list && received.find((r) => r.id === job[1])?.filename.includes('voices');
      return reply(200, {
        id: job[1],
        status: 'done',
        result: {
          language: 'en', duration: 12.4, engine: 'e2e-whisper',
          speakers: [...new Set(segments.map((s) => s.speaker))], segments,
          retained: true, notice: NOTICE,
          ...(voiced ? {
            voiceprints: {
              model: 'e2e-voices', threshold: 0.65, margin: 0.1,
              prints: [{ speaker: 'Speaker 1', print: voiceprint(1), seconds: 30 }, { speaker: 'Speaker 2', print: voiceprint(2), seconds: 30 }],
            },
          } : {}),
        },
      });
    }
    reply(404, { error: 'not found' });
  });
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(TRANSCRIBE_PORT, TRANSCRIBE_HOST, () => resolve({ server, received, spoken }));
  });
}
