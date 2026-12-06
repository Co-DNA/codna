<script lang="ts">
  import Sun from '@lucide/svelte/icons/sun';
  import Moon from '@lucide/svelte/icons/moon';
  import Monitor from '@lucide/svelte/icons/monitor';
  import { theme, type Theme } from '$lib/theme.svelte';

  const choices: { value: Theme; label: string; icon: typeof Sun }[] = [
    { value: 'light', label: 'Light', icon: Sun },
    { value: 'dark', label: 'Dark', icon: Moon },
    { value: 'system', label: 'System', icon: Monitor },
  ];
</script>

<div class="toggle" role="group" aria-label="Theme">
  {#each choices as c (c.value)}
    <button
      type="button"
      aria-label={c.label}
      title={c.label}
      aria-pressed={theme.current === c.value}
      onclick={() => theme.set(c.value)}
    >
      <c.icon />
    </button>
  {/each}
</div>

<style>
  .toggle {
    display: inline-flex;
    padding: 2px;
    border: 1px solid var(--border);
    border-radius: 999px;
    background: var(--bg-raised);
  }
  button {
    display: grid;
    place-items: center;
    width: 28px;
    height: 28px;
    border: 0;
    border-radius: 999px;
    background: transparent;
    color: var(--text-muted);
    cursor: pointer;
  }
  button:hover { color: var(--text); }
  button[aria-pressed="true"] { background: var(--bg-hover); color: var(--text); }
  button :global(svg.lucide) { width: 1rem; height: 1rem; }
</style>
