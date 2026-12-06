<script lang="ts">
  import { tick } from 'svelte';
  import { formatAddress, normalizePath, slugify, type Address } from '$lib/address';
  import { api } from '$lib/api';
  import { answerAsPage, answerTitle, type Turn } from '$lib/chat';
  import Field from '$lib/Field.svelte';
  import FolderPicker from '$lib/FolderPicker.svelte';
  import { SPACE_INFO } from '$lib/spaces';
  import { tree } from '$lib/tree.svelte';
  import { ApiError, type Space } from '$lib/types';

  /** An answer from the chat kept as a page of the person's own
   *  (docs/adr/0050): private to them until they share it, its links still
   *  reaching the same pages, the pages it read listed as its sources. */
  let {
    turn,
    onclose,
    onsaved,
  }: { turn: Turn | null; onclose: () => void; onsaved: (page: { address: string; title: string }) => void } = $props();

  let el = $state<HTMLDialogElement>();
  let first = $state<HTMLInputElement>();
  let title = $state('');
  let space = $state<Space>('output');
  let folder = $state('');
  let busy = $state(false);
  let error = $state<string | null>(null);

  $effect(() => {
    if (!el) return;
    if (turn && !el.open) {
      title = answerTitle(turn);
      error = null;
      el.showModal();
      tick().then(() => first?.select());
    } else if (!turn && el.open) {
      el.close();
    }
  });

  const target = $derived<Address>({ space, path: normalizePath(folder), slug: slugify(title) });
  const invalid = $derived(!title.trim() || !target.slug);

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!turn || invalid || busy) return;
    busy = true;
    error = null;
    try {
      const { document } = await api.create({
        space, title: title.trim(), path: target.path || undefined, content: answerAsPage(turn, target),
      });
      tree.invalidate(space);
      onsaved({ address: document.address, title: document.title });
      onclose();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not keep this answer as a page.';
    } finally {
      busy = false;
    }
  }
</script>

<dialog bind:this={el} class="save" aria-labelledby="save-answer-title" onclose={() => { if (turn) onclose(); }}>
  <form onsubmit={submit}>
    <h2 id="save-answer-title">Save the answer as a page</h2>
    <Field label="Title" error={invalid && title !== '' ? 'A title is needed.' : null}>
      {#snippet children(a)}
        <input {...a} class="input" bind:this={first} bind:value={title} required autocomplete="off" />
      {/snippet}
    </Field>
    <Field label="Space">
      {#snippet children(a)}
        <select {...a} class="input" bind:value={space}>
          {#each ['output', 'wiki'] as const as s (s)}<option value={s}>{SPACE_INFO[s].label}</option>{/each}
        </select>
      {/snippet}
    </Field>
    <Field label="Folder" optional>
      {#snippet children(a)}
        <FolderPicker {space} bind:value={folder} attrs={a} placeholder="hr/reports" />
      {/snippet}
    </Field>
    <p class="small preview" aria-live="polite">Will be <code>{formatAddress(target)}</code>, only you can read it until you share it.
      {#if turn?.read.length}The pages it read are listed at the end as its sources.{/if}</p>
    {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
    <div class="actions">
      <button type="button" class="btn btn-outline" onclick={onclose}>Cancel</button>
      <button type="submit" class="btn btn-primary" disabled={busy || invalid}>{busy ? 'Saving…' : 'Save'}</button>
    </div>
  </form>
</dialog>

<style>
  .save { width: min(30rem, calc(100vw - 2 * var(--space-4))); margin-top: 10vh; padding: var(--space-5); overflow: visible; }
  form { display: flex; flex-direction: column; gap: var(--space-4); }
  h2 { font-size: var(--step-1); }
  .preview { margin: 0; overflow-wrap: anywhere; color: var(--text-muted); }
  .notice { margin: 0; }
  .actions { display: flex; justify-content: flex-end; gap: var(--space-2); }
</style>
