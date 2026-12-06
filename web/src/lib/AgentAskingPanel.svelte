<script lang="ts">
  import FileText from '@lucide/svelte/icons/file-text';
  import ImproveDialog from '$lib/ImproveDialog.svelte';
  import X from '@lucide/svelte/icons/x';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { modelName } from '$lib/chat';
  import { ask } from '$lib/confirm.svelte';
  import { palette } from '$lib/palette-store.svelte';
  import RecipientInput, { type Recipient } from '$lib/RecipientInput.svelte';
  import { relativeTime } from '$lib/time';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type AgentAsking, type AgentQuestion } from '$lib/types';

  // Asking an agent account (docs/adr/0051), for the people who answer for
  // it: the page of its instructions and its model, which let CoDNA run it;
  // who may ask it, and what that lets them learn; its month; and the
  // questions it was asked, without who asked.

  let { slug, name }: { slug: string; name: string } = $props();

  let data = $state<AgentAsking | null>(null);
  let error = $state<string | null>(null);
  let busy = $state(false);
  let recipient = $state<Recipient | null>(null);
  let questions = $state<AgentQuestion[] | null>(null);
  let improving = $state(false);

  $effect(() => {
    void load(slug);
  });

  async function load(s: string) {
    try {
      data = await api.agentAsking(s);
      error = null;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not read how it is asked.';
    }
  }

  async function change(run: () => Promise<AgentAsking>, done?: string) {
    busy = true;
    try {
      data = await run();
      if (done) toast.success(done);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Could not change it.');
    } finally {
      busy = false;
    }
  }

  async function chooseInstructions() {
    if (!data) return;
    const row = await palette.pick({ title: `Instructions for ${name}`, find: 'Find a page you can edit' });
    if (!row) return;
    await change(() => api.setAgentAsking(slug, row.address, data!.model), `${name} follows “${row.title}”`);
  }

  const setModel = (model: string) => change(() => api.setAgentAsking(slug, data!.instructions?.address ?? null, model || null));

  async function letAsk() {
    if (!recipient || recipient.kind === 'agent') return;
    const who = recipient;
    await change(() => api.shareAsking(slug, who.ref), `${who.label} may ask ${name}`);
    recipient = null;
  }

  async function stop(label: string, shown: string) {
    if (!(await ask({ title: `Stop ${shown} asking ${name}?`, body: 'They are not told.', confirmLabel: 'Stop', danger: true }))) return;
    await change(() => api.unshareAsking(slug, label), `${shown} may no longer ask ${name}`);
  }

  async function loadQuestions(e: Event) {
    if (!(e.currentTarget as HTMLDetailsElement).open || questions) return;
    try {
      questions = (await api.agentQuestions(slug)).questions;
    } catch {
      questions = [];
    }
  }

  const dollars = (micros: number) => `$${(micros / 1e6).toFixed(2)}`;
  const people = (n: number) => `${n} ${n === 1 ? 'person' : 'people'}`;
</script>

<section class="asking" aria-labelledby="asking-h">
  <h2 id="asking-h">Asking</h2>
  <p class="faint small">
    Give {name} a page of instructions and a model, and CoDNA can run it: people you let ask it get answers from what it
    knows, in their chat or their own AI tool, without opening its pages. It only reads.
  </p>
  {#if error}
    <p class="notice notice-error small" role="alert">{error}</p>
  {:else if data}
    <p class="small" class:ready={data.ready} data-testid="asking-status">
      {#if data.ready}Ready: those you let ask it can.
      {:else}Not ready: it needs instructions and a model the chat may use.{/if}
    </p>

    <div class="field">
      <span class="small muted">Instructions</span>
      <div class="row">
        {#if data.instructions}
          <a href={docHref(data.instructions.address ?? '')}><FileText /> {data.instructions.title}</a>
          <button class="btn small" type="button" disabled={busy} onclick={chooseInstructions}>Choose another</button>
          <button class="btn small" type="button" disabled={busy} onclick={() => change(() => api.setAgentAsking(slug, null, data!.model))}>Take away</button>
        {:else}
          <button class="btn small" type="button" disabled={busy} onclick={chooseInstructions}>Choose a page</button>
        {/if}
      </div>
      <span class="faint small">
        A page you can edit. Its first paragraph says what {name} knows and when to ask it; the rest, how to answer.
        {#if data.about}Askers' tools are told: “{data.about}”{/if}
      </span>
    </div>

    <div class="field">
      <label class="small muted" for="agent-model">Model</label>
      <select id="agent-model" class="input" value={data.model ?? ''} disabled={busy} onchange={(e) => setModel(e.currentTarget.value)}>
        <option value="">None</option>
        {#each data.models as m (m)}<option value={m}>{modelName(m)}</option>{/each}
      </select>
    </div>

    <div class="field">
      <span class="small muted">Who may ask it</span>
      {#if data.askers.length}
        <ul class="rows">
          {#each data.askers as a (a.type + a.id)}
            <li>
              <span>{a.name || a.label}{#if a.type === 'user' && a.name && a.name !== a.label}<span class="faint small"> {a.label}</span>{/if}</span>
              <button class="icon-btn" type="button" aria-label="Stop {a.name || a.label} asking" disabled={busy}
                onclick={() => stop(a.label, a.name || a.label)}><X /></button>
            </li>
          {/each}
        </ul>
      {/if}
      <div class="row add">
        <div class="grow"><RecipientInput bind:recipient label="Let ask" placeholder="A name, a group, or Everyone" /></div>
        <button class="btn" type="button" disabled={busy || !recipient || recipient.kind === 'agent'} onclick={letAsk}>Let them ask</button>
      </div>
      <p class="small warn" data-testid="asking-reach">
        {people(data.askers_count)} can ask {name}. They can learn what is in the {data.knows} {data.knows === 1 ? 'page' : 'pages'}
        shared with it, if they ask the right way: the instructions narrow what it talks about, but they are not a wall.
      </p>
    </div>

    <p class="faint small">
      This month: {data.asks} {data.asks === 1 ? 'ask' : 'asks'} by {people(data.asked_by)}, {dollars(data.spent_micros)}, paid from each asker's chat budget.
      {#if data.cap_cents !== null}Management caps it at ${(data.cap_cents / 100).toFixed(2)} a month.{/if}
    </p>

    {#if data.instructions && data.model}
      <div class="field">
        <span class="small muted">Improve</span>
        <div class="row">
          <button class="btn small" type="button" onclick={() => (improving = true)}>Improve the instructions…</button>
        </div>
        <span class="faint small">
          Try a change to the instructions on questions it was asked, and suggest the change if it does better. Nothing changes until
          someone accepts it. Paid from your chat budget.
        </span>
      </div>
      <ImproveDialog kind="agent" target={slug} {name} open={improving} onclose={() => (improving = false)} />
    {/if}

    <details ontoggle={loadQuestions}>
      <summary class="small">Questions it was asked, the last 90 days</summary>
      {#if questions === null}
        <p class="faint small">Loading…</p>
      {:else if questions.length === 0}
        <p class="faint small">None yet.</p>
      {:else}
        <ul class="questions">
          {#each questions as q (q.id)}
            <li>
              <p class="q">{q.question} <span class="faint small">{relativeTime(q.at)}</span></p>
              <p class="a small">{q.answer}</p>
            </li>
          {/each}
        </ul>
        <p class="faint small">Who asked is not kept with the question.</p>
      {/if}
    </details>
  {/if}
</section>

<style>
  .asking { display: flex; flex-direction: column; gap: var(--space-3); }
  .asking h2, .asking p { margin: 0; }
  .field { display: flex; flex-direction: column; gap: var(--space-1); }
  .row { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
  .row a { display: inline-flex; align-items: center; gap: 4px; }
  .row a :global(svg) { width: 14px; height: 14px; }
  .row.add { align-items: flex-end; }
  .grow { flex: 1; min-width: 14rem; }
  select.input { max-width: 18rem; }
  .ready { color: var(--success); }
  .warn { color: var(--text-muted); }
  .rows { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 2px; }
  .rows li { display: flex; align-items: center; justify-content: space-between; gap: var(--space-2); padding: 2px 0; }
  details summary { cursor: pointer; color: var(--text-muted); }
  .questions { list-style: none; margin: var(--space-2) 0 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-3); }
  .questions .q { font-weight: 600; }
  .questions .a { white-space: pre-wrap; color: var(--text-muted); max-height: 10rem; overflow: auto; }
</style>
