<script lang="ts">
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import Info from '@lucide/svelte/icons/info';
  import CircleAlert from '@lucide/svelte/icons/circle-alert';
  import X from '@lucide/svelte/icons/x';
  import { toast } from '$lib/toast.svelte';

  const icons = { success: CircleCheck, info: Info, error: CircleAlert };
</script>

<!-- Always in the DOM, so the live region exists before the first message
     and screen readers announce it rather than discover it. -->
<div class="toasts" aria-live="polite" aria-relevant="additions">
  {#each toast.items as t (t.id)}
    {@const Icon = icons[t.kind]}
    <div class="toast toast-{t.kind}" role={t.kind === 'error' ? 'alert' : 'status'}>
      <Icon />
      <span class="text">{t.message}</span>
      <button class="icon-btn" aria-label="Dismiss" onclick={() => toast.dismiss(t.id)}><X /></button>
    </div>
  {/each}
</div>

<style>
  .toasts {
    position: fixed;
    /* Above the player for reading aloud, while it shows. */
    bottom: calc(var(--space-5) + var(--listen-offset, 0px));
    left: calc(50% + var(--sidebar-w) / 2);
    transform: translateX(-50%);
    width: min(28rem, calc(100vw - 2 * var(--space-4)));
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    z-index: 50;
    pointer-events: none;
  }
  /* Dark in both themes, 40px, no coloured edge: the icon says which. */
  .toast {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 40px;
    padding: 4px 4px 4px 12px;
    border: 1px solid transparent;
    border-radius: var(--radius-lg);
    background: var(--toast-bg);
    color: var(--toast-text);
    box-shadow: var(--shadow-lg);
    font-size: var(--step-0);
    pointer-events: auto;
    animation: toast-in 0.15s ease-out;
  }
  .toast > :global(svg.lucide) { width: 18px; height: 18px; flex: none; color: var(--toast-text); }
  .toast-success > :global(svg.lucide) { color: var(--toast-ok); }
  .toast-error > :global(svg.lucide) { color: var(--toast-err); }
  .toast :global(.icon-btn) { color: var(--toast-text); opacity: 0.8; }
  .toast :global(.icon-btn:hover) { background: rgb(255 255 255 / 0.1); color: var(--toast-text); opacity: 1; }
  .toast :global(.icon-btn:focus-visible) { outline-color: var(--focus-inverse); }
  @media (prefers-reduced-motion: reduce) { .toast { animation: none; } }
  .text { flex: 1; }
  @keyframes toast-in { from { opacity: 0; transform: translateY(8px); } }
  @media (max-width: 799.98px) {
    .toasts { left: 50%; }
  }
</style>
