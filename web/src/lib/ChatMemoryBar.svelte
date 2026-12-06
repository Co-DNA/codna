<script lang="ts">
  import Brain from '@lucide/svelte/icons/brain';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { chat } from '$lib/chat.svelte';
  import { toast } from '$lib/toast.svelte';
  import type { ChatMemory } from '$lib/types';

  // The person's chat memory (docs/adr/0052), on the Chat page: what changed
  // last night, with Undo and the offer to fix a page it found wrong; and
  // whether it is on, with the one switch.

  let { memory, part }: { memory: ChatMemory; part: 'note' | 'status' } = $props();

  let busy = $state(false);
  let turningOff = $state(false);

  async function run(change: () => Promise<ChatMemory>, done?: string) {
    busy = true;
    try {
      await chat.memory(change);
      if (done) toast.success(done);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not change it.');
    } finally {
      busy = false;
      turningOff = false;
    }
  }

  const note = $derived(memory.note);
</script>

{#if part === 'note' && note && note.lines.length + (note.fixes?.length ?? 0) > 0}
  <section class="note" aria-label="What your chat learned last night">
    <Brain />
    <div class="body">
      {#if note.undone}
        <p class="small">You undid what I learned last night.</p>
      {:else if note.lines.length}
        <p class="small"><strong>Last night I learned:</strong> {note.lines.join(' ')}</p>
      {/if}
      {#each note.fixes ?? [] as f (f.address)}
        <p class="small fix">
          <a href={docHref(f.address)}>{f.title}</a> may be out of date: {f.what}
          <button class="btn small" type="button" disabled={busy || !chat.canSend}
            onclick={() => chat.send(`Suggest a change to ${f.address} in my name, so that it says: ${f.what}`)}>Suggest a fix</button>
        </p>
      {/each}
      <div class="acts">
        {#if note.before && !note.undone}
          <button class="btn small" type="button" disabled={busy} onclick={() => run(api.chatMemoryUndo, 'Your memory is as it was before last night.')}>Undo</button>
        {/if}
        <button class="btn small" type="button" disabled={busy} onclick={() => run(api.chatMemoryDismiss)}>Dismiss</button>
      </div>
    </div>
  </section>
{:else if part === 'status'}
  <p class="status small faint">
    {#if memory.instance_off}
      Chat memory is turned off for everyone here.
    {:else if memory.on}
      Memory is on: your chat reads
      {#if memory.page?.address}<a href={docHref(memory.page.address)}>{memory.page.title}</a>{:else}your memory page{/if}
      at the start of each conversation, and learns into it each night from what you corrected and marked wrong. Your conversations
      are read again to do that; only you can read the page.
      {#if turningOff}
        <span class="choose">
          Turn it off and
          <button class="link" type="button" disabled={busy} onclick={() => run(() => api.chatMemory(false, false), 'Memory is off.')}>keep the page</button>
          or
          <button class="link" type="button" disabled={busy} onclick={() => run(() => api.chatMemory(false, true), 'Memory is off, and its page is empty.')}>empty it</button>?
          <button class="link" type="button" onclick={() => (turningOff = false)}>Cancel</button>
        </span>
      {:else}
        <button class="link" type="button" disabled={busy} onclick={() => (turningOff = true)}>Turn it off</button>
      {/if}
    {:else}
      Memory is off: your chat neither reads nor learns into your memory page.
      <button class="link" type="button" disabled={busy} onclick={() => run(() => api.chatMemory(true), 'Memory is on.')}>Turn it on</button>
    {/if}
  </p>
{/if}

<style>
  .note {
    display: flex; gap: var(--space-3); align-items: flex-start; padding: var(--space-3);
    border: 1px solid var(--border); border-radius: var(--radius-lg); background: var(--bg-raised);
  }
  .note > :global(svg) { width: 18px; height: 18px; flex: none; color: var(--text-muted); margin-top: 2px; }
  .body { display: flex; flex-direction: column; gap: var(--space-2); min-width: 0; }
  .body p { margin: 0; }
  .fix { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2); }
  .acts { display: flex; gap: var(--space-2); }
  .status { margin: 0; }
  .link { padding: 0; border: 0; background: none; color: var(--text-muted); font: inherit; text-decoration: underline; cursor: pointer; }
  .link:hover:not(:disabled) { color: var(--text); }
  .choose { display: inline-flex; flex-wrap: wrap; gap: 4px; }
</style>
