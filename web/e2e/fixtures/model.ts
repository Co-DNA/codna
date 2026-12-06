import { createServer, type Server, type ServerResponse } from 'node:http';

/** A model provider for the browser tests: Anthropic's Messages API as the
 *  chat calls it (internal/model/converse.go), streamed. It has no mind of
 *  its own: each call is answered with the next reply the spec scripted, so
 *  a test says exactly what the chat reads, proposes and writes.
 *
 *  CoDNA asks it only when started with
 *  CODNA_MODEL_URLS=anthropic=http://127.0.0.1:<port>, which is honoured in
 *  development alone. The run is given the same setting, so the specs know
 *  the server under test asks the fake and not a provider that costs money;
 *  without it they skip whatever would send a message. */

/** The model the specs chat with: a name of the fake's own, so nothing a
 *  spec sets for it touches a model people use. */
export const MODEL = 'anthropic/claude-e2e';

/** Its price, in dollars per million tokens: CoDNA asks no model it cannot
 *  price, and at this one a call counts as no money, so the month's
 *  spending, which other specs read to the cent, is as the chat found it. */
export const PRICE = { in: 0.000001, out: 0.000001 };

/** Where the server under test asks Anthropic's models, when that is a fake
 *  on this machine: its port, from CODNA_MODEL_URLS as the run was given it. */
export function modelPort(): number | null {
  const m = /(?:^|,)\s*anthropic=http:\/\/(?:127\.0\.0\.1|localhost):(\d+)/.exec(process.env.CODNA_MODEL_URLS ?? '');
  return m ? Number(m[1]) : null;
}

/** 0.0.0.0 when the browser runs in a container and CoDNA outside it. */
const MODEL_HOST = process.env.CODNA_E2E_MODEL_HOST ?? '127.0.0.1';

export interface ModelReply {
  /** What it writes, streamed a few words at a time. */
  say?: string;
  /** The tools it then calls. */
  tools?: { name: string; input: Record<string, unknown> }[];
  /** What it waits for before it starts: milliseconds, or the spec's own
   *  word (a promise), so a test can look at the chat while it works without
   *  racing a clock. */
  after?: number | Promise<unknown>;
}

export interface ModelCall {
  model: string;
  /** What the person wrote last, as the chat passed it on. */
  said: string;
  /** What the tools it called last answered. */
  results: { text: string; error: boolean }[];
}

export interface FakeModel {
  server: Server;
  /** Every call the chat made, in order. */
  calls: ModelCall[];
  /** What the next calls are answered with, in order, replacing what was left. */
  script(...replies: ModelReply[]): void;
  close(): Promise<void>;
}

const wait = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

async function stream(res: ServerResponse, reply: ModelReply, n: number) {
  const send = (event: Record<string, unknown>) => res.write(`event: ${event.type}\ndata: ${JSON.stringify(event)}\n\n`);
  await (typeof reply.after === 'number' ? wait(reply.after) : reply.after);
  res.writeHead(200, { 'Content-Type': 'text/event-stream' });
  send({ type: 'message_start', message: { usage: { input_tokens: 2000, output_tokens: 1 } } });
  let index = 0;
  if (reply.say) {
    send({ type: 'content_block_start', index, content_block: { type: 'text', text: '' } });
    for (const piece of reply.say.match(/[\s\S]{1,24}/g) ?? []) {
      send({ type: 'content_block_delta', index, delta: { type: 'text_delta', text: piece } });
      await wait(8);
    }
    send({ type: 'content_block_stop', index });
    index++;
  }
  for (const [i, tool] of (reply.tools ?? []).entries()) {
    send({ type: 'content_block_start', index, content_block: { type: 'tool_use', id: `toolu_e2e_${n}_${i}`, name: tool.name, input: {} } });
    send({ type: 'content_block_delta', index, delta: { type: 'input_json_delta', partial_json: JSON.stringify(tool.input) } });
    send({ type: 'content_block_stop', index });
    index++;
  }
  send({ type: 'message_delta', delta: { stop_reason: reply.tools?.length ? 'tool_use' : 'end_turn' }, usage: { output_tokens: 60 } });
  send({ type: 'message_stop' });
  res.end();
}

export function startModel(port: number): Promise<FakeModel> {
  const calls: ModelCall[] = [];
  let replies: ModelReply[] = [];
  const server = createServer((req, res) => {
    const chunks: Buffer[] = [];
    req.on('data', (chunk: Buffer) => chunks.push(chunk));
    req.on('end', () => {
      if (req.method !== 'POST' || !req.url?.startsWith('/v1/messages')) {
        res.writeHead(404, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ error: { message: 'not found' } }));
        return;
      }
      type Block = { type: string; text?: string; content?: string; is_error?: boolean };
      const body = JSON.parse(Buffer.concat(chunks).toString('utf8')) as { model: string; messages: { role: string; content: Block[] }[] };
      const mine = body.messages.filter((m) => m.role === 'user');
      const last = mine[mine.length - 1]?.content ?? [];
      const wrote = [...mine].reverse().find((m) => m.content.some((b) => b.type === 'text'));
      calls.push({
        model: body.model,
        said: (wrote?.content ?? []).filter((b) => b.type === 'text').map((b) => b.text ?? '').join('\n'),
        results: last.filter((b) => b.type === 'tool_result').map((b) => ({ text: String(b.content ?? ''), error: Boolean(b.is_error) })),
      });
      const reply = replies.shift() ?? { say: 'The test scripted nothing more for the model to say.' };
      void stream(res, reply, calls.length);
    });
  });
  return new Promise((resolve, reject) => {
    server.once('error', reject);
    server.listen(port, MODEL_HOST, () =>
      resolve({
        server,
        calls,
        script: (...next) => { replies = next; },
        close: () => new Promise((done) => { server.closeAllConnections(); server.close(() => done()); }),
      }),
    );
  });
}
