<script lang="ts">
  import Field from '$lib/Field.svelte';
  import { generatePassword } from '$lib/password';
  import { toast } from '$lib/toast.svelte';

  /** A password to set for someone: typed, or generated and copied to hand
   *  over. Shown in the clear, because the person filling it in is about to
   *  read it out. */
  let {
    value = $bindable(''),
    label = 'Password',
    hint,
    optional = false,
    autocomplete = 'new-password',
  }: { value?: string; label?: string; hint?: string; optional?: boolean; autocomplete?: 'new-password' | 'current-password' | 'off' } = $props();

  let shown = $state(false);

  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      toast.success('Password copied');
    } catch {
      toast.error('Could not copy; select it and copy by hand.');
    }
  }
</script>

<Field {label} {hint} {optional}>
  {#snippet children(a)}
    <div class="row">
      <input {...a} class="input" type={shown ? 'text' : 'password'} bind:value {autocomplete} minlength="12" />
      <button type="button" class="btn small" onclick={() => (shown = !shown)} aria-pressed={shown}>{shown ? 'Hide' : 'Show'}</button>
      <button type="button" class="btn small" onclick={() => { value = generatePassword(); shown = true; }}>Generate</button>
      <button type="button" class="btn small" onclick={copy} disabled={!value}>Copy</button>
    </div>
  {/snippet}
</Field>

<style>
  .row { display: flex; gap: var(--space-1); align-items: center; flex-wrap: wrap; }
  .row .input { flex: 1 1 14rem; font-family: var(--font-mono); font-weight: 450; font-synthesis: none; font-variant-ligatures: none; }
</style>
