<script lang="ts">
  import type { Snippet } from 'svelte';

  /** A labelled control: the label, the control, a hint, an error, wired
   *  together by ids so assistive technology reads them as one thing. The
   *  control is rendered by the caller with the attributes handed to it:
   *
   *    <Field label="Title">{#snippet children(a)}<input {...a} class="input" bind:value={title} />{/snippet}</Field>
   */
  export interface FieldAttrs {
    id: string;
    'aria-describedby': string | undefined;
    'aria-invalid': 'true' | undefined;
  }

  let {
    label,
    hint,
    error = null,
    optional = false,
    id: given,
    children,
  }: {
    label: string;
    hint?: string;
    error?: string | null;
    optional?: boolean;
    id?: string;
    children: Snippet<[FieldAttrs]>;
  } = $props();

  const uid = $props.id();
  const id = $derived(given ?? `f-${uid}`);
  const describedby = $derived(
    [hint && `${id}-hint`, error && `${id}-error`].filter(Boolean).join(' ') || undefined,
  );
</script>

<div class="field">
  <!-- The space before the dot is an expression: Svelte trims whitespace at
       the start of an element, which made "Folder· optional". -->
  <label for={id}>{label}{#if optional}<span class="faint">{' · optional'}</span>{/if}</label>
  {@render children({ id, 'aria-describedby': describedby, 'aria-invalid': error ? 'true' : undefined })}
  {#if hint}<p id="{id}-hint" class="hint muted small">{hint}</p>{/if}
  {#if error}<p id="{id}-error" class="error small" role="alert">{error}</p>{/if}
</div>

<style>
  .field { display: flex; flex-direction: column; gap: var(--space-1); }
  label { font-size: var(--step--1); color: var(--text-muted); }
  p { margin: 0; }
  .error { color: var(--danger); }
</style>
