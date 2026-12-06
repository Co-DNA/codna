<script lang="ts">
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { confirmDialog, type Answer } from '$lib/confirm.svelte';

  let el = $state<HTMLDialogElement>();

  $effect(() => {
    if (confirmDialog.pending && el && !el.open) el.showModal();
  });

  // Close before settling, so the browser has restored focus to whatever
  // opened the dialog by the time the caller continues.
  function settle(answer: Answer) {
    el?.close();
    confirmDialog.settle(answer);
  }
</script>

<dialog
  bind:this={el}
  class="confirm"
  class:three={Boolean(confirmDialog.pending?.alternativeLabel)}
  aria-labelledby="confirm-title"
  aria-describedby="confirm-body"
  oncancel={(e) => { e.preventDefault(); settle('cancel'); }}
>
  {#if confirmDialog.pending}
    {@const p = confirmDialog.pending}
    <div class="head">
      {#if p.danger}<TriangleAlert />{/if}
      <h2 id="confirm-title">{p.title}</h2>
    </div>
    {#if p.body}<p id="confirm-body" class="muted small">{p.body}</p>{/if}
    <div class="actions">
      <!-- Cancel first in the DOM: it takes initial focus, so Enter is the safe answer. -->
      <button class="btn btn-outline" onclick={() => settle('cancel')}>{p.cancelLabel ?? 'Cancel'}</button>
      {#if p.alternativeLabel}
        <button class="btn btn-outline" onclick={() => settle('alternative')}>{p.alternativeLabel}</button>
      {/if}
      <button class={p.danger ? 'btn btn-danger-fill' : 'btn btn-primary'} onclick={() => settle('confirm')}>
        {p.confirmLabel ?? 'Confirm'}
      </button>
    </div>
  {/if}
</dialog>

<style>
  .confirm { width: min(24rem, calc(100vw - 2 * var(--space-4))); padding: var(--space-5); }
  .confirm.three { width: min(27rem, calc(100vw - 2 * var(--space-4))); }
  .head { display: flex; align-items: center; gap: var(--space-2); margin-bottom: var(--space-2); }
  .head :global(svg.lucide) { color: var(--danger); width: 1.25rem; height: 1.25rem; }
  h2 { font-size: var(--step-1); }
  p { margin: 0 0 var(--space-4); white-space: pre-line; }
  /* Three answers, or long ones, take two lines rather than leave the dialog. */
  .actions { display: flex; justify-content: flex-end; flex-wrap: wrap; gap: var(--space-2); }
</style>
