<script lang="ts">
  import { pageTitle } from '$lib/title';
  import Plus from '@lucide/svelte/icons/plus';
  import Sparkles from '@lucide/svelte/icons/sparkles';
  import { api } from '$lib/api';
  import AutomationRow from '$lib/AutomationRow.svelte';
  import EmptyState from '$lib/EmptyState.svelte';
  import { listKeys } from '$lib/listKeys';
  import Loading from '$lib/Loading.svelte';
  import PageHeader from '$lib/PageHeader.svelte';
  import { dollars, spent } from '$lib/money';
  import { dateTime, relativeTime } from '$lib/time';
  import { ApiError, type Automation, type ModelChoices, type ModelUse } from '$lib/types';

  // An agent, in the UI, is an automation whose script asks a model to write
  // a page (docs/adr/0026): a report from what it read, on a timetable or
  // when something happens. This page lists a person's own, each with its
  // model, what fires it, the last page it wrote and what it cost this
  // month; each one's page is still its automation's.

  let agents = $state<Automation[]>([]);
  let models = $state<ModelChoices | null>(null);
  let uses = $state<ModelUse[]>([]);
  let error = $state<string | null>(null);
  let loading = $state(true);

  load();

  async function load() {
    try {
      const [list, m, u] = await Promise.all([
        api.automations(),
        // An instance that asks no models at all answers with an error: the
        // list stands without them.
        api.models().then((r) => r.models).catch(() => null),
        api.ownModelUsage().then((r) => r.uses).catch(() => [] as ModelUse[]),
      ]);
      agents = list.automations.filter((a) => a.asks_model);
      models = m;
      uses = u;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not load your agents.';
    } finally {
      loading = false;
    }
  }

  function changed(a: Automation) {
    error = null;
    agents = agents.map((x) => (x.id === a.id ? a : x));
  }

  /** What one agent's asks cost this month, and how many there were. */
  const usedBy = $derived.by(() => {
    const by = new Map<string, { asks: number; failed: number; cost: number }>();
    for (const u of uses) {
      if (!u.automation_id) continue;
      const t = by.get(u.automation_id) ?? { asks: 0, failed: 0, cost: 0 };
      t.asks += u.asks;
      t.failed += u.failed;
      t.cost += u.cost_micros;
      by.set(u.automation_id, t);
    }
    return by;
  });
</script>

<svelte:head><title>{pageTitle('Agents')}</title></svelte:head>

<div class="page wide-page" {@attach listKeys}>
  <PageHeader title="Agents" description="Automations that ask a model to write a page for you.">
    {#snippet actions()}
      <a class="btn" href="/automations">Automations</a>
      <a class="btn btn-primary" href="/automations/new?agent"><Plus /> New agent</a>
    {/snippet}
  </PageHeader>

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  {#if models && !models.on && agents.length > 0}
    <p class="notice notice-warn" data-testid="asking-off">
      Asking a model is switched off here, so these agents' asks are refused, saying so, until whoever runs
      your CoDNA switches it on.
    </p>
  {:else if models?.on}
    <p class="faint small" data-testid="budget-left">
      {dollars(models.budget_left_cents)} is left of this month's budget, which everyone here shares.
    </p>
  {/if}

  {#if loading}
    <Loading />
  {:else if agents.length === 0}
    <EmptyState icon={Sparkles} title="No agents yet">
      <div class="empty-hint muted small">
        <p>
          Ask your AI for one: <em>“every morning, report on my campaigns compared with yesterday, as in my
          report template”</em>. It writes the script, chooses the model and registers it switched off, for you
          to try here before you switch it on.
        </p>
        {#if models && !models.on}
          <p class="faint">Asking a model is switched off on this CoDNA: whoever runs it switches it on.</p>
        {/if}
      </div>
    </EmptyState>
  {:else}
    <ul class="list-rows">
      {#each agents as a (a.id)}
        {@const used = usedBy.get(a.id)}
        <AutomationRow automation={a} agent onchange={changed} onerror={(m) => (error = m)}>
          {#snippet lead()}
            <span class="mono">{a.model || models?.default || 'the default model'}</span>{#if !a.model}<span class="faint">{' · '}the default</span>{/if}
          {/snippet}
          {#snippet more()}
            <p class="report small" data-testid="latest-report">
              {#if a.latest_report}
                Latest report: <a href="/d/{a.latest_report.address}">{a.latest_report.title || a.latest_report.address}</a>
                {#if a.latest_report.at}
                  <time class="faint" datetime={a.latest_report.at} title={dateTime(a.latest_report.at)}>· {relativeTime(a.latest_report.at)}</time>
                {/if}
              {:else}
                <span class="faint">No report yet.</span>
              {/if}
              {#if used}
                <span class="faint" data-testid="agent-cost">
                  · this month {used.asks} {used.asks === 1 ? 'ask' : 'asks'}{used.failed ? `, ${used.failed} failed` : ''}, {spent(used.cost)}
                </span>
              {/if}
            </p>
          {/snippet}
        </AutomationRow>
      {/each}
    </ul>
  {/if}

  <p class="page-note">
    A report from what they read, every morning or whenever something happens. Each runs as you, on the
    model chosen for it, and its answer is a page in Output that nobody else sees until you share it.
  </p>
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-4); }
  .page > p { margin: 0; }
  .empty-hint { max-width: 48ch; text-align: left; }
  .empty-hint p { margin: 0.4rem 0; }
  .report { margin: 0; overflow-wrap: anywhere; }
</style>
