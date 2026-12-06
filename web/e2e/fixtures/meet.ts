import { createServer, type Server } from 'node:http';

/** A meetings service for the browser tests: the contract in docs/meetings.md,
 *  with nobody ever in a call. Ending a meeting makes it ready at once, with a
 *  mix and two tracks: the host's and a guest's. Start CoDNA with
 *  CODNA_MEET_URL=http://127.0.0.1:<port> and CODNA_MEET_TOKEN=e2e-meet-token
 *  to use it. */
export const MEET_PORT = Number(process.env.CODNA_E2E_MEET_PORT ?? 8098);
/** 0.0.0.0 when the browser runs in a container and CoDNA outside it. */
const MEET_HOST = process.env.CODNA_E2E_MEET_HOST ?? '127.0.0.1';
export const MEET_TOKEN = 'e2e-meet-token';
export const GUEST = 'Levan (guest)';

export interface FakeMeeting {
  id: string;
  key: string;
  title: string;
  workspace: string;
  host: { id?: string; name: string };
  notice: string;
  /** The meeting's page in CoDNA, where members invite people. */
  page_url: string;
  status: 'scheduled' | 'waiting' | 'live' | 'ended' | 'ready' | 'failed';
  /** The time a planned meeting is for, as CoDNA asked; its call opens ten minutes before. */
  starts_at?: string;
  opens_at?: string;
  /** Called off before its call opened: ready with nothing recorded. */
  calledOff?: boolean;
  joins: string[];
  /** Who asked for what was said so far, part by part. */
  asked: string[];
  ended: boolean;
  released: boolean;
  fetched: string[];
}

export function startMeet(): Promise<{ server: Server; meetings: FakeMeeting[] }> {
  const meetings: FakeMeeting[] = [];
  const base = `http://127.0.0.1:${MEET_PORT}`;
  // Seconds of sound, not a moment: a real transcription service finds no
  // words in less.
  const files: Record<string, Buffer> = {
    'files/mix.wav': wav(12 * 16_000, 1), 'files/t1.wav': wav(8 * 16_000, 2), 'files/t2.wav': wav(6 * 16_000, 3),
  };

  const describe = (m: FakeMeeting) => ({
    id: m.id, title: m.title, status: m.status,
    guest_url: `${base}/j/guest-${m.id}`,
    created_at: new Date().toISOString(),
    ...(m.starts_at ? { starts_at: m.starts_at, opens_at: m.opens_at } : {}),
    ...(m.calledOff ? { ended_at: new Date().toISOString() } : {}),
    participants: m.status === 'waiting' || m.status === 'scheduled' || m.calledOff ? [] : [
      { id: m.host.id, name: m.host.name, guest: false },
      { name: GUEST, guest: true },
    ],
    // A part asked for is cut at once, with the host's track: what the
    // guest said comes after it.
    parts: m.asked.map((who, i) => ({
      n: i + 1, status: 'ready', asked_by: who, until: 8,
      tracks: i > 0 ? [] : [
        { path: 'files/t1.wav', content_type: 'audio/wav', bytes: files['files/t1.wav'].length, speaker: m.host.name, offset: 0, duration: 8, part: 1 },
      ],
    })),
    recording: m.status !== 'ready' || m.calledOff ? null : {
      mix: { path: 'files/mix.wav', content_type: 'audio/wav', bytes: files['files/mix.wav'].length, duration: 12 },
      tracks: [
        { path: 'files/t1.wav', content_type: 'audio/wav', bytes: files['files/t1.wav'].length, speaker: m.host.name, offset: 0, duration: 8,
          ...(m.asked.length ? { part: 1 } : {}) },
        { path: 'files/t2.wav', content_type: 'audio/wav', bytes: files['files/t2.wav'].length, speaker: GUEST, offset: 4.5, duration: 6,
          ...(m.asked.length ? { part: m.asked.length + 1 } : {}) },
      ],
    },
  });

  const server = createServer((req, res) => {
    const reply = (status: number, body?: unknown) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(body === undefined ? undefined : JSON.stringify(body));
    };
    const url = new URL(req.url ?? '/', 'http://localhost');
    // The meeting app itself, as the new tab opens it.
    if (req.method === 'GET' && url.pathname.startsWith('/j/')) {
      res.writeHead(200, { 'Content-Type': 'text/html' });
      res.end('<!doctype html><title>Meeting</title><h1>In the call</h1>');
      return;
    }
    if (req.headers.authorization !== `Bearer ${MEET_TOKEN}`) return reply(401, { error: 'unknown token' });

    let raw = '';
    req.on('data', (chunk: Buffer) => (raw += chunk.toString()));
    req.on('end', () => {
      if (req.method === 'POST' && url.pathname === '/v1/meetings') {
        const body = JSON.parse(raw || '{}');
        const key = String(req.headers['idempotency-key'] ?? '');
        let m = meetings.find((x) => key && x.key === key);
        if (!m) {
          m = {
            id: `e2e-meeting-${meetings.length + 1}`, key, title: body.title, workspace: body.workspace,
            host: body.host, notice: body.notice ?? '', page_url: body.page_url ?? '', status: 'waiting',
            joins: [], asked: [], ended: false, released: false, fetched: [],
          };
          if (body.starts_at) {
            const opens = new Date(Date.parse(body.starts_at) - 600_000);
            m.starts_at = new Date(body.starts_at).toISOString();
            m.opens_at = opens.toISOString();
            if (opens.getTime() > Date.now()) m.status = 'scheduled';
          }
          meetings.push(m);
        }
        return reply(201, describe(m));
      }
      const match = url.pathname.match(/^\/v1\/meetings\/([^/]+)(?:\/(.*))?$/);
      const m = match ? meetings.find((x) => x.id === match[1] && !x.released) : undefined;
      const sub = match?.[2] ?? '';
      if (match && req.method === 'DELETE' && sub === '') {
        if (!m) return reply(404, { error: 'no such meeting' });
        m.released = true;
        return reply(204);
      }
      if (!m) return reply(404, { error: 'no such meeting' });
      if (req.method === 'GET' && sub === '') return reply(200, describe(m));
      if (req.method === 'PATCH' && sub === '') {
        if (m.status !== 'scheduled') return reply(409, { error: "this meeting's call has opened already" });
        const at = JSON.parse(raw || '{}').starts_at;
        if (!at) return reply(400, { error: "starts_at is the meeting's new time" });
        const opens = new Date(Date.parse(at) - 600_000);
        m.starts_at = new Date(at).toISOString();
        m.opens_at = opens.toISOString();
        if (opens.getTime() <= Date.now()) m.status = 'waiting';
        return reply(200, describe(m));
      }
      if (req.method === 'POST' && sub === 'join') {
        if (m.status === 'scheduled') return reply(425, { error: 'this meeting has not opened yet', opens_at: m.opens_at });
        if (m.status !== 'waiting' && m.status !== 'live') return reply(409, { error: 'this meeting has ended' });
        const person = JSON.parse(raw || '{}').person;
        m.joins.push(person?.name ?? '');
        if (m.status === 'waiting') m.status = 'live';
        return reply(200, { url: `${base}/j/ticket-${m.id}-${m.joins.length}`, expires_at: new Date(Date.now() + 600_000).toISOString() });
      }
      if (req.method === 'POST' && sub === 'parts') {
        if (m.status !== 'live') return reply(409, { error: 'Nobody has joined this meeting yet, so nothing has been said in it.' });
        m.asked.push(JSON.parse(raw || '{}').person?.name ?? '');
        return reply(202, { n: m.asked.length, status: 'cutting', asked_at: new Date().toISOString() });
      }
      if (req.method === 'POST' && sub === 'end') {
        m.ended = true;
        if (m.status === 'scheduled') m.calledOff = true;
        m.status = 'ready';
        return reply(202);
      }
      if (req.method === 'GET' && files[sub] && (m.status === 'ready' || (sub === 'files/t1.wav' && m.asked.length > 0))) {
        m.fetched.push(sub);
        res.writeHead(200, { 'Content-Type': 'audio/wav', 'Content-Length': String(files[sub].length) });
        res.end(files[sub]);
        return;
      }
      reply(404, { error: 'not found' });
    });
  });
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(MEET_PORT, MEET_HOST, () => resolve({ server, meetings }));
  });
}

/** A WAV file of n samples whose bytes differ by seed. */
function wav(n: number, seed: number): Buffer {
  const b = Buffer.alloc(44 + n * 2);
  b.write('RIFF', 0);
  b.writeUInt32LE(36 + n * 2, 4);
  b.write('WAVEfmt ', 8);
  b.writeUInt32LE(16, 16);
  b.writeUInt16LE(1, 20);
  b.writeUInt16LE(1, 22);
  b.writeUInt32LE(16_000, 24);
  b.writeUInt32LE(32_000, 28);
  b.writeUInt16LE(2, 32);
  b.writeUInt16LE(16, 34);
  b.write('data', 36);
  b.writeUInt32LE(n * 2, 40);
  for (let i = 44; i < b.length; i++) b[i] = (i * seed) & 0xff;
  return b;
}
