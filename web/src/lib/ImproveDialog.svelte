<script lang="ts">
  import { docHref } from '$lib/address';
  import { api } from '$lib/api';
  import { modelName } from '$lib/chat';
  import Field from '$lib/Field.svelte';
  import { spent } from '$lib/money';
  import { relativeTime } from '$lib/time';
  import { ApiError, type Improvement, type ImproveExample, type ImproveSetup } from '$lib/types';

  /** Improve (docs/adr/0053): try a change to an agent's instructions, or to
   *  a page an automation's asks are given, on past work. A reviewing model
   *  proposes at most two changes, each is run on the examples, and the one
   *  the comparisons support is suggested on the page, which changes only
   *  when someone accepts it. The person's chat budget pays. */
  let {
    kind,
    target,
    name,
    open,
    onclose,
  }: { kind: 'agent' | 'automation'; target: string; name: string; open: boolean; onclose: () => void } = $props();

  let el = $state<HTMLDialogElement>();
  let setup = $state<ImproveSetup | null>(null);
  let error = $state<string | null>(null);
  let note = $state('');
  let examples = $state<ImproveExample[]>([]);
  let chosen = $state<boolean[]>([]);
  let newQuestion = $state('');
  let newGood = $state('');
  let keep = $state(true);
  let page = $state('');
  let busy = $state(false);
  let current = $state<Improvement | null>(null);

  const noun = $derived(kind === 'agent' ? 'question' : 'run');
  const nouns = $derived(kind === 'agent' ? 'questions' : 'runs');

  $effect(() => {
    if (!el) return;
    if (open && !el.open) {
      el.showModal();
      void load();
    } else if (!open && el.open) {
      el.close();
    }
  });

  async function load(pick?: string) {
    error = null;
    try {
      const got = kind === 'agent' ? await api.improveAgentSetup(target) : await api.improveAutomationSetup(target, pick);
      setup = got;
      examples = got.examples.map((e) => ({ ...e }));
      // The kept questions first, then the latest, up to the most it takes.
      let n = 0;
      chosen = examples.map(() => n++ < got.max);
      page = got.page?.document_id ?? '';
      keep = kind === 'agent';
      current = got.running ?? null;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not read what Improve would do.';
    }
  }

  const count = $derived(chosen.filter(Boolean).length);
  const estimate = $derived(setup ? count * setup.each_micros + setup.review_micros : 0);
  const tooDear = $derived(!!setup && estimate > setup.left_micros);

  function toggle(i: number, on: boolean) {
    if (on && count >= (setup?.max ?? 0)) return;
    chosen[i] = on;
  }

  function addQuestion() {
    const q = newQuestion.trim();
    if (!q || examples.some((e) => e.question === q)) return;
    examples = [{ question: q, good: newGood.trim() || undefined }, ...examples];
    chosen = [count < (setup?.max ?? 0), ...chosen];
    newQuestion = '';
    newGood = '';
  }

  async function start(e: SubmitEvent) {
    e.preventDefault();
    if (!setup || busy || count === 0) return;
    busy = true;
    error = null;
    const picked = examples.filter((_, i) => chosen[i]);
    try {
      current =
        kind === 'agent'
          ? await api.improveAgent(target, { note, keep, examples: picked.map((x) => ({ question: x.question, good: x.good })) })
          : await api.improveAutomation(target, { note, page, examples: picked.map((x) => ({ ask: x.ask })) });
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not start it.';
    } finally {
      busy = false;
    }
  }

  // While it runs, look again every few seconds.
  $effect(() => {
    const running = current?.status === 'running' ? current.id : null;
    if (!running || !open) return;
    const timer = setInterval(async () => {
      try {
        const got = await api.improvement(running);
        if (got.status !== 'running') current = got;
      } catch {
        /* the next look tries again */
      }
    }, 3000);
    return () => clearInterval(timer);
  });

  function again() {
    current = null;
    note = '';
    void load(page || undefined);
  }

  const chosenLabel = (c: Improvement) =>
    c.result?.choice === 'both' ? 'both changes, merged' : c.result?.choice && c.result.choice !== 'none' ? `change ${c.result.choice}` : '';
  const kindLabel = (k: string) => (k === 'subject' ? 'the subject' : 'how to answer');
</script>

<dialog bind:this={el} class="improve" aria-labelledby="improve-title" onclose={() => { if (open) onclose(); }}>
  <h2 id="improve-title">Improve {kind === 'agent' ? `${name}'s instructions` : `what ${name} gives its model`}</h2>

  {#if error && !setup}
    <p class="notice notice-error small" role="alert">{error}</p>
    <div class="actions"><button type="button" class="btn btn-outline" onclick={onclose}>Close</button></div>
  {:else if !setup}
    <p class="faint small">Loading…</p>
  {:else if current?.status === 'running'}
    <div class="state" aria-live="polite" data-testid="improve-running">
      <p><span class="dot" aria-hidden="true"></span> Trying a change to <strong>{setup.page?.title ?? current.page?.title}</strong>…</p>
      <p class="faint small">
        It runs each {noun} with the page as it is, then {setup.review_model ? modelName(setup.review_model) : 'the reviewing model'} proposes
        changes and each {noun} runs again with each. That takes a few minutes. You can close this: your inbox says when it is done.
      </p>
    </div>
    <div class="actions"><button type="button" class="btn btn-outline" onclick={onclose}>Close</button></div>
  {:else if current}
    <div class="state" data-testid="improve-result">
      {#if current.status === 'failed'}
        <p class="notice notice-error small" role="alert">It stopped: {current.error}</p>
      {:else if current.result}
        <p>{current.result.summary}</p>
        {#if current.result.changes.length}
          <ul class="changes">
            {#each current.result.changes as c, i (i)}
              <li class="small">
                <strong>Change {i + 1}</strong>, about {kindLabel(c.kind)}: better on {c.better}, the same on {c.same}, worse on {c.worse}.
                <span class="faint">{c.why}</span>
              </li>
            {/each}
          </ul>
        {/if}
        {#if current.suggestion && current.page}
          <p class="small">
            Suggested: {chosenLabel(current)}, waiting on <a href={docHref(current.page.address ?? '')}>{current.page.title}</a> for someone
            who can edit it. Read the review before you accept it: a few runs prove little.
          </p>
        {:else}
          <p class="small">Nothing is suggested, and the page is as it was.</p>
        {/if}
        {#if current.result.suggest_error}<p class="small warn">It could not be suggested: {current.result.suggest_error}</p>{/if}
        {#if current.result.kept_error}<p class="small warn">The questions could not be kept: {current.result.kept_error}</p>{/if}
      {/if}
      <p class="faint small">It cost {spent(current.cost_micros)}, from your chat budget.</p>
    </div>
    <div class="actions">
      {#if current.review}<a class="btn btn-outline" href={docHref(current.review.address ?? '')} onclick={onclose}>Read the review</a>{/if}
      <button type="button" class="btn btn-outline" onclick={again}>Try again</button>
      <button type="button" class="btn btn-primary" onclick={onclose}>Done</button>
    </div>
  {:else}
    <form onsubmit={start}>
      <p class="faint small">
        CoDNA tries a change to
        {#if setup.page}<a href={docHref(setup.page.address ?? '')}>{setup.page.title}</a>{:else}the page{/if}
        on past {nouns} before anyone else sees it, and suggests it if the comparisons support it. The page changes only when someone
        who can edit it accepts.
      </p>

      {#if kind === 'automation' && setup.pages.length > 1}
        <Field label="The page to change" hint="One its asks were given that you can edit.">
          {#snippet children(a)}
            <select {...a} class="input" bind:value={page} onchange={() => load(page)}>
              {#each setup!.pages as p (p.document_id)}<option value={p.document_id}>{p.title}</option>{/each}
            </select>
          {/snippet}
        </Field>
      {/if}

      <Field label="What is wrong" optional hint="A line or two. It is the best guide the change gets.">
        {#snippet children(a)}
          <textarea {...a} class="input" rows="2" maxlength="1000" bind:value={note}
            placeholder={kind === 'agent' ? 'It trusts the 2025 partner page' : "Lead with yesterday's change"}></textarea>
        {/snippet}
      </Field>

      <fieldset>
        <legend class="small muted">Try it on, at most {setup.max} {nouns}</legend>
        {#if kind === 'agent'}
          <div class="add">
            <input class="input" bind:value={newQuestion} placeholder="A question of your own" aria-label="A question of your own"
              onkeydown={(e) => { if (e.key === 'Enter') { e.preventDefault(); addQuestion(); } }} />
            <input class="input" bind:value={newGood} placeholder="A good answer says… (optional)" aria-label="What a good answer says" />
            <button type="button" class="btn small" disabled={!newQuestion.trim()} onclick={addQuestion}>Add</button>
          </div>
        {/if}
        {#if examples.length === 0}
          <p class="faint small">
            {kind === 'agent' ? 'Nobody has asked it anything in the last 90 days. Add a question of your own.' : 'It made no ask in the last 30 days that can be made again.'}
          </p>
        {:else}
          <ul class="examples">
            {#each examples as ex, i (i)}
              <li>
                <label>
                  <input type="checkbox" checked={chosen[i]} disabled={!chosen[i] && count >= setup.max}
                    onchange={(e) => toggle(i, e.currentTarget.checked)} />
                  <span>
                    {kind === 'agent' ? ex.question : ex.title}
                    {#if ex.kept}<span class="badge small">kept</span>{/if}
                    {#if ex.at}<span class="faint small"> {relativeTime(ex.at)}</span>{/if}
                    {#if ex.good}<span class="good small">A good answer says: {ex.good}</span>{/if}
                  </span>
                </label>
              </li>
            {/each}
          </ul>
        {/if}
        {#if kind === 'agent'}
          <label class="keep small">
            <input type="checkbox" bind:checked={keep} />
            Keep these questions on <code>{setup.kept_at}</code> for next time
          </label>
        {/if}
      </fieldset>

      <p class="small cost" class:warn={tooDear}>
        About {spent(estimate)} from your chat budget ({spent(setup.left_micros)} left this month). The runs use {modelName(setup.model || '')};
        {setup.review_model ? modelName(setup.review_model) : 'no model'} proposes and compares.
        {#if tooDear}That is more than you have left: try fewer {nouns}.{/if}
      </p>
      {#if setup.refusal}<p class="notice small" role="status">{setup.refusal}</p>{/if}
      {#if error}<p class="notice notice-error small" role="alert">{error}</p>{/if}

      {#if setup.recent.length}
        <details class="recent">
          <summary class="small">Earlier</summary>
          <ul>
            {#each setup.recent as r (r.id)}
              <li class="small">
                {relativeTime(r.created_at)}:
                {#if r.status === 'failed'}stopped, {r.error}{:else if r.status === 'running'}running{:else if r.suggestion}suggested {chosenLabel(r)}{:else}nothing suggested{/if}
                {#if r.review}· <a href={docHref(r.review.address ?? '')}>the review</a>{/if}
              </li>
            {/each}
          </ul>
        </details>
      {/if}

      <div class="actions">
        <button type="button" class="btn btn-outline" onclick={onclose}>Cancel</button>
        <button type="submit" class="btn btn-primary" disabled={busy || count === 0 || !!setup.refusal || tooDear}>
          {busy ? 'Starting…' : `Try it on ${count} ${count === 1 ? noun : nouns}`}
        </button>
      </div>
    </form>
  {/if}
</dialog>

<style>
  .improve { width: min(38rem, calc(100vw - 2 * var(--space-4))); margin-top: 8vh; padding: var(--space-5); max-height: 84vh; overflow: auto; }
  h2 { font-size: var(--step-1); margin: 0 0 var(--space-3); }
  form, .state { display: flex; flex-direction: column; gap: var(--space-3); }
  p { margin: 0; }
  fieldset { border: 0; padding: 0; margin: 0; display: flex; flex-direction: column; gap: var(--space-2); }
  legend { padding: 0; margin-bottom: var(--space-1); }
  .add { display: grid; grid-template-columns: 1fr 1fr auto; gap: var(--space-2); }
  .examples { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-2); max-height: 16rem; overflow: auto; }
  .examples label { display: flex; gap: var(--space-2); align-items: flex-start; cursor: pointer; }
  .examples input { margin-top: 3px; }
  .good { display: block; color: var(--text-muted); }
  .badge { margin-left: 4px; padding: 0 6px; border-radius: 999px; background: var(--surface-2, var(--border)); color: var(--text-muted); }
  .keep { display: flex; gap: var(--space-2); align-items: center; }
  .keep code { overflow-wrap: anywhere; }
  .cost { color: var(--text-muted); }
  .warn { color: var(--danger, var(--text)); }
  .changes { margin: 0; padding-left: var(--space-4); display: flex; flex-direction: column; gap: var(--space-1); }
  .changes .faint { display: block; }
  .recent summary { cursor: pointer; color: var(--text-muted); }
  .recent ul { margin: var(--space-1) 0 0; padding-left: var(--space-4); }
  .dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; background: var(--accent); margin-right: 4px; animation: pulse 1.2s ease-in-out infinite; }
  @keyframes pulse { 50% { opacity: 0.3; } }
  @media (prefers-reduced-motion: reduce) { .dot { animation: none; } }
  .actions { display: flex; justify-content: flex-end; gap: var(--space-2); flex-wrap: wrap; }
  @media (max-width: 30rem) { .add { grid-template-columns: 1fr; } }
</style>
