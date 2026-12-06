<script lang="ts">
  import { tick } from 'svelte';
  import { goto } from '$app/navigation';
  import { folderHref } from '$lib/address';
  import { api } from '$lib/api';
  import Field from '$lib/Field.svelte';
  import { planFolder } from '$lib/folders';
  import { newFolder } from '$lib/newFolder.svelte';
  import { folderName, placeName, spaceLabel } from '$lib/spaces';
  import { toast } from '$lib/toast.svelte';
  import { tree } from '$lib/tree.svelte';
  import { ApiError } from '$lib/types';

  /** New folder. A folder is only the pages whose address starts with it, so
   *  there is no empty one to make: making a folder makes its introduction,
   *  <folder>/index, which the folder's screen shows at its top. One field,
   *  the name; a name already there is refused beside the field, with the
   *  folder it names to open instead.
   *
   *  Rendered only while it is asked for (lib/newFolder.svelte.ts): a field
   *  labelled Name on every screen would be one too many. It opens as it
   *  mounts and tells the store when it has closed. */
  let el = $state<HTMLDialogElement>();
  let input = $state<HTMLInputElement>();
  let name = $state('');
  /** The folders already in the space, by path, once asked for. */
  let existing = $state.raw<string[]>([]);
  /** Whether Make folder was pressed on the name as it stands: an empty
   *  field is only a problem once it has been. */
  let pressed = $state(false);
  let busy = $state(false);
  let failed = $state<string | null>(null);

  const space = $derived(newFolder.space);
  const parent = $derived(newFolder.path);
  const where = $derived([spaceLabel(space), placeName(space, parent)].filter(Boolean).join(' › '));

  $effect(() => {
    if (!el || el.open) return;
    el.showModal();
    tick().then(() => input?.focus());
  });

  $effect(() => {
    const s = space;
    let stale = false;
    api
      .folders(s)
      .then((r) => {
        if (!stale) existing = r.folders.map((f) => f.path);
      })
      // An older server has no such list: the page's own address is then
      // what refuses a folder that is already there.
      .catch(() => {});
    return () => {
      stale = true;
    };
  });

  const plan = $derived(planFolder(name, parent, existing));
  /** The folder already there, or the one a slip of a letter away. */
  const there = $derived(plan.ok ? plan.meant : plan.why === 'exists' ? (plan.path ?? null) : null);
  const problem = $derived.by(() => {
    if (plan.ok) return null;
    switch (plan.why) {
      case 'empty':
        return pressed ? 'A folder needs a name. Type one, such as Finance.' : null;
      case 'exists':
        return `There is already a folder called ${folderName(space, plan.path ?? '')} here. Choose another name, or open that one.`;
      case 'deep':
        return 'Folders go twelve deep at most, and this one would be deeper. Make it in a folder higher up.';
    }
  });

  // Closing is the dialog's own, so focus goes back to what opened it; the
  // store hears of it from the close event.
  const dismiss = () => el?.close();

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    pressed = true;
    if (!plan.ok) {
      input?.focus();
      return;
    }
    if (busy) return;
    const path = plan.path;
    const title = name.trim();
    busy = true;
    failed = null;
    try {
      await api.create({
        space,
        path,
        slug: 'index',
        title,
        // One line to replace, saying what the page is for.
        content: `Say what belongs in ${title} and who looks after it. This page is the folder's introduction, shown at its top.\n`,
      });
      tree.invalidate(space);
      dismiss();
      await goto(folderHref(space, path));
      toast.success('Folder made');
    } catch (err) {
      // The server's words: the address is taken, say, by a page of someone
      // else's that this person cannot see.
      failed = err instanceof ApiError ? err.message : 'Could not make the folder. Try again.';
    } finally {
      busy = false;
    }
  }
</script>

<dialog bind:this={el} class="new-folder" aria-labelledby="new-folder-title" onclose={() => newFolder.close()}>
  <form onsubmit={submit} novalidate>
    <h2 id="new-folder-title">New folder in {where}</h2>

    <Field label="Name" hint="A folder is made with an introduction page, shown at its top." error={problem}>
      {#snippet children(a)}
        <input
          {...a}
          class="input"
          bind:this={input}
          bind:value={name}
          placeholder="Finance"
          autocomplete="off"
          oninput={() => {
            pressed = false;
            failed = null;
          }}
        />
      {/snippet}
    </Field>

    {#if there}
      <p class="small there">
        {#if plan.ok}Did you mean {folderName(space, there)}? It is already here.{' '}{/if}<a href={folderHref(space, there)} onclick={dismiss}>Open {folderName(space, there)}</a>
      </p>
    {/if}
    {#if plan.ok}
      <p class="faint small filed" aria-live="polite">Its pages will be at <span class="addr">{space}:{plan.path}/</span></p>
    {/if}
    {#if failed}<p class="notice notice-error" role="alert">{failed}</p>{/if}

    <div class="actions">
      <button type="button" class="btn btn-outline" onclick={dismiss}>Cancel</button>
      <button type="submit" class="btn btn-primary" disabled={busy}>{busy ? 'Making…' : 'Make folder'}</button>
    </div>
  </form>
</dialog>

<style>
  /* Dialogs start with no padding (app.css); each sets its own. */
  .new-folder { width: min(26rem, calc(100vw - 2 * var(--space-4))); padding: var(--space-5); }
  form { display: flex; flex-direction: column; gap: var(--space-3); }
  h2 { font-size: var(--step-1); overflow-wrap: anywhere; }
  p { margin: 0; }
  .filed { overflow-wrap: anywhere; }
  .actions { display: flex; justify-content: flex-end; gap: var(--space-2); margin-top: var(--space-2); }
</style>
