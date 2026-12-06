<script lang="ts">
  import { tick } from 'svelte';
  import { formatAddress, normalizePath, slugify, type Address } from '$lib/address';
  import { SPACE_INFO, SPACE_ORDER } from '$lib/spaces';
  import { api } from '$lib/api';
  import Field from '$lib/Field.svelte';
  import FolderPicker from '$lib/FolderPicker.svelte';
  import { ApiError, type Doc, type Space } from '$lib/types';

  /** Refiling a document: a new space, folder or slug, with the address it
   *  will get shown before anything is sent. */
  let {
    document: doc,
    open = $bindable(false),
    onmoved,
  }: { document: Doc; open?: boolean; onmoved: (moved: Doc) => void } = $props();

  let el = $state<HTMLDialogElement>();
  let first = $state<HTMLSelectElement>();
  // Filled from the document each time the dialog opens.
  let space = $state<Space>('wiki');
  let folder = $state('');
  let slug = $state('');
  let busy = $state(false);
  let error = $state<string | null>(null);

  $effect(() => {
    if (!el) return;
    if (open && !el.open) {
      space = doc.space;
      folder = doc.path;
      slug = doc.slug;
      error = null;
      el.showModal();
      tick().then(() => first?.focus());
    } else if (!open && el.open) {
      el.close();
    }
  });


  const target = $derived<Address>({ space, path: normalizePath(folder), slug: slugify(slug) });
  const preview = $derived(formatAddress(target));
  const unchanged = $derived(preview === doc.address);
  const invalid = $derived(!target.slug);
  const intoRaw = $derived(space === 'raw' && doc.space !== 'raw');
  const outOfRaw = $derived(space !== 'raw' && doc.space === 'raw');

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (invalid || unchanged) return;
    busy = true;
    error = null;
    try {
      const { document } = await api.move(doc.id, preview);
      open = false;
      onmoved(document);
    } catch (err) {
      // The server's words: "occupied", "unknown space", and so on.
      error = err instanceof ApiError ? err.message : 'Could not move this document.';
    } finally {
      busy = false;
    }
  }
</script>

<dialog bind:this={el} class="move" aria-labelledby="move-title" onclose={() => { if (!el?.open) open = false; }}>
  <form onsubmit={submit}>
    <h2 id="move-title">Move “{doc.title}”</h2>

    <Field label="Space">
      {#snippet children(a)}
        <select {...a} class="input" bind:this={first} bind:value={space}>
          {#each SPACE_ORDER as s (s)}<option value={s}>{SPACE_INFO[s].label}</option>{/each}
        </select>
      {/snippet}
    </Field>
    <Field label="Folder" optional>
      {#snippet children(a)}
        <FolderPicker {space} bind:value={folder} attrs={a} placeholder="engineering/adr" />
      {/snippet}
    </Field>
    <Field label="Address" hint="The last part of the address, after the folder." error={invalid ? 'An address is needed.' : null}>
      {#snippet children(a)}
        <input {...a} class="input" bind:value={slug} required autocomplete="off" />
      {/snippet}
    </Field>

    <p class="small preview" aria-live="polite">Will become <code>{preview}</code></p>
    {#if intoRaw}
      <p class="notice small">Raw is for verbatim material. Once there, this document can no longer be edited, only moved back out.</p>
    {:else if outOfRaw}
      <p class="notice small">Leaving raw makes this document editable. It stops being evidence.</p>
    {/if}
    <p class="faint small">
      {#if doc.space !== 'raw'}Its own links are rewritten to reach the same pages from the new address.{/if}
      Links to the old address keep working. Whoever wrote one is asked whether to update its text.
    </p>

    {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

    <div class="actions">
      <button type="button" class="btn btn-outline" onclick={() => (open = false)}>Cancel</button>
      <button type="submit" class="btn btn-primary" disabled={busy || invalid || unchanged}>{busy ? 'Moving…' : 'Move'}</button>
    </div>
  </form>
</dialog>

<style>
  /* Dialogs start with no padding (app.css); each sets its own. */
  /* Held at the top, as Share is: the folder list opens inside it, and a
     centred dialog would grow upwards under the pointer. */
  .move { width: min(32rem, calc(100vw - 2 * var(--space-4))); margin-top: 10vh; padding: var(--space-5); overflow: visible; }
  form { display: flex; flex-direction: column; gap: var(--space-4); }
  h2 { font-size: var(--step-1); }
  .preview { margin: 0; overflow-wrap: anywhere; }
  .notice, .faint { margin: 0; }
  .actions { display: flex; justify-content: flex-end; gap: var(--space-2); }
</style>
