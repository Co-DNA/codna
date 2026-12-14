import { readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { describe, expect, it } from 'vitest';

/** The strand means one thing: an AI read or wrote this (and CoDNA's own name
 *  and mark). It is never a button, a link, focus or a status. So only these
 *  files may draw in it; one that wants to says why, here. */
const ALLOWED = new Set([
  'app.css', // the tokens, and the DNA of the wordmark
  'lib/Mark.svelte', // the mark
  'lib/ViewAsBanner.svelte', // viewing as an agent
  'lib/EditSuggestionCard.svelte', // an agent's suggested edit
  'lib/ShareDialog.svelte', // the AI tools that can read a page
  'lib/HistoryPanel.svelte', // the versions an AI wrote
  'lib/StrandCard.svelte', // what AI wrote, in the page's header
  'lib/StrandBands.svelte', // where it stands, tinted
  'lib/AiAvatar.svelte', // the AI dot
  'lib/AiPill.svelte',
  'lib/Helix.svelte',
  'routes/inbox/+page.svelte', // what an AI did, waiting for an answer
  'routes/chat/+page.svelte', // what the chat wrote, and the tools it read with
  'lib/ChatThread.svelte', // the same, in the panel and on the Chat page
  'lib/ChatPanel.svelte', // the chat beside the page
  'lib/ChatSubs.svelte', // a conversation's sub-sessions at work, as its tabs
  'lib/Palette.svelte', // the row that asks the chat what was typed
  'routes/+layout.svelte', // the Ask button that opens it
  'routes/d/[...address]/+page.svelte', // Ask about this, on a selection
]);

function files(dir: string): string[] {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const path = join(dir, e.name);
    if (e.isDirectory()) return files(path);
    return /\.(svelte|ts|css)$/.test(e.name) && !e.name.endsWith('.test.ts') ? [path] : [];
  });
}

describe('the strand', () => {
  it('is drawn only where an AI read or wrote something, or as the mark', () => {
    const src = join(__dirname, '..');
    const outside = files(src)
      .map((f) => relative(src, f))
      .filter((f) => !ALLOWED.has(f) && /var\(--(strand|on-strand)/.test(readFileSync(join(src, f), 'utf8')));
    expect(outside).toEqual([]);
  });
});
