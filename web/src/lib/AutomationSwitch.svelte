<script lang="ts">
  import { api } from '$lib/api';
  import { ask } from '$lib/confirm.svelte';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type Automation } from '$lib/types';

  /** On or off, the one thing about an automation changed often enough to
   *  sit beside its name, on its list and on its page. Switching on can be
   *  refused -- a script stored before scripts were checked may not compile --
   *  and onerror says why where the page shows errors. */
  let {
    automation,
    onchange,
    onerror,
  }: { automation: Automation; onchange: (a: Automation) => void; onerror: (message: string) => void } = $props();

  let busy = $state(false);

  async function toggle() {
    // Off means off: steps that come due while it is off are dropped (adr/0031).
    if (automation.enabled && (automation.waiting ?? 0) > 0) {
      const n = automation.waiting ?? 0;
      const ok = await ask({
        title: `Switch off ${automation.name}?`,
        body: `${n} step${n === 1 ? ' waits' : 's wait'} to run later. Any that come due while it is off are dropped, not run when it is switched on again.`,
        confirmLabel: 'Switch off',
        danger: true,
      });
      if (!ok) return;
    }
    busy = true;
    try {
      const { automation: changed } = await api.setAutomationEnabled(automation.id, !automation.enabled);
      toast.success(`${changed.name} ${changed.enabled ? 'enabled' : 'disabled'}`);
      onchange(changed);
    } catch (err) {
      onerror(err instanceof ApiError ? err.message : 'Could not change that automation.');
    } finally {
      busy = false;
    }
  }
</script>

<button class="switch" role="switch" aria-checked={automation.enabled} aria-label="Run {automation.name}" onclick={toggle} disabled={busy}>
  <span class="track" aria-hidden="true"><span class="knob"></span></span>
  <span class="state" aria-hidden="true">{automation.enabled ? 'On' : 'Off'}</span>
</button>

<style>
  .switch {
    display: inline-flex; align-items: center; gap: var(--space-2);
    padding: 0.25rem 0.4rem; border: 0; border-radius: var(--radius);
    background: transparent; color: var(--text); font: inherit; font-size: var(--step--1); cursor: pointer;
  }
  .switch:hover { background: var(--bg-hover); }
  .track {
    position: relative; width: 2rem; height: 1.15rem; flex: none;
    border-radius: 999px; background: var(--border-strong); transition: background 0.15s;
  }
  .knob {
    position: absolute; top: 0.15rem; left: 0.15rem; width: 0.85rem; height: 0.85rem;
    border-radius: 999px; background: var(--bg-raised); transition: translate 0.15s;
  }
  .switch[aria-checked="true"] .track { background: var(--accent); }
  .switch[aria-checked="true"] .knob { translate: 0.85rem 0; }
  .state { min-width: 1.6rem; }
</style>
