import { describe, expect, it, vi } from 'vitest';
import { chat, doWaitingFromChat, groupOf, standing, suggestions } from './chat.svelte';
import type { ChatState } from './types';

const page = { id: 'd1', title: 'Leave policy', address: 'wiki:hr/leave-policy', space: 'wiki' };

describe('where the person is', () => {
  it('goes with the next message until they take it off, and comes back on a new page', () => {
    chat.setHere({ document: page });
    expect(chat.context.document?.title).toBe('Leave policy');
    chat.detached = true;
    expect(chat.context).toEqual({});
    // The same page read again keeps their choice; another page does not.
    chat.setHere({ document: { ...page, title: 'Leave policy (v2)' } });
    expect(chat.context).toEqual({});
    chat.setHere({ document: { ...page, id: 'd2', title: 'Sick leave' } });
    expect(chat.context.document?.title).toBe('Sick leave');
  });

  it('opens the panel on a selected passage, which survives the page being read again', () => {
    chat.hide();
    chat.setHere({ document: page });
    chat.askAbout('Unused days carry over until 31 March');
    expect(chat.open).toBe(true);
    expect(chat.context.selection).toBe('Unused days carry over until 31 March');
    chat.setHere({ document: page });
    expect(chat.context.selection).toBe('Unused days carry over until 31 March');
    chat.clearSelection();
    expect(chat.context.selection).toBeUndefined();
    chat.hide();
  });
});

describe('suggestions', () => {
  it('fit where the person is', () => {
    expect(suggestions({ document: page })[0]).toBe('Summarise this page');
    expect(suggestions({ document: { ...page, space: 'raw', source: 'meeting' } })[0]).toBe('Summarise this meeting');
    expect(suggestions({ document: { ...page, space: 'raw' } })[1]).toBe('What should go into the wiki from this?');
    expect(suggestions({ selection: 'x' })[0]).toBe('Explain this');
    expect(suggestions({ folder: 'wiki:hr' })[0]).toBe('What is in this folder?');
    expect(suggestions({})[0]).toBe('What changed this week?');
  });
});

describe('what a message points to', () => {
  it('takes a page once, at most ten in all, and can take one off', () => {
    chat.attachments = [];
    chat.attachPage({ id: 'p1', title: 'Leave policy', address: 'wiki:hr/leave-policy' });
    chat.attachPage({ id: 'p1', title: 'Leave policy', address: 'wiki:hr/leave-policy' });
    expect(chat.attachments.map((a) => a.title)).toEqual(['Leave policy']);
    expect(chat.attachments[0].added).toBe(false);
    for (let i = 2; i <= 12; i++) chat.attachPage({ id: `p${i}`, title: `Page ${i}`, address: `wiki:p${i}` });
    expect(chat.attachments).toHaveLength(10);
    chat.removeAttachment('page:p1');
    expect(chat.attachments.some((a) => a.documentId === 'p1')).toBe(false);
    chat.attachments = [];
  });

  it('holds the message back while a file is still going up', () => {
    chat.state = { conversation: null, closed: [], models: ['gemini/gemini-3.8-flash'], model: 'gemini/gemini-3.8-flash',
      budget: { cents: 500, own: false, spent_micros: 0, month: '' }, refusal: '', busy: false };
    chat.attachments = [{ key: 'f', title: 'report.pdf', added: true, status: 'uploading', progress: 0.4 }];
    expect(chat.canSend).toBe(false);
    chat.attachments = [{ key: 'f', title: 'report.pdf', added: true, status: 'ready', documentId: 'd9', address: 'raw:report' }];
    expect(chat.canSend).toBe(true);
    chat.attachments = [];
    chat.state = null;
  });
});

describe('asking from outside the chat', () => {
  const state: ChatState = { conversation: null, closed: [], models: ['gemini/gemini-3.8-flash'], model: 'gemini/gemini-3.8-flash',
    budget: { cents: 500, own: false, spent_micros: 0, month: '' }, refusal: '', busy: false };

  it('is offered only where this person can chat now', () => {
    chat.state = null;
    expect(chat.usable).toBe(false);
    chat.state = { ...state, refusal: 'No chat budget is set yet. Management sets one.' };
    expect(chat.usable).toBe(false);
    chat.state = state;
    expect(chat.usable).toBe(true);
    chat.state = null;
  });

  it('keeps the words for the message box when no message can go', () => {
    chat.state = state;
    chat.items = [{ role: 'assistant', text: 'I can change that.', at: '', tools: [
      { id: 'e1', name: 'edit_document', sentence: 'Edit wiki:hr/leave', state: 'waiting', asks: true },
    ] }];
    expect(chat.canSend).toBe(false);
    const before = chat.items.length;
    chat.ask('  What changed this week?  ');
    expect(chat.offered).toBe('What changed this week?');
    expect(chat.items).toHaveLength(before);
    chat.offered = null;
    chat.items = [];
    chat.state = null;
  });
});

describe('the key that does the waiting change', () => {
  it('does nothing from outside the chat, or with nothing waiting', () => {
    chat.items = [{ role: 'assistant', text: '', at: '', tools: [
      { id: 'e1', name: 'edit_document', sentence: 'Edit wiki:hr/leave', state: 'waiting', asks: true },
    ] }];
    const outside = document.createElement('button');
    document.body.append(outside);
    outside.focus();
    expect(doWaitingFromChat()).toBe(false);

    // Inside the chat, but in a dialog opened from it: not the chat's key.
    const zone = document.createElement('div');
    zone.setAttribute('data-chat', '');
    const dialog = document.createElement('dialog');
    const field = document.createElement('input');
    dialog.append(field);
    const inside = document.createElement('button');
    zone.append(dialog, inside);
    dialog.setAttribute('open', '');
    document.body.append(zone);
    field.focus();
    expect(document.activeElement).toBe(field);
    expect(doWaitingFromChat()).toBe(false);

    // Inside the chat with nothing waiting: the key goes on.
    chat.items = [];
    inside.focus();
    expect(document.activeElement).toBe(inside);
    expect(doWaitingFromChat()).toBe(false);
    expect(chat.doWaiting()).toBe(false);
    outside.remove();
    zone.remove();
  });
});

describe('several conversations', () => {
  it('says where each open one stands, and nothing when it is simply open', () => {
    expect(standing({ state: 'idle' })).toBeNull();
    expect(standing({ state: 'working' })).toEqual({ word: 'Answering', tone: 'working' });
    expect(standing({ state: 'waiting' })?.word).toBe('Waiting on you');
    expect(standing({ state: 'failed', unseen: true })?.word).toBe('Failed, new');
    expect(standing({ state: 'stopped' })?.tone).toBe('stopped');
    // Sub-sessions (adr/0070, phase 3): one done, one waiting on its own.
    expect(standing({ state: 'done' })).toEqual({ word: 'Done', tone: 'done' });
    expect(standing({ state: 'waiting_sessions' })?.word).toBe('Waiting on sub-sessions');
  });

  it('shows a new conversation, empty, without closing the one before', () => {
    chat.items = [{ role: 'user', text: 'Before', at: '2026-12-14T10:00:00Z' }];
    chat.newConversation();
    expect(chat.fresh).toBe(true);
    expect(chat.current).toBeNull();
    expect(chat.items).toEqual([]);
  });
});

describe('Activity', () => {
  it('sorts every conversation and sub-session by what it needs', () => {
    const at = '2026-12-14T10:00:00Z';
    chat.state = {
      conversation: null, closed: [], models: ['m'], model: 'm', busy: false,
      budget: { cents: 500, spent_micros: 0 }, refusal: '', agents: [],
      open: [
        { id: 'c1', title: 'Pricing', state: 'waiting', created_at: at, updated_at: at,
          asking: [{ id: 't1', tool: 'create_document', sentence: 'Create the page Notes' }],
          subs: [
            { id: 's1', name: 'check-a', title: 'Check A', mode: 'read', state: 'done', unseen: true, created_at: at, updated_at: at },
            { id: 's2', name: 'check-b', title: 'Check B', mode: 'write', state: 'working', created_at: at, updated_at: at },
          ] },
        { id: 'c2', title: 'Leave', state: 'idle', created_at: '2026-12-14T11:00:00Z', updated_at: at },
        { id: 'c3', title: 'Old', state: 'failed', state_reason: 'The model failed', created_at: at, updated_at: at },
      ],
    } as unknown as ChatState;
    const act = chat.activity;
    expect(act.waiting.map((r) => r.id)).toEqual(['c1']);
    expect(act.waiting[0].asking[0].sentence).toBe('Create the page Notes');
    expect(act.working.map((r) => r.name)).toEqual(['check-b']);
    expect(act.done.map((r) => r.parent)).toEqual(['Pricing']);
    expect(act.failed.map((r) => r.reason)).toEqual(['The model failed']);
    expect(act.rest.map((r) => r.id)).toEqual(['c2']);
    expect(chat.waitingCount).toBe(1);
  });

  it('keeps what was seen out of the groups that ask for a look', () => {
    expect(groupOf({ state: 'done', unseen: false })).toBe('rest');
    expect(groupOf({ state: 'stopped', unseen: true })).toBe('failed');
    expect(groupOf({ state: 'waiting_sessions' })).toBe('working');
  });

  it('takes commands from the message box, and leaves other text a message', () => {
    expect(chat.command('/sessions')).toBe(true);
    expect(chat.activityOpen).toBe(true);
    chat.activityOpen = false;
    expect(chat.command('/etc/hosts is odd')).toBe(false);
    // A sub-session belongs to a conversation: in a new one, it says so.
    chat.state = { ...chat.state!, open: [] };
    chat.fresh = true;
    expect(chat.command('/spawn check page A')).toBe(true);
    expect(chat.notice?.text).toContain('send a message first');
  });
});

describe('notifications', () => {
  it('tell when a conversation needs the person or finished, once, and not when nothing moved', () => {
    const shown: { title: string; body?: string }[] = [];
    class Fake {
      onclick: (() => void) | null = null;
      constructor(title: string, o?: { body?: string }) { shown.push({ title, body: o?.body }); }
      close() {}
    }
    vi.stubGlobal('Notification', Fake);
    chat.notifications = 'granted';
    const at = '2026-12-14T10:00:00Z';
    const one = (state: string, subState: string) => ({
      conversation: null, closed: [], models: ['m'], model: 'm', busy: false, budget: { cents: 500, spent_micros: 0 }, refusal: '', agents: [],
      open: [{ id: 'n1', title: 'Notes', state, created_at: at, updated_at: at,
        subs: [{ id: 'n2', name: 'look-c', title: 'Look over C', mode: 'read', state: subState, created_at: at, updated_at: at }] }],
    }) as unknown as ChatState;
    const set = (s: ChatState) => (chat as unknown as { setState(s: ChatState): void }).setState(s);
    set(one('working', 'working'));
    expect(shown).toEqual([]);
    set(one('waiting', 'done'));
    expect(shown).toEqual([{ title: 'Notes', body: 'Waits for your yes' }, { title: 'Look over C', body: 'Finished, and reported' }]);
    set(one('waiting', 'done'));
    expect(shown).toHaveLength(2);
    set(one('working', 'done'));
    set(one('idle', 'done'));
    expect(shown[2]).toEqual({ title: 'Notes', body: 'Answered' });
    chat.notifications = 'default';
    vi.unstubAllGlobals();
  });
});
