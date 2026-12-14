// One chat, shown in two places (docs/adr/0050): the Chat page and the
// panel beside every other page. Both read and write this, so the
// conversation is the same in either, and an answer goes on being written
// while the person moves from page to page.
//
// The answer runs on the server (docs/adr/0070): a window that closes, or
// loses the network, stops only following it. Coming back, the chat reads
// the conversation up to where the answer began and follows it from its
// first event; Stop asks the server to stop it.
//
// A person keeps several open conversations (docs/adr/0070, phase 2). The
// chat shows one at a time, the latest unless they chose another; moving to
// another stops only following the one shown, whose answer goes on.

import { api } from './api';
import { waitingTools, withTool } from './chat';
import { live } from './live';
import { cutShortWords, isRecording, uploadRecording, waitForPage } from './recordings';
import { tree } from './tree.svelte';
import {
  ApiError, type ChatAgent, type ChatContext, type ChatConversation, type ChatEvent, type ChatItem, type ChatOpenOne, type ChatState,
  type ChatSub, type ChatTool,
} from './types';

const PANEL_KEY = 'codna.chat.panel';

/** What the person is looking at: the page, a passage they selected, or a
 *  folder. Pages set it while they are shown. */
export interface Here {
  document?: { id: string; title: string; address: string; space: string; source?: string };
  folder?: string;
  selection?: string;
}

/** Something the next message points to: a file being filed into Raw, one
 *  filed, pasted text filed, or a page picked with @. */
export interface Attachment {
  key: string;
  title: string;
  address?: string;
  documentId?: string;
  /** Added to Raw from the chat, rather than a page that was already there. */
  added: boolean;
  status: 'uploading' | 'transcribing' | 'ready' | 'failed';
  /** For an upload under way, how much has gone, from 0 to 1. */
  progress?: number;
  error?: string;
  /** Filed, but with something its sender should know: a recording cut short. */
  warning?: string;
}

/** Where an answer can be put: the page being edited, and how. */
export interface Inserter {
  title: string;
  insert: (markdown: string) => void;
}

/** Which answer an item is, for what was done with it. */
export const answerKey = (item: ChatItem, i: number) => `${item.at}#${i}`;

/** How many pages one message may point to, as the server keeps. */
export const MAX_ATTACHMENTS = 10;

class ChatStore {
  state = $state<ChatState | null>(null);
  /** The conversation shown, in full; null for a new one not yet sent. */
  shown = $state<ChatConversation | null>(null);
  items = $state<ChatItem[]>([]);
  /** A new conversation is shown: the next message opens it. */
  fresh = $state(false);
  model = $state('');
  streaming = $state(false);
  notice = $state<{ kind: 'stopped' | 'failed'; text: string } | null>(null);
  error = $state<string | null>(null);
  loaded = $state(false);

  /** The panel beside the page: open or not, remembered on this device. */
  open = $state(false);
  /** Bumped to ask the composer to take the focus. */
  focusTick = $state(0);

  /** Where the person is, as pages set it. */
  here = $state<Here>({});
  /** The person took the context off the next message. */
  detached = $state(false);

  /** What the next message points to, besides where the person is. */
  attachments = $state<Attachment[]>([]);

  /** The editor open on a page, while there is one: an answer can go in
   *  where its cursor is. The page sets it while its editor is open. */
  inserter = $state.raw<Inserter | null>(null);
  /** Answers kept as pages, by answerKey, while the app is open. */
  saved = $state<Record<string, { address: string; title: string }>>({});

  /** When the work under way began, for the trace's "Working" line; null
   *  once the chat has begun to answer, or is not running. */
  since = $state<number | null>(null);
  /** How long the chat worked on each of the person's messages before it
   *  answered, in milliseconds, by where the message is in the conversation.
   *  Measured here, so known only for what was asked while the app is open. */
  worked = $state<Record<number, number>>({});
  /** The calls that waited for the person, by id: once done they read like
   *  any other call, and the thread still shows them as changes. */
  asked = $state<Record<string, true>>({});
  /** Words asked from elsewhere (Home's box, the palette) while no message
   *  could go: the chat's message box takes them, so nothing typed is lost. */
  offered = $state<string | null>(null);
  /** A message sent but not yet taken by the server: refused (three
   *  answering already, say), it goes back into the message box. */
  private unsent: string | null = null;

  private recordingsTaken: boolean | null = null;
  /** The conversation shown: chosen, or the latest open one. */
  private conversation: string | null = null;
  /** The conversation the person chose to see, rather than the latest. */
  private chosen: string | null = null;

  private controller: AbortController | null = null;
  private loading: Promise<void> | null = null;
  /** The last event of the answer under way that this window has. */
  private seq = 0;
  /** When this window last took up an answer it was not following, so a
   *  stream that keeps ending is not asked for again at once. */
  private resumedAt = 0;

  constructor() {
    try {
      this.open = typeof localStorage !== 'undefined' && localStorage.getItem(PANEL_KEY) === 'open';
    } catch {
      this.open = false;
    }
  }

  get waiting(): ChatTool[] {
    return waitingTools(this.items);
  }

  /** The person's open conversations, the newest first: in the order they
   *  were opened, so one that answers does not move. */
  get conversations(): ChatOpenOne[] {
    return [...(this.state?.open ?? [])].sort((a, b) => b.created_at.localeCompare(a.created_at));
  }

  /** The conversation the one shown belongs to: itself, or for a
   *  sub-session the one that started it (adr/0070). */
  get family(): ChatOpenOne | null {
    const id = this.shown?.parent ?? this.current;
    return this.state?.open?.find((o) => o.id === id) ?? null;
  }

  /** The id of the conversation shown; null for a new one. */
  get current(): string | null {
    return this.fresh ? null : this.conversation;
  }

  /** Whether this person can chat now: the chat is set up for them, with a
   *  model and something left of their month. Home and the palette offer the
   *  chat only then. */
  get usable(): boolean {
    return Boolean(this.state && !this.state.refusal);
  }

  /** The agents this person may ask through the chat (docs/adr/0051), for
   *  Home's "Ask an agent": none while the chat is not usable. */
  get agents(): ChatAgent[] {
    return this.state?.agents ?? [];
  }

  /** What goes with the next message, unless the person took it off. */
  get context(): Here {
    return this.detached ? {} : this.here;
  }

  /** Pages say where the person is; a new place puts the context back on. */
  setHere(here: Here) {
    const same = !!here.document && here.document.id === this.here.document?.id;
    // The same page, read again: what the person chose about it stays.
    if (same && this.here.selection) here = { ...here, selection: this.here.selection };
    this.here = here;
    if (!same) this.detached = false;
  }

  /** A passage selected on the page, asked about: the panel opens on it. */
  askAbout(selection: string) {
    this.here = { ...this.here, selection: selection.slice(0, 4000) };
    this.detached = false;
    this.show();
  }

  clearSelection() {
    if (this.here.selection) this.here = { ...this.here, selection: undefined };
  }

  show() {
    this.setOpen(true);
    this.focusTick++;
    this.seen();
  }

  hide() {
    this.setOpen(false);
  }

  toggle() {
    if (this.open) this.hide();
    else this.show();
  }

  private setOpen(v: boolean) {
    this.open = v;
    try {
      localStorage.setItem(PANEL_KEY, v ? 'open' : 'closed');
    } catch {
      // A browser that keeps nothing opens the panel closed next time.
    }
  }

  /** Reads the conversation, once at a time; a stream under way keeps its
   *  own, and only the list of conversations is read again meanwhile. */
  load(): Promise<void> {
    if (this.streaming) return this.refreshList();
    if (this.loading) return this.loading;
    this.loading = (async () => {
      try {
        const s = await api.chat();
        if (this.streaming) {
          // A message went while this was read: the stream owns the items.
          this.state = s;
          return;
        }
        let c: ChatConversation | null = s.conversation ?? null;
        const chosen = this.chosen;
        if (this.fresh) c = null;
        else if (chosen && chosen !== c?.id) {
          // The one chosen, while it is open; closed elsewhere, the latest.
          if (findOpen(s, chosen)) c = (await api.chatConversation(chosen)).conversation;
          else this.chosen = null;
        }
        this.state = s;
        this.shown = c;
        this.items = c?.items ?? [];
        // Another conversation (a new one, another chosen, here or in
        // another tab): what was measured and asked belongs to the one before.
        const id = c?.id ?? null;
        if (id !== this.conversation) {
          if (this.conversation !== null) this.forget();
          this.conversation = id;
        }
        for (const t of this.items.flatMap((i) => i.tools ?? [])) {
          if (t.asks || t.state === 'waiting' || t.state === 'declined') this.asked[t.id] = true;
        }
        if (!this.model || !s.models.includes(this.model)) this.model = s.model;
        this.error = null;
        // An answer that failed or was stopped while nobody watched says so.
        if (c?.unseen && (c.state === 'failed' || c.state === 'stopped') && !this.notice) {
          this.notice = { kind: c.state, text: c.state_reason || '' };
        }
      } catch (err) {
        this.error = err instanceof Error ? err.message : String(err);
      } finally {
        this.loaded = true;
        this.loading = null;
      }
      // An answer under way that this window is not following: take it up
      // from its start, the conversation having been read up to it.
      const c = this.shown;
      if (c?.running && !this.streaming) this.resume(c.id);
    })();
    return this.loading;
  }

  /** The list of open conversations and where each stands, read again
   *  while an answer streams into the one shown. */
  private async refreshList() {
    try {
      const s = await api.chat();
      if (this.streaming) this.state = s;
    } catch {
      // The list stays as it was; the stream's end reads it all again.
    }
  }

  private resume(id: string) {
    const wait = Math.max(0, this.resumedAt + 1000 - Date.now());
    this.resumedAt = Date.now() + wait;
    setTimeout(() => {
      if (this.streaming || this.shown?.id !== id || !this.shown.running) return;
      void this.run((signal) => api.chatFollow(id, 0, this.onEvent, signal));
    }, wait);
  }

  // The turn the chat is writing: the last item, from the chat.
  private live(): ChatItem {
    const last = this.items[this.items.length - 1];
    if (last?.role === 'assistant' && this.streaming) return last;
    return this.reply();
  }

  private reply(): ChatItem {
    this.items.push({ role: 'assistant', text: '', model: this.model, tools: [], at: new Date().toISOString() });
    return this.items[this.items.length - 1];
  }

  private onEvent = (e: ChatEvent) => {
    if (e.seq) this.seq = e.seq;
    switch (e.type) {
      case 'started':
        // The conversation the answer runs in: a new one, when this message
        // opened it. Known now, so what was measured is not forgotten.
        this.unsent = null;
        this.conversation = e.conversation;
        if (this.fresh) {
          this.fresh = false;
          this.chosen = e.conversation;
          void this.refreshList();
        }
        break;
      case 'text': {
        // What it writes after calling tools is its next reply, an item of
        // its own as the server keeps it: the thread then reads the same
        // while the answer streams as it does afterwards.
        let it = this.live();
        if (it.tools?.length) it = this.reply();
        it.text += e.text;
        // It has begun to answer: the work before it is counted.
        this.count();
        break;
      }
      case 'tool':
      case 'confirm': {
        const it = this.live();
        this.items[this.items.length - 1] = withTool(it, e.tool);
        if (e.type === 'confirm') this.asked[e.tool.id] = true;
        // A call after some text: that text was not the answer yet.
        if (this.since === null) this.since = Date.now();
        break;
      }
      case 'stopped':
      case 'failed':
        this.notice = { kind: e.type, text: e.reason };
        break;
    }
  };

  /** Adds the work since `since` to the message it is for, and stops the
   *  clock: the answer began, or the run ended. */
  private count() {
    if (this.since === null) return;
    let at = this.items.length - 1;
    while (at >= 0 && this.items[at].role !== 'user') at--;
    this.worked[at] = (this.worked[at] ?? 0) + (Date.now() - this.since);
    this.since = null;
  }

  private forget() {
    this.worked = {};
    this.asked = {};
    this.since = null;
  }

  private async run(go: (signal: AbortSignal) => Promise<void>) {
    this.notice = null;
    this.seq = 0;
    this.streaming = true;
    this.since = Date.now();
    this.controller = new AbortController();
    try {
      await go(this.controller.signal);
    } catch (err) {
      if (!(err instanceof DOMException && err.name === 'AbortError')) {
        this.notice = { kind: 'failed', text: err instanceof Error ? err.message : String(err) };
      }
    } finally {
      if (this.unsent !== null) {
        this.offered = this.unsent;
        this.unsent = null;
      }
      this.count();
      this.streaming = false;
      this.controller = null;
      // A read begun while it streamed left the items to it: read again.
      if (this.loading) await this.loading;
      await this.load();
    }
  }

  /** Whether a message can go now: not while a file is still going up. */
  get canSend(): boolean {
    return Boolean(this.state && !this.state.refusal && !this.streaming && this.shown?.state !== 'working' && this.waiting.length === 0 &&
      !this.attachments.some((a) => a.status === 'uploading'));
  }

  private setAttachment(key: string, change: Partial<Attachment>) {
    const at = this.attachments.findIndex((a) => a.key === key);
    if (at >= 0) this.attachments[at] = { ...this.attachments[at], ...change };
  }

  removeAttachment(key: string) {
    this.attachments = this.attachments.filter((a) => a.key !== key);
  }

  /** Files dropped or picked in the chat go into Raw, as Add source material
   *  files them: a recording in pieces, to be transcribed; anything else
   *  converted to a page. Each becomes something the next message points to. */
  async attachFiles(files: File[]) {
    if (this.recordingsTaken === null) {
      try {
        this.recordingsTaken = (await api.transcription()).recordings;
      } catch {
        this.recordingsTaken = true;
      }
    }
    const room = MAX_ATTACHMENTS - this.attachments.length;
    for (const file of files.slice(0, Math.max(room, 0))) {
      const key = `${file.name}:${file.size}:${Date.now()}:${Math.random()}`;
      this.attachments.push({ key, title: file.name, added: true, status: 'uploading', progress: 0 });
      void this.fileOne(key, file);
    }
  }

  private async fileOne(key: string, file: File) {
    try {
      if (this.recordingsTaken && isRecording(file)) {
        const rec = await uploadRecording(file, (sent, total) => this.setAttachment(key, { progress: total ? sent / total : 0 }));
        const page = await waitForPage(rec.id);
        this.setAttachment(key, {
          status: page.status === 'done' ? 'ready' : 'transcribing', documentId: page.document_id ?? undefined,
          address: page.address ?? undefined, title: page.title || file.name, progress: undefined,
          warning: cutShortWords(page) ?? undefined,
        });
      } else {
        const { ingested, failed } = await api.upload([file]);
        const got = ingested[0];
        if (!got) throw new ApiError(400, 'failed', failed[0]?.error ?? 'It could not be filed.');
        this.setAttachment(key, { status: 'ready', documentId: got.document_id, address: got.address, title: got.title, progress: undefined });
      }
      tree.invalidate('raw');
    } catch (err) {
      this.setAttachment(key, { status: 'failed', progress: undefined, error: err instanceof Error ? err.message : String(err) });
    }
  }

  /** Text pasted as source material: filed into Raw as it is. */
  async attachText(title: string, content: string, source?: string) {
    const result = await api.ingestText({ title, content, source: source || undefined });
    tree.invalidate('raw');
    this.attachments.push({ key: `text:${result.document_id}`, title: result.title, address: result.address,
      documentId: result.document_id, added: true, status: 'ready' });
  }

  /** A page picked with @. */
  attachPage(page: { id: string; title: string; address: string }) {
    if (this.attachments.some((a) => a.documentId === page.id) || this.attachments.length >= MAX_ATTACHMENTS) return;
    this.attachments.push({ key: `page:${page.id}`, title: page.title, address: page.address, documentId: page.id, added: false, status: 'ready' });
  }

  send(text: string) {
    text = text.trim();
    if (!text || !this.canSend) return;
    const c = this.context;
    const given = this.attachments.filter((a) => a.documentId && a.status !== 'failed');
    const pages = given.map((a) => ({ document: a.documentId!, added: a.added }));
    const any = Boolean(c.document || c.folder || c.selection || pages.length);
    const context: ChatContext | undefined = any
      ? { document: c.document?.id, folder: c.document ? undefined : c.folder, selection: c.selection, ...(pages.length ? { pages } : {}) }
      : undefined;
    this.items.push({
      role: 'user', text, at: new Date().toISOString(),
      context: any
        ? {
          document_id: c.document?.id, title: c.document?.title, address: c.document?.address, folder: c.folder, selection: c.selection,
          pages: given.map((a) => ({ document_id: a.documentId!, title: a.title, address: a.address, added: a.added })),
        }
        : undefined,
    });
    // A selection, and what was attached, go with the one message.
    this.clearSelection();
    this.attachments = this.attachments.filter((a) => a.status === 'failed');
    this.seen();
    const to = this.fresh ? { new: true } : this.conversation ? { conversation: this.conversation } : {};
    this.unsent = text;
    void this.run((signal) => api.chatSend(text, this.model, context, this.onEvent, signal, to));
  }

  /** Words asked from outside the chat: Home's box, the palette. Sent now
   *  when a message can go; otherwise handed to the chat's message box. */
  ask(text: string) {
    text = text.trim();
    if (!text) return;
    if (this.canSend) this.send(text);
    else this.offered = text;
    this.focusTick++;
  }

  decide(tool: ChatTool, yes: boolean) {
    if (this.streaming) return;
    const id = this.conversation ?? undefined;
    void this.run((signal) => api.chatDecide([{ id: tool.id, do: yes }], this.onEvent, signal, id));
  }

  /** Says yes to the change that waits, the first when there are several:
   *  what ⌘↵ does from inside the chat. False when nothing could be done. */
  doWaiting(): boolean {
    const first = this.waiting[0];
    if (!first || this.streaming) return false;
    this.decide(first, true);
    return true;
  }

  /** Stops the answer on the server; the stream it is followed by ends with
   *  `stopped`. Before the server has said which conversation it runs in,
   *  or when it cannot be reached, the following is given up instead. */
  stop() {
    const id = this.conversation;
    if (!id) {
      this.controller?.abort();
      return;
    }
    api.chatStop(id).catch(() => this.controller?.abort());
  }

  /** The person has seen how the last answer ended. */
  private seen() {
    const c = this.shown;
    if (c?.unseen) {
      c.unseen = false;
      const listed = this.state ? findOpen(this.state, c.id) : undefined;
      if (listed) listed.unseen = false;
      api.chatSeen(c.id).catch(() => {});
    }
  }

  /** Shows one of the person's open conversations. One being followed is
   *  let go: its answer goes on, and is followed again on coming back. */
  choose(id: string) {
    if (id === this.current) return;
    this.chosen = id;
    this.leave();
  }

  /** Shows a new conversation; the next message opens it. The one before
   *  stays open, its answer going on. */
  newConversation() {
    if (this.fresh && !this.streaming) {
      this.focusTick++;
      return;
    }
    this.fresh = true;
    this.chosen = null;
    this.leave();
    this.focusTick++;
  }

  private leave() {
    this.notice = null;
    this.unsent = null;
    if (this.streaming) {
      // The run ends, and reads the chat again for what is chosen now.
      this.controller?.abort();
      return;
    }
    if (this.fresh) {
      this.forget();
      this.conversation = null;
      this.shown = null;
      this.items = [];
    }
    void this.load().then(() => this.seen());
  }

  /** Closes one of the person's open conversations: it joins the closed
   *  ones, to read. Shown, the latest open one is shown in its place. */
  async close(id: string) {
    try {
      await api.chatClose(id);
      if (id === this.conversation) {
        this.chosen = null;
        this.notice = null;
      }
      if (!this.streaming) await this.load();
    } catch (err) {
      this.notice = { kind: 'failed', text: err instanceof Error ? err.message : String(err) };
    }
  }

  /** Marks an answer wrong, with what the person said, or takes it away
   *  (docs/adr/0052): the nightly run learns from it. */
  async markWrong(item: ChatItem, wrong: boolean, note = '') {
    if (!item.id) return;
    await api.chatWrong(item.id, wrong, note);
    item.wrong = wrong ? { note: note || undefined, at: new Date().toISOString() } : undefined;
  }

  /** The person's memory: on or off, last night undone, its note put away. */
  async memory(change: () => Promise<import('./types').ChatMemory>) {
    const m = await change();
    if (this.state) this.state = { ...this.state, memory: m };
  }

  /** Start over: a new conversation, the one before kept open. */
  startOver() {
    this.newConversation();
  }
}

export const chat = new ChatStore();

// An answer that started, ended or came to wait on the person elsewhere (in
// another tab, the desktop app, another conversation) is read again here.
if (typeof window !== 'undefined') {
  live.chat(() => {
    // While one streams, only the list is read again: where the others are.
    if (chat.loaded) void chat.load();
  });
}

/** One of the person's open conversations or sub-sessions, by id. */
function findOpen(s: ChatState, id: string): ChatOpenOne | ChatSub | undefined {
  for (const o of s.open ?? []) {
    if (o.id === id) return o;
    const sub = o.subs?.find((x) => x.id === id);
    if (sub) return sub;
  }
  return undefined;
}

/** Where an open conversation stands, in a word, for the lists: nothing
 *  while it is simply open. */
export function standing(c: { state?: string; unseen?: boolean }): { word: string; tone: 'working' | 'waiting' | 'failed' | 'stopped' | 'done' } | null {
  switch (c.state) {
    case 'working': return { word: 'Answering', tone: 'working' };
    case 'waiting_sessions': return { word: 'Waiting on sub-sessions', tone: 'working' };
    case 'done': return { word: 'Done', tone: 'done' };
    case 'waiting': return { word: 'Waiting on you', tone: 'waiting' };
    case 'failed': return { word: c.unseen ? 'Failed, new' : 'Failed', tone: 'failed' };
    case 'stopped': return { word: 'Stopped', tone: 'stopped' };
    default: return null;
  }
}

/** ⌘↵ (Ctrl+Enter) says yes to the change that waits, from anywhere in the
 *  chat and nowhere else: focus must be inside an element marked data-chat,
 *  the panel or the Chat page, and not in a dialog opened from it. Written
 *  for the shortcut registry: false means the key was not the chat's, and
 *  goes on to whatever else would take it. */
export function doWaitingFromChat(): boolean {
  const at = document.activeElement;
  if (!(at instanceof HTMLElement) || !at.closest('[data-chat]') || at.closest('dialog')) return false;
  return chat.doWaiting();
}

/** Ready-made questions for where the person is: a page of the wiki or
 *  output, source material in raw (a meeting's transcript most of all), a
 *  folder, or nowhere in particular. */
export function suggestions(here: Here): string[] {
  if (here.selection) return ['Explain this', 'Is this still right?', 'Rewrite this more simply'];
  const d = here.document;
  if (d) {
    if (d.space === 'raw' && (d.source === 'meeting' || d.source === 'transcription' || d.source === 'recording')) {
      return ['Summarise this meeting', 'List the decisions and who does what', 'Write it up as meeting notes'];
    }
    if (d.space === 'raw') return ['Summarise this', 'What should go into the wiki from this?', 'Which wiki pages does this touch?'];
    return ['Summarise this page', 'What might be out of date here?', 'Which pages relate to this one?'];
  }
  if (here.folder) return ['What is in this folder?', 'What changed here lately?'];
  return ['What changed this week?', 'Find the page about…', 'What waits for me?'];
}
