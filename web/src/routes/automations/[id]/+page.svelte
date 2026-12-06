<script lang="ts">
  import { ask } from '$lib/confirm.svelte';
  import { page } from '$app/state';
  import { pageTitle } from '$lib/title';
  import { api } from '$lib/api';
  import AutomationRuns from '$lib/AutomationRuns.svelte';
  import AutomationSummary from '$lib/AutomationSummary.svelte';
  import AutomationSwitch from '$lib/AutomationSwitch.svelte';
  import AutomationTry from '$lib/AutomationTry.svelte';
  import ImproveDialog from '$lib/ImproveDialog.svelte';
  import Loading from '$lib/Loading.svelte';
  import { spent } from '$lib/money';
  import SwitchedOff from '$lib/SwitchedOff.svelte';
  import { dateTime, relativeTime } from '$lib/time';
  import { ApiError, type Automation, type LaterStep, type ModelChoices, type ModelUse } from '$lib/types';

  // One automation, for the person it acts as: what it is, what it would do
  // (Try it), what it says (its script) and what it has done (its runs). The
  // place an agent's link, the inbox and the list all send them, and where
  // a new one lands, switched off, to be tried before it is switched on.

  const id = $derived(page.params.id ?? '');
  let automation = $state<Automation | null>(null);
  let improving = $state(false);
  let missing = $state(false);
  let error = $state<string | null>(null);
  /** Bumped when Try it runs it for real, so its runs are read again. */
  let runs = $state(0);

  $effect(() => {
    void load(id);
  });

  // An agent's (adr/0026): the default model's name, and what its asks
  // cost this month.
  let models = $state<ModelChoices | null>(null);
  let used = $state<{ asks: number; failed: number; cost: number } | null>(null);

  async function load(which: string) {
    missing = false;
    error = null;
    try {
      automation = (await api.automation(which)).automation;
      if (automation.asks_model) void loadUse(which);
      void loadLaters(which);
    } catch (err) {
      automation = null;
      if (err instanceof ApiError && err.isMissing) missing = true;
      else error = err instanceof ApiError ? err.message : 'Could not load this automation.';
    }
  }

  // What it asked to run later (adr/0031): shown, and cancelled on asking.
  let laters = $state<LaterStep[]>([]);
  const waiting = $derived(laters.filter((l) => l.status === 'waiting' || l.status === 'claimed'));
  const lately = $derived(laters.filter((l) => l.status !== 'waiting' && l.status !== 'claimed').slice(0, 20));
  async function loadLaters(which: string) {
    try {
      const list = (await api.automationLaters(which)).later;
      if (which === id) laters = list;
    } catch {
      laters = [];
    }
  }
  async function cancel(later?: LaterStep) {
    if (!automation) return;
    const ok = await ask({
      title: later ? 'Cancel this step?' : `Cancel all ${waiting.length} steps waiting?`,
      body: later ? `It was due ${dateTime(later.due)}; it will not run.` : 'None of them will run.',
      confirmLabel: 'Cancel it' + (later ? '' : ' all'), danger: true,
    });
    if (!ok) return;
    try {
      await api.cancelLaters(automation.id, later?.id);
      await loadLaters(automation.id);
      automation = (await api.automation(automation.id)).automation;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not cancel it.';
    }
  }
  const finished: Record<string, string> = { ran: 'ran', dropped: 'dropped', cancelled: 'cancelled', replaced: 'replaced by a later ask' };

  // What it keeps between runs (adr/0029): shown, and forgotten on asking.
  const kept = $derived(Object.entries(automation?.state ?? {}));
  async function forget(key?: string) {
    if (!automation) return;
    const ok = await ask({
      title: key ? `Forget ${key}?` : 'Forget everything it keeps?',
      body: key
        ? 'Its next run is given no value for this key.'
        : 'Its next run starts afresh: a sync from the beginning, a count from nothing.',
      confirmLabel: 'Forget', danger: true,
    });
    if (!ok) return;
    try {
      automation = (await api.clearAutomationState(automation.id, key)).automation;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not forget it.';
    }
  }

  async function loadUse(which: string) {
    const [m, u] = await Promise.all([
      api.models().then((r) => r.models).catch(() => null),
      api.ownModelUsage().then((r) => r.uses).catch(() => [] as ModelUse[]),
    ]);
    if (which !== id) return;
    models = m;
    const mine = u.filter((x) => x.automation_id === which);
    used = mine.length
      ? mine.reduce((t, x) => ({ asks: t.asks + x.asks, failed: t.failed + x.failed, cost: t.cost + x.cost_micros }), { asks: 0, failed: 0, cost: 0 })
      : null;
  }

  function changed(a: Automation) {
    automation = a;
    error = null;
  }
</script>

<svelte:head><title>{pageTitle(automation?.name ?? 'Automation')}</title></svelte:head>

<div class="page">
  <p class="back small">
    {#if automation?.asks_model}<a href="/agents">Agents</a>{:else}<a href="/automations">Automations</a>{/if}
  </p>
  {#if missing}
    <h1 class="page-title">Not found</h1>
    <p class="muted">There is no automation here that you can see.</p>
  {:else if !automation && !error}
    <Loading />
  {:else if automation}
    <header>
      <div class="title-row">
        <h1 class="page-title">{automation.name}</h1>
        <div class="controls">
          <AutomationSwitch {automation} onchange={changed} onerror={(m) => (error = m)} />
          <a class="btn" href="/automations/{automation.id}/edit">Edit</a>
        </div>
      </div>
      {#if automation.description}<p class="muted">{automation.description}</p>{/if}
      <AutomationSummary {automation} />
      {#if automation.asks_model}
        {@const r = automation.latest_report}
        <p class="small muted agent" data-testid="agent-model">
          An agent: it asks <span class="mono">{automation.model || models?.default || 'the default model'}</span>{automation.model ? '' : ', the default'}
          to write its pages.
          {#if used}This month {used.asks} {used.asks === 1 ? 'ask' : 'asks'}{used.failed ? `, ${used.failed} failed` : ''}, {spent(used.cost)}.{/if}
        </p>
        {#if r}
          <p class="small">
            Latest report: <a href="/d/{r.address}">{r.title || r.address}</a>
            {#if r.at}<time class="faint" datetime={r.at} title={dateTime(r.at)}>· {relativeTime(r.at)}</time>{/if}
          </p>
        {/if}
      {/if}
    </header>

    {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
    <SwitchedOff {automation} />

    <section aria-labelledby="try-h">
      <h2 id="try-h">Try it</h2>
      <AutomationTry {automation} onran={() => runs++} />
      {#if automation.script.includes('actions.ask')}
        <div class="improve-row">
          <button class="btn small" type="button" onclick={() => (improving = true)}>Improve its template…</button>
          <span class="faint small">Try a change to a page its asks are given on its last runs, and suggest it.</span>
        </div>
        <ImproveDialog kind="automation" target={automation.id} name={automation.name} open={improving} onclose={() => (improving = false)} />
      {/if}
    </section>

    <section aria-labelledby="script-h">
      <h2 id="script-h">Script</h2>
      <pre class="script"><code>{automation.script}</code></pre>
      <p class="faint small">It runs as you and proposes actions; CoDNA applies only what you could do by hand.</p>
    </section>

    {#if waiting.length > 0 || lately.length > 0}
      <section aria-labelledby="waiting-h">
        <div class="kept-head">
          <h2 id="waiting-h">Waiting</h2>
          {#if waiting.length > 1}<button class="btn" onclick={() => cancel()}>Cancel all</button>{/if}
        </div>
        <p class="faint small">Steps its runs asked to run later, soonest first. Switched off, any that come due are dropped.</p>
        {#if waiting.length}
          <ul class="kept">
            {#each waiting as l (l.id)}
              <li>
                <span class="small"><time datetime={l.due} title={dateTime(l.due)}>{dateTime(l.due)}</time>{l.key ? ` · ${l.key}` : ''}{l.status === 'claimed' ? ' · running' : ''}</span>
                <code class="small">{l.then === undefined ? '' : JSON.stringify(l.then)}</code>
                {#if l.status === 'waiting'}<button class="btn small" onclick={() => cancel(l)} aria-label="Cancel the step due {dateTime(l.due)}">Cancel</button>{:else}<span></span>{/if}
              </li>
            {/each}
          </ul>
        {:else}
          <p class="small muted">Nothing waits now.</p>
        {/if}
        {#if lately.length}
          <details>
            <summary class="small muted">Lately</summary>
            <ul class="kept">
              {#each lately as l (l.id)}
                <li>
                  <span class="small">{dateTime(l.due)}{l.key ? ` · ${l.key}` : ''}</span>
                  <span class="small" class:refused={l.status === 'dropped'}>{finished[l.status] ?? l.status}{l.note ? `: ${l.note}` : ''}</span>
                  <span></span>
                </li>
              {/each}
            </ul>
          </details>
        {/if}
      </section>
    {/if}

    {#if kept.length > 0}
      <section aria-labelledby="kept-h">
        <div class="kept-head">
          <h2 id="kept-h">What it keeps</h2>
          <button class="btn" onclick={() => forget()}>Forget everything</button>
        </div>
        <p class="faint small">What its runs remembered for the runs after them. Each run is given this as <code>state</code>.</p>
        <ul class="kept">
          {#each kept as [key, value] (key)}
            <li>
              <span class="mono small">{key}</span>
              <code class="small">{JSON.stringify(value)}</code>
              <button class="btn small" onclick={() => forget(key)} aria-label="Forget {key}">Forget</button>
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    <section id="runs" aria-labelledby="runs-h">
      <h2 id="runs-h">Recent runs</h2>
      {#key runs}<AutomationRuns {automation} />{/key}
    </section>
  {:else}
    <p class="notice notice-error" role="alert">{error}</p>
  {/if}
</div>

<style>
  .improve-row { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; margin-top: var(--space-3); }
  .page { display: flex; flex-direction: column; gap: var(--space-5); }
  .back { margin: 0 0 calc(-1 * var(--space-3)); }
  .back a { color: var(--text-muted); }
  header { display: flex; flex-direction: column; gap: var(--space-1); }
  header p { margin: 0; }
  .title-row { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
  h1 { margin: 0; overflow-wrap: anywhere; }
  .agent { overflow-wrap: anywhere; }
  .controls { display: flex; gap: var(--space-2); align-items: center; }
  section { display: flex; flex-direction: column; gap: var(--space-3); scroll-margin-top: var(--space-5); }
  section > p { margin: 0; }
  h2 { font-size: var(--step-1); margin: 0; }
  .script {
    margin: 0; padding: 0.75rem; background: var(--bg-code); border-radius: 6px;
    font-size: 0.8rem; white-space: pre-wrap; word-break: break-word; overflow-x: auto;
  }
  .kept-head { display: flex; justify-content: space-between; align-items: center; gap: var(--space-3); flex-wrap: wrap; }
  .kept { list-style: none; padding: 0; margin: 0; display: grid; gap: var(--space-2); }
  .kept li { display: grid; grid-template-columns: minmax(6rem, auto) 1fr auto; gap: var(--space-3); align-items: center; }
  .kept code { overflow-wrap: anywhere; max-height: 6rem; overflow: auto; }
  .refused { color: var(--danger); }
</style>
