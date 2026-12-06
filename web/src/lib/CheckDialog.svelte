<script lang="ts">
  import { tick } from 'svelte';
  import { api } from '$lib/api';
  import Field from '$lib/Field.svelte';
  import { CHECK_PERIODS, MAX_REASON_BYTES, browserZone, dateBounds } from '$lib/checks';
  import { ApiError, type CheckPowers, type Doc, type DocCheck } from '$lib/types';

  /** Marking a wiki page checked, until a date, or outdated, with what is
   *  wrong (docs/adr/0056). A check means the person looked; the dialog says
   *  so, and asks nothing more. */
  let {
    document: doc,
    mode = 'check',
    open = $bindable(false),
    onmarked,
  }: {
    document: Doc;
    mode?: 'check' | 'outdated';
    open?: boolean;
    onmarked: (check: DocCheck, can: CheckPowers) => void;
  } = $props();

  let el = $state<HTMLDialogElement>();
  let first = $state<HTMLElement>();
  let period = $state<string>('90d');
  let date = $state('');
  let reason = $state('');
  let busy = $state(false);
  let error = $state<string | null>(null);
  const bounds = $derived(dateBounds());

  $effect(() => {
    if (!el) return;
    if (open && !el.open) {
      period = '90d';
      date = '';
      reason = '';
      error = null;
      el.showModal();
      tick().then(() => first?.focus());
    } else if (!open && el.open) {
      el.close();
    }
  });

  const reasonBytes = $derived(new TextEncoder().encode(reason).length);
  const invalid = $derived(
    mode === 'outdated'
      ? reason.trim() === '' || reasonBytes > MAX_REASON_BYTES
      : period === 'date' && date === '',
  );

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (invalid || busy) return;
    busy = true;
    error = null;
    try {
      const res = mode === 'outdated'
        ? await api.markCheck(doc.id, { state: 'outdated', reason: reason.trim() })
        : await api.markCheck(doc.id, { state: 'checked', until: period === 'date' ? date : period, time_zone: browserZone() });
      open = false;
      onmarked(res.check, res.can);
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not mark this page.';
    } finally {
      busy = false;
    }
  }
</script>

<dialog bind:this={el} class="check-dialog" aria-labelledby="check-title" onclose={() => { if (!el?.open) open = false; }}>
  <form onsubmit={submit}>
    {#if mode === 'outdated'}
      <h2 id="check-title">Mark “{doc.title}” outdated</h2>
      <p class="muted small">Say what is wrong, and where. The page's owner, and whoever last checked it, are told. It stays marked until someone checks it again.</p>
      <Field label="What is wrong" error={reasonBytes > MAX_REASON_BYTES ? 'That is more than a reason holds: leave the rest for a comment.' : null}>
        {#snippet children(a)}
          <textarea {...a} class="input" rows="4" bind:value={reason} bind:this={first} required
            placeholder="The deploy now goes through hosting/deploy.sh, not deploy.sh."></textarea>
        {/snippet}
      </Field>
    {:else}
      <h2 id="check-title">Mark “{doc.title}” checked</h2>
      <p class="muted small">You read it, and it is current. Readers and their AI tools see who checked it and until when, and you're told when the check runs out.</p>
      <fieldset class="periods">
        <legend class="small">Checked for</legend>
        {#each CHECK_PERIODS as p, i (p.value)}
          <label class="period">
            {#if i === 0}
              <input type="radio" name="period" value={p.value} bind:group={period} bind:this={first} />
            {:else}
              <input type="radio" name="period" value={p.value} bind:group={period} />
            {/if}
            {p.label}
          </label>
        {/each}
      </fieldset>
      {#if period === 'date'}
        <Field label="Until">
          {#snippet children(a)}
            <input {...a} class="input" type="date" min={bounds.min} max={bounds.max} bind:value={date} required />
          {/snippet}
        </Field>
      {/if}
    {/if}

    {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

    <div class="actions">
      <button type="button" class="btn btn-outline" onclick={() => (open = false)}>Cancel</button>
      <button type="submit" class="btn btn-primary" disabled={busy || invalid}>
        {busy ? 'Marking…' : mode === 'outdated' ? 'Mark outdated' : 'Mark checked'}
      </button>
    </div>
  </form>
</dialog>

<style>
  .check-dialog { width: min(30rem, calc(100vw - 2 * var(--space-4))); padding: var(--space-5); }
  form { display: flex; flex-direction: column; gap: var(--space-4); }
  h2 { font-size: var(--step-1); }
  p { margin: 0; }
  textarea { resize: vertical; min-height: 5rem; }
  .periods { border: 0; padding: 0; margin: 0; display: flex; flex-wrap: wrap; gap: var(--space-2) var(--space-4); }
  .periods legend { width: 100%; margin-bottom: var(--space-2); color: var(--text-muted); }
  .period { display: inline-flex; align-items: center; gap: var(--space-1); cursor: pointer; }
  .actions { display: flex; justify-content: flex-end; gap: var(--space-2); }
</style>
