<script lang="ts">
  import { untrack } from 'svelte';
  import { api } from '$lib/api';
  import { dateTime } from '$lib/time';
  import { docHref } from '$lib/address';
  import { ask } from '$lib/confirm.svelte';
  import { renderMarkdown } from '$lib/markdown';
  import { spent, tokens } from '$lib/money';
  import { palette } from '$lib/palette-store.svelte';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type Automation, type RunAction, type TryOutcome, type TryResult } from '$lib/types';

  /** What an automation would do, before it does anything: its saved script
   *  run by hand as a dry run -- on a page, on every page already in its
   *  scope, or as a tick -- with every action it proposes checked the way a
   *  real run checks it. Nothing changes and nothing is recorded, so it can
   *  be tried as often as it takes, switched on or off.
   *
   *  Then, if the person wants it, done for real on the pages the try said it
   *  would change, and on no others: an event automation acts only on what
   *  happens after it is switched on, so this is how what was already there
   *  is caught up. onran says a real run was recorded.
   *
   *  An agent, whose script asks a model, can be previewed too (adr/0026):
   *  its sources are read and its asks made for real, and what the model
   *  wrote is shown here and written nowhere. That is how a report is
   *  approved before the agent is switched on.
   *
   *  One that listens to an incoming connection (adr/0027) is tried on the
   *  latest request its connection took, or on a body pasted here. */
  let { automation: a, onran }: { automation: Automation; onran?: () => void } = $props();

  type Body = { document?: string; documents?: string[]; all_in_scope?: boolean; request?: unknown; answer?: unknown; then?: unknown; later?: boolean };
  type Mode = 'try' | 'real' | 'preview';

  /** Which of its triggers the script is told fired. */
  let event = $state(untrack(() => a.triggers[0] ?? ''));
  let busy = $state(false);
  let mode = $state<Mode>('try');
  let error = $state<string | null>(null);
  let result = $state<TryResult | null>(null);
  /** What was tried, so the answer can say it and the next page can follow. */
  let tried = $state<{ body: Body; what: string; offset: number } | null>(null);
  let showAll = $state(false);
  /** A body to try an incoming automation on, as JSON. */
  let pasted = $state('');
  let pasting = $state(false);
  /** A call's answer, and its then, to try a next step on (adr/0030). */
  let answering = $state(false);
  let answerText = $state('{ "status": 200, "data": {} }');
  let thenText = $state('{}');
  const takesAnswers = $derived(/\bthen\s*:/.test(a.script) || /call\.answered/.test(a.script));
  /** A script that asks for later steps is tried as one come due (adr/0031). */
  const asksLater = $derived(/actions\s*\.\s*later\s*\(/.test(a.script));
  let latering = $state(false);
  let laterThen = $state('{}');
  function onLater() {
    let then: unknown;
    try {
      then = laterThen.trim() ? JSON.parse(laterThen) : null;
    } catch {
      error = 'Its then is JSON.';
      return;
    }
    run({ later: true, then }, 'as a later step come due', 0, 'try');
  }

  function onAnswer(how: Mode) {
    let answer: unknown, then: unknown;
    try {
      answer = JSON.parse(answerText);
      then = thenText.trim() ? JSON.parse(thenText) : null;
    } catch {
      error = 'The answer and its then are JSON.';
      return;
    }
    run({ answer, then }, 'on the answer given', 0, how);
  }

  function onPasted(how: Mode) {
    let body: unknown;
    try {
      body = JSON.parse(pasted);
    } catch {
      error = 'What you paste is the body an app would send, as JSON.';
      return;
    }
    run({ request: body }, 'on the request you pasted', 0, how);
  }

  const SHOWN = 50;
  const scoped = $derived(Boolean(a.scope?.space || a.scope?.path_prefix || a.scope?.tags?.length));

  async function run(body: Body, what: string, offset = 0, how: Mode = 'try') {
    const real = how === 'real';
    busy = true;
    mode = how;
    error = null;
    try {
      const r = await api.runAutomation(a.id, {
        ...body, ...(how === 'preview' ? { preview: true } : { dry_run: !real }),
        event: a.kind === 'event' ? event : undefined, offset: offset || undefined,
      });
      result = r;
      tried = { body, what, offset };
      showAll = false;
      if (real) onran?.();
    } catch (err) {
      result = null;
      error = err instanceof ApiError ? err.message : real ? 'Could not run it.' : how === 'preview' ? 'Could not preview it.' : 'Could not try it.';
    } finally {
      busy = false;
    }
  }

  /** The pages a real run would change: it ran cleanly there and proposed
   *  something that would apply. Not the ones where everything is already so
   *  or would be refused -- a run that changes nothing is no use, and five of
   *  them in a row would switch the automation off. */
  const ready = $derived(
    result?.dry_run ? result.runs.filter((o) => o.document && o.status === 'ok' && o.actions.some((x) => x.would_apply)) : [],
  );

  /** What the real run will do, one line per kind of change, counted. */
  function plan(): string[] {
    const lines = new Map<string, number>();
    for (const o of ready) {
      for (const act of o.actions) {
        if (!act.would_apply) continue;
        const line = planLine(act);
        lines.set(line, (lines.get(line) ?? 0) + 1);
      }
    }
    return [...lines].map(([line, n]) =>
      line.startsWith('Tell ')
        ? `${line}: ${n} message${n === 1 ? '' : 's'}`
        : line.startsWith('Post ')
          ? `${line}: ${n} post${n === 1 ? '' : 's'}`
          : line.startsWith('Email ')
            ? `${line}: ${n} time${n === 1 ? '' : 's'}`
            : `${line}: ${n} page${n === 1 ? '' : 's'}`,
    );
  }

  function planLine(act: RunAction): string {
    switch (act.type) {
      case 'share': return `Share with ${act.principal} (${act.permission ?? 'read'})`;
      case 'unshare': return `Stop sharing with ${act.principal}`;
      case 'add_tag': return `Tag “${act.tag}”`;
      case 'remove_tag': return `Untag “${act.tag}”`;
      case 'notify': return `Tell ${who(act.principal)}`;
      case 'suggest_link': return 'Suggest a link';
      case 'suggest_edit': return `Suggest a change to ${act.document}`;
      case 'mark_outdated': return `Mark ${act.document || 'the page'} outdated`;
      case 'post': return `Post to ${act.target}`;
      case 'call': return `Call ${callOf(act)}`;
      case 'import': return `Import from ${importOf(act)}`;
      case 'remember': return act.payload === null ? `Forget ${act.target}` : `Remember ${act.target}`;
      case 'add': return `Add ${act.payload} to ${act.target}`;
      case 'later': return `Run again later, ${laterOf(act)}`;
      case 'email': return `Email ${who(act.principal)} “${act.subject}”`;
      case 'write': return `Write ${act.document}`;
      case 'ask': return `Ask its model to write ${act.document}`;
      default: return act.type;
    }
  }

  async function runForReal() {
    if (!result) return;
    const pages = ready.length === 1 ? `“${ready[0].title ?? ready[0].document}”` : `these ${ready.length} pages`;
    const left = result.runs.length - ready.length;
    const ok = await ask({
      title: `Run “${a.name}” on ${ready.length === 1 ? 'a page' : `${ready.length} pages`}?`,
      body: [
        `On ${pages}, as ${result.event}, it will:`,
        ...plan().map((line) => `• ${line}`),
        '',
        left > 0
          ? `It leaves out the ${left} other page${left === 1 ? '' : 's'} tried, where it would change nothing, and skips anything already so or refused.`
          : 'It skips anything already so or refused.',
        'Each page is a run of its own, recorded under Recent runs.',
      ].join('\n'),
      confirmLabel: ready.length === 1 ? 'Run it on that page' : `Run it on ${ready.length} pages`,
    });
    if (!ok) return;
    // As the trigger it was tried as, whatever the menu says now.
    event = result.event;
    const n = ready.length;
    await run({ documents: ready.map((o) => o.document!) }, `on ${n === 1 ? `“${ready[0].title ?? ready[0].document}”` : `${n} pages`}`, 0, 'real');
    if (result && !result.dry_run) toast.success(`Ran ${a.name} on ${n === 1 ? 'a page' : `${n} pages`}`);
  }

  async function onPage(how: Mode = 'try') {
    const row = how === 'preview'
      ? await palette.pick({ title: 'Preview it on a page', find: 'Find a page to preview it on' })
      : await palette.pick({ title: 'Try it on a page', find: 'Find a page to try it on' });
    if (row) await run({ document: row.address }, `on “${row.title}”`, 0, how);
  }

  /** Each action's verdict: what a real run would do with it, or did. */
  function verdict(act: RunAction): 'would' | 'done' | 'already' | 'refused' {
    if (act.would_apply) return 'would';
    if (act.applied) return 'done';
    return act.unchanged ? 'already' : 'refused';
  }
  const verdictWords = { would: 'would do', done: 'done', already: 'already so', refused: 'refused' };

  function describe(act: RunAction): string {
    const on = act.document ? ` on ${act.document}` : '';
    switch (act.type) {
      case 'share': return `share with ${act.principal} (${act.permission ?? 'read'})${on}`;
      case 'unshare': return `stop sharing with ${act.principal}${on}`;
      case 'add_tag': return `tag ${act.tag}${on}`;
      case 'remove_tag': return `untag ${act.tag}${on}`;
      case 'notify': return `tell ${who(act.principal)}: “${act.message}”`;
      case 'suggest_link': return `suggest a link to ${act.target}${on}`;
      case 'suggest_edit': return `suggest a change to ${act.document}: “${act.rationale ?? ''}”`;
      case 'mark_outdated': return `mark ${act.document || 'the page'} outdated: “${act.rationale ?? ''}”`;
      case 'post': return `post to ${act.target}`;
      case 'call': return `call ${callOf(act)}`;
      case 'import': return `import from ${importOf(act)}`;
      case 'remember': return act.payload === null ? `forget ${act.target}` : `remember ${act.target} = ${JSON.stringify(act.payload)}`;
      case 'add': return `add ${act.payload} to ${act.target}`;
      case 'later': return `run again later, ${laterOf(act)}`;
      case 'email': return `email ${who(act.principal)}: “${act.subject}”`;
      case 'write': return `write ${act.document}${act.title ? ` “${act.title}”` : ''}`;
      case 'ask': return `ask its model to write ${act.document}${act.title ? ` “${act.title}”` : ''}`;
      default: return act.type + on;
    }
  }

  const all = $derived(result?.runs ?? []);
  /** Pages it would do something on, or fail on, or log for: the ones worth
   *  reading. The rest are counted. */
  const notable = $derived(all.filter((o) => o.actions.length > 0 || o.error || o.logs || o.reads?.length));
  const quiet = $derived(all.length - notable.length);
  const failed = $derived(all.filter((o) => o.status !== 'ok').length);
  const counts = $derived.by(() => {
    const c = { would: 0, done: 0, already: 0, refused: 0 };
    for (const o of all) for (const act of o.actions) c[verdict(act)]++;
    return c;
  });

  const summary = $derived.by(() => {
    if (!result || !tried) return '';
    const parts: string[] = [];
    if (counts.would) parts.push(`${counts.would} action${counts.would === 1 ? '' : 's'} it would do`);
    if (counts.done) parts.push(`${counts.done} action${counts.done === 1 ? '' : 's'} done`);
    if (counts.already) parts.push(`${counts.already} already so`);
    if (counts.refused) parts.push(`${counts.refused} refused`);
    if (failed) parts.push(`${failed === 1 && all.length === 1 ? 'it fails' : `fails on ${failed}`}`);
    const pages = `${all.length} page${all.length === 1 ? '' : 's'}`;
    const what = tried.body.all_in_scope
      ? `on ${tried.offset ? `the next ${pages}` : pages} in its scope`
      : tried.what;
    const as = a.kind === 'event' ? ` as ${result.event}` : '';
    const verb = result.preview ? 'Previewed' : result.dry_run ? 'Tried' : 'Ran';
    return `${verb} ${what}${as}: ${parts.length ? parts.join(', ') : 'it proposes nothing'}.`;
  });

  const label = (o: TryOutcome) =>
    o.title ?? o.document ??
    (result?.event === 'call.answered' ? 'The answer' : result?.event === 'later' ? 'The later step' : a.kind === 'incoming' ? 'The request' : 'The tick');
  /** A later step (adr/0031), as a try names it: when, and under what key. */
  const laterOf = (act: RunAction) => {
    const l = (act.payload ?? {}) as { due?: string; key?: string };
    return `${l.due ? dateTime(l.due) : act.target}${l.key ? ` (key ${l.key})` : ''}`;
  };
  /** A call to an API (adr/0028), as a try names it: its method, connection and path. */
  const callOf = (act: RunAction) => {
    const c = (act.payload ?? {}) as { method?: string; path?: string; then?: unknown };
    return `${c.method ?? ''} ${act.target}${c.path ?? ''}${c.then !== undefined ? ', then its answer runs the next step' : ''}`.trim();
  };
  /** An import (adr/0055): from where, into which raw folder. */
  const importOf = (act: RunAction) => {
    const c = (act.payload ?? {}) as { path?: string; into?: string; then?: unknown };
    return `${act.target}${c.path ?? ''} as a recording in raw:${c.into || 'this month'}${c.then !== undefined ? ', then its page runs the next step' : ''}`;
  };
  /** "me" in a script is its owner: the person reading this. */
  const who = (principal?: string) => (principal === 'me' ? 'you' : principal);
</script>

<div class="try">
  <p class="faint small">
    Runs the saved script and checks each thing it proposes against what you may do. Nothing changes
    and nothing is recorded, unless you then run it for real.
  </p>

  <div class="controls">
    {#if a.kind === 'event'}
      {#if a.triggers.length > 1}
        <label class="small">As if
          <select class="input" bind:value={event} disabled={busy}>
            {#each a.triggers as t (t)}<option value={t}>{t}</option>{/each}
          </select>
          fired</label>
      {/if}
      <button class="btn btn-primary" onclick={() => onPage()} disabled={busy}>Try it on a page…</button>
      <button class="btn" onclick={() => run({ all_in_scope: true }, 'on every page in its scope')} disabled={busy}>
        Try it on every page in its scope
      </button>
    {:else if a.kind === 'incoming'}
      <button class="btn btn-primary" onclick={() => run({}, 'on the latest request')} disabled={busy}>Try it on the latest request</button>
      <button class="btn" onclick={() => (pasting = !pasting)} aria-expanded={pasting} disabled={busy}>Try it on a request you paste…</button>
    {:else}
      <button class="btn btn-primary" onclick={() => run({}, 'as a tick')} disabled={busy}>Try a tick</button>
    {/if}
    {#if takesAnswers}
      <button class="btn" onclick={() => (answering = !answering)} aria-expanded={answering} disabled={busy}>Try it on an answer…</button>
    {/if}
    {#if asksLater}
      <button class="btn" onclick={() => (latering = !latering)} aria-expanded={latering} disabled={busy}>Try it later…</button>
    {/if}
    {#if a.asks_model}
      {#if a.kind === 'event'}
        <button class="btn" onclick={() => onPage('preview')} disabled={busy}>Preview on a page…</button>
      {:else if a.kind === 'incoming'}
        <button class="btn" onclick={() => run({}, 'on the latest request', 0, 'preview')} disabled={busy}>Preview on the latest request</button>
      {:else}
        <button class="btn" onclick={() => run({}, 'as a tick', 0, 'preview')} disabled={busy}>Preview with real data</button>
      {/if}
    {/if}
    {#if busy}
      <span class="faint small" role="status">{mode === 'preview' ? 'Reading its sources and asking its model… this can take a minute.' : mode === 'real' ? 'Running…' : 'Trying…'}</span>
    {/if}
  </div>
  {#if a.asks_model}
    <p class="faint small">
      A preview goes further than a try: it reads its sources and asks its model for real, and shows you what
      the model wrote, writing it nowhere. Its asks cost what any ask does.
    </p>
  {/if}
  {#if a.kind === 'event' && !scoped}
    <p class="faint small">It has no scope, so its scope is every page you can see.</p>
  {/if}
  {#if latering}
    <form class="paste" onsubmit={(e) => { e.preventDefault(); onLater(); }}>
      <label class="small" for="tried-later">What the step would be handed back, its <code>then</code></label>
      <textarea id="tried-later" class="input mono" rows="2" bind:value={laterThen}></textarea>
      <div class="paste-actions">
        <button class="btn btn-primary" type="submit" disabled={busy}>Try the later step</button>
      </div>
    </form>
  {/if}
  {#if answering}
    <form class="paste" onsubmit={(e) => { e.preventDefault(); onAnswer('try'); }}>
      <label class="small" for="tried-answer">A call's answer, as its next step is given it</label>
      <textarea id="tried-answer" class="input mono" rows="3" bind:value={answerText}></textarea>
      <label class="small" for="tried-then">What the call asked to be handed back, its <code>then</code></label>
      <textarea id="tried-then" class="input mono" rows="2" bind:value={thenText}></textarea>
      <div class="paste-actions">
        <button class="btn btn-primary" type="submit" disabled={busy}>Try the next step</button>
      </div>
    </form>
  {/if}
  {#if a.kind === 'incoming' && pasting}
    <form class="paste" onsubmit={(e) => { e.preventDefault(); onPasted('try'); }}>
      <label class="small" for="pasted-request">The body an app would send, as JSON</label>
      <textarea id="pasted-request" class="input mono" rows="5" bind:value={pasted} placeholder={'{"company": "Acme"}'}></textarea>
      <div class="paste-actions">
        <button class="btn btn-primary" type="submit" disabled={busy || !pasted.trim()}>Try it on this</button>
        {#if a.asks_model}
          <button class="btn" type="button" onclick={() => onPasted('preview')} disabled={busy || !pasted.trim()}>Preview on this</button>
        {/if}
      </div>
    </form>
  {/if}

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  <div aria-live="polite">
    {#if result && tried}
      <p class="summary">{summary}</p>
      {#if ready.length > 0}
        <div class="for-real">
          <button class="btn" onclick={runForReal} disabled={busy}>
            {ready.length === 1 ? 'Run it on the page it would change…' : `Run it on the ${ready.length} pages it would change…`}
          </button>
          <span class="faint small">Does it for real there, and nowhere else.</span>
        </div>
      {/if}
      {#if notable.length > 0}
        <ul class="outcomes">
          {#each showAll ? notable : notable.slice(0, SHOWN) as o, i (o.document ?? i)}
            <li>
              {#if o.document}
                <a href={docHref(o.document)}>{label(o)}</a>
              {:else}
                <span>{label(o)}</span>
              {/if}
              {#if o.error}
                <p class="verdict failed small">{o.status}: {o.error}</p>
              {/if}
              {#if o.actions.length > 0}
                <ul class="actions">
                  {#each o.actions as act, j (j)}
                    <li class="small">
                      <span class="verdict {verdict(act)}">{verdictWords[verdict(act)]}</span>
                      {describe(act)}
                      {#if act.delivery}<span class="faint">— {act.delivery.status}, sent after the run</span>{/if}
                      {#if act.reason}<span class="faint">— {act.reason}</span>{/if}
                      {#if act.answer}
                        {@const ans = act.answer}
                        <div class="answer" data-testid="preview-answer">
                          <p class="small faint">
                            {ans.page ? 'What the model wrote, written nowhere' : 'The model wrote nothing'} ·
                            <span class="mono">{ans.model}</span> · {tokens(ans.tokens_in)} in, {tokens(ans.tokens_out)} out · {spent(ans.cost_micros)}
                          </p>
                          {#if ans.page}
                            <div class="prose">{@html renderMarkdown(ans.page, act.document ?? 'output:preview', { noRemoteLoads: true }).html}</div>
                          {:else}
                            <p class="verdict failed small">{ans.error}</p>
                          {/if}
                        </div>
                      {/if}
                      {#if act.type === 'call' && act.payload !== undefined}
                        {@const c = act.payload as { headers?: Record<string, string>; body?: unknown; form?: boolean }}
                        <details>
                          <summary class="small muted">What it sends{c.form ? ', as a form' : ''}</summary>
                          <pre class="logs">{JSON.stringify({ headers: c.headers, body: c.body }, null, 2)}</pre>
                        </details>
                      {:else if act.type === 'suggest_edit' && (act.payload as { diff?: string } | undefined)?.diff}
                        <details>
                          <summary class="small muted">The change, as its editors will see it</summary>
                          <pre class="logs">{(act.payload as { diff: string }).diff}</pre>
                        </details>
                      {:else if act.type === 'post' && act.payload !== undefined}
                        <details>
                          <summary class="small muted">What it sends</summary>
                          <pre class="logs">{JSON.stringify(act.payload, null, 2)}</pre>
                        </details>
                      {:else if act.type === 'email' && act.body !== undefined}
                        {@const to = (act.payload as { to?: string[] } | undefined)?.to ?? []}
                        <details>
                          <summary class="small muted">What it sends{to.length ? `, to ${to.length} ${to.length === 1 ? 'person' : 'people'}` : ''}</summary>
                          {#if to.length}<p class="small faint">{to.join(', ')}</p>{/if}
                          <pre class="logs">{act.body}</pre>
                        </details>
                      {/if}
                    </li>
                  {/each}
                </ul>
              {:else if !o.error}
                <p class="faint small">Proposes nothing.</p>
              {/if}
              {#if o.reads?.length}
                <!-- A try reads nothing: it says which source each input
                     would read (adr/0025). A preview read them. -->
                <ul class="reads">
                  {#each o.reads as r (r.input)}
                    <li class="small faint">
                      {#if r.input === 'event.request'}
                        <!-- What another app sent, which the script was given (adr/0027). -->
                        event.request: {r.bytes < 1024 ? `${r.bytes} bytes` : `${Math.round(r.bytes / 1024)} KB`} sent to {r.connection}
                      {:else}
                        inputs.{r.input}: {r.error ?? (result.preview ? `${r.connection} answered ${Math.max(1, Math.round(r.bytes / 1024))} KB` : `read ${r.connection}`)}
                      {/if}
                    </li>
                  {/each}
                </ul>
              {/if}
              {#if o.logs}
                <details>
                  <summary class="small muted">Log</summary>
                  <pre class="logs">{o.logs}</pre>
                </details>
              {/if}
            </li>
          {/each}
        </ul>
        {#if !showAll && notable.length > SHOWN}
          <button class="btn small" onclick={() => (showAll = true)}>Show all {notable.length}</button>
        {/if}
      {/if}
      {#if quiet > 0 && all.length > 1}
        <p class="faint small">On {quiet} other page{quiet === 1 ? '' : 's'} it proposes nothing.</p>
      {/if}
      {#if result.more}
        <p class="faint small">
          Its scope holds more pages than one try goes through.
          <button class="btn small" disabled={busy}
            onclick={() => tried && run(tried.body, tried.what, result!.next_offset)}>Try the next ones</button>
        </p>
      {/if}
    {/if}
  </div>
</div>

<style>
  .try { display: flex; flex-direction: column; gap: var(--space-3); }
  .try > p, .try p { margin: 0; }
  .controls { display: flex; gap: var(--space-2); align-items: center; flex-wrap: wrap; }
  .controls label { display: inline-flex; gap: var(--space-2); align-items: center; }
  .controls select { width: auto; }
  .summary { font-weight: 500; }
  .for-real { display: flex; gap: var(--space-2); align-items: center; flex-wrap: wrap; }
  .outcomes { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; }
  .outcomes > li { display: flex; flex-direction: column; gap: var(--space-1); padding: var(--space-2) 0; border-top: 1px solid var(--border); overflow-wrap: anywhere; }
  .outcomes > li:first-child { border-top: 0; }
  .actions { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 0.2rem; }
  .verdict { font-size: 0.75rem; border-radius: 4px; padding: 0.05rem 0.35rem; margin-right: 0.3rem; white-space: nowrap; }
  .verdict.would { background: var(--accent-bg); color: var(--accent); }
  .verdict.already { background: var(--bg-code); color: var(--text-muted); }
  .verdict.refused { background: var(--warn-bg); color: var(--warn); }
  .verdict.failed { background: var(--danger-bg); color: var(--danger); padding: var(--space-1) var(--space-2); white-space: normal; }
  .reads { list-style: none; margin: var(--space-1) 0 0; padding: 0; }
  .answer { margin: var(--space-2) 0 var(--space-1); padding: var(--space-3); border: 1px solid var(--border); border-radius: var(--radius); background: var(--bg-raised); display: flex; flex-direction: column; gap: var(--space-2); }
  .answer .prose { max-height: 32rem; overflow: auto; }
  .logs { margin: var(--space-1) 0 0; padding: var(--space-2); background: var(--bg-code); border: 1px solid var(--border); border-radius: var(--radius); font-size: var(--step--1); white-space: pre-wrap; max-height: 12rem; overflow: auto; }
  .paste { display: flex; flex-direction: column; gap: var(--space-2); }
  .paste-actions { display: flex; gap: var(--space-2); }
</style>
