<script lang="ts">
  import { api } from '$lib/api';
  import Loading from '$lib/Loading.svelte';
  import { dateTime, relativeTime } from '$lib/time';
  import type { Automation, AutomationRun } from '$lib/types';

  /** What an automation has actually done: each run, and inside it the
   *  actions it proposed, which were applied, and why any were refused. A
   *  refused action is the usual reason a script "does nothing". */
  let { automation }: { automation: Automation } = $props();

  const steps = [20, 50, 100, 200];
  let limit = $state(20);
  let runs = $state<AutomationRun[] | null>(null);
  let error = $state<string | null>(null);
  let open = $state<string | null>(null);

  $effect(() => {
    const id = automation.id;
    const n = limit;
    api
      .automationRuns(id, n)
      .then((r) => (runs = r.runs))
      .catch((err) => {
        error = err instanceof Error ? err.message : String(err);
        runs = [];
      });
  });

  // An action whose effect already held -- a share with someone who has it --
  // was not applied and was not refused either.
  const refused = (run: AutomationRun) => run.actions.filter((a) => !a.applied && !a.unchanged);
  const target = (a: AutomationRun['actions'][number]) => {
    if (a.type === 'call') {
      // A call to an API (adr/0028): its method, connection and path.
      const c = (a.payload ?? {}) as { method?: string; path?: string };
      return `${c.method ?? ''} ${a.target}${c.path ?? ''}`.trim();
    }
    if (a.type === 'import') {
      // A file fetched from a connection, kept as a recording (adr/0055).
      const c = (a.payload ?? {}) as { path?: string; into?: string };
      return `GET ${a.target}${c.path ?? ''}${c.into ? ` → raw:${c.into}` : ''}`;
    }
    return [a.document, a.title, a.principal, a.permission, a.tag, a.message, a.target, a.subject].filter(Boolean).join(' · ');
  };
  /** A post, email or ask applied is only queued: what became of it is its delivery. */
  const applied = (a: AutomationRun['actions'][number]) =>
    a.applied ? (a.delivery ? a.delivery.status : 'yes') : a.unchanged ? 'already so' : 'no';
  const undelivered = (run: AutomationRun) => run.actions.filter((a) => a.delivery?.status === 'failed');
</script>

{#if error}
  <p class="notice notice-error" role="alert">{error}</p>
{/if}

{#if !runs}
  <Loading />
{:else if runs.length === 0}
  <p class="faint small">It has not run yet.</p>
{:else}
  <div class="table-wrap">
    <table class="table">
      <thead>
        <tr>
          <th scope="col">Status</th>
          <th scope="col">When</th>
          <th scope="col" class="num">Took</th>
          <th scope="col" class="num">Reads</th>
          <th scope="col">Result</th>
          <th scope="col"><span class="sr-only">Details</span></th>
        </tr>
      </thead>
      <tbody>
        {#each runs as run (run.id)}
          <tr>
            <!-- A run that ended "ok" with actions refused did not do what it
                 was written to: shown as a warning, not as success. -->
            <td>
              {#if run.status === 'ok' && refused(run).length > 0}
                <span class="status status-refused" title="It ran, but CoDNA refused some of what it proposed">refused</span>
              {:else if run.status === 'ok' && undelivered(run).length > 0}
                <span class="status status-refused" title="It ran, but a post, email or ask it made did not get through">not delivered</span>
              {:else}
                <span class="status status-{run.status}">{run.status}</span>
              {/if}
            </td>
            <td class="faint small"><time datetime={run.created_at} title={dateTime(run.created_at)}>{relativeTime(run.created_at)}</time></td>
            <td class="faint small num">{run.duration_ms} ms</td>
            <td class="faint small num">{run.reads}</td>
            <td>
              {#if run.error}
                <span class="small">{run.error}</span>
              {:else if undelivered(run).length > 0}
                <!-- Applied, and then not delivered: the post, email or ask did not get through. -->
                <span class="small">{undelivered(run).length} not delivered: {undelivered(run)[0].delivery?.error}</span>
              {:else if refused(run).length > 0}
                <!-- The reason a script appears to work and changes nothing. -->
                <span class="small">{refused(run).length} action(s) refused: {refused(run)[0].reason}</span>
              {:else if run.actions.length > 0}
                <span class="small faint">{run.actions.map((x) => x.type).join(', ')}</span>
              {:else}
                <span class="small faint">no actions</span>
              {/if}
              {#if run.limit_hit}<span class="small"> · hit the {run.limit_hit} limit</span>{/if}
            </td>
            <td class="actions">
              <button class="btn small" aria-expanded={open === run.id} aria-controls="run-{run.id}" onclick={() => (open = open === run.id ? null : run.id)}>
                {open === run.id ? 'Hide' : 'Details'}
              </button>
            </td>
          </tr>
          {#if open === run.id}
            <tr class="detail-row">
              <td colspan="6">
                <div class="detail" id="run-{run.id}">
                  {#if run.actions.length}
                    <table class="table inner">
                      <thead>
                        <tr><th scope="col">Action</th><th scope="col">Target</th><th scope="col">Applied</th><th scope="col">Reason</th></tr>
                      </thead>
                      <tbody>
                        {#each run.actions as a, i (i)}
                          <tr>
                            <td class="small">{a.type}</td>
                            <td class="small mono">{target(a)}</td>
                            <td class="small">{applied(a)}</td>
                            <td class="small">
                              {#if a.delivery?.link}
                                <a href={a.delivery.link} target="_blank" rel="noopener noreferrer">The run it started</a>
                              {:else if a.type === 'import' && a.delivery?.page}
                                <!-- What an import brought, as a recording (adr/0055). -->
                                <a href="/d/{a.delivery.page}">The recording it made</a>{#if a.delivery.bytes}<span class="faint"> · {(a.delivery.bytes / 1048576).toFixed(1)} MB</span>{/if}{#if a.delivery.took_ms}<span class="faint"> · {(a.delivery.took_ms / 1000).toFixed(1)} s</span>{/if}
                                {#if a.delivery.next_run}<span class="faint"> · it ran the next step</span>{:else if a.delivery.next_note}<span class="faint"> · {a.delivery.next_note}</span>{/if}
                              {:else if a.delivery?.page}
                                <!-- An ask's answer, and what it cost at list price (adr/0026). -->
                                <a href="/d/{a.delivery.page}">The page it wrote</a>{#if a.delivery.cost_micros}<span class="faint"> · ${(a.delivery.cost_micros / 1e6).toFixed(4)}</span>{/if}
                              {:else if a.type === 'call' && a.delivery?.answer_status}
                                {#if a.delivery.error}<span class="refused">{a.delivery.error}</span>{:else}It answered {a.delivery.answer_status}{/if}{#if a.delivery.took_ms}<span class="faint"> · {a.delivery.took_ms} ms</span>{/if}
                                {#if a.delivery.next_run}<span class="faint"> · its answer ran the next step</span>{:else if a.delivery.next_note}<span class="faint"> · {a.delivery.next_note}</span>{/if}
                                {#if a.delivery.answer}
                                  <details>
                                    <summary class="faint">What it answered</summary>
                                    <pre class="logs">{a.delivery.answer}</pre>
                                  </details>
                                {/if}
                                {#each a.delivery.links ?? [] as l, k (k)}
                                  <!-- A media link it carried (adr/0055): to what, until when, and each use. -->
                                  <details>
                                    <summary class="faint">A link to <span class="mono">{l.page || 'a page since deleted'}</span>, until {new Date(l.expires).toLocaleTimeString()}: used {l.uses} {l.uses === 1 ? 'time' : 'times'}</summary>
                                    {#if l.latest?.length}
                                      <ul class="inputs">
                                        {#each l.latest as u, m (m)}
                                          <li class="small">{new Date(u.at).toLocaleString()} · {u.status}{u.range ? ` · ${u.range}` : ''}{u.address ? ` · from ${u.address}` : ''}</li>
                                        {/each}
                                      </ul>
                                    {/if}
                                  </details>
                                {/each}
                              {:else}
                                {a.reason ?? a.delivery?.error ?? ''}
                              {/if}
                            </td>
                          </tr>
                        {/each}
                      </tbody>
                    </table>
                  {:else}
                    <p class="faint small">No actions were proposed.</p>
                  {/if}
                  {#if run.inputs?.length}
                    <!-- What its sources answered, so a wrong report can be
                         traced to the data it was given (adr/0025). -->
                    <p class="small muted">{['event.request', 'event.answer', 'event.later'].includes(run.inputs[0]?.input ?? '') ? 'What it was given' : 'Read before the run'}</p>
                    <ul class="inputs">
                      {#each run.inputs as input (input.input)}
                        <li class="small">
                          {#if input.input === 'event.request'}
                            <span class="mono">event.request</span>, sent to <span class="mono">{input.connection}</span>:
                          {:else if input.input === 'event.later'}
                            <!-- A step an earlier run asked for later (adr/0031). -->
                            <span class="mono">event.then</span>, asked for by an earlier run{input.due ? `, due ${input.due}` : ''}:
                          {:else if input.input === 'event.answer'}
                            <!-- A call's answer, which ran this step (adr/0030). -->
                            <span class="mono">event.answer</span> to an earlier run's call to <span class="mono">{input.connection}</span>:
                          {:else}
                            <span class="mono">inputs.{input.input}</span> from <span class="mono">{input.connection}</span>:
                          {/if}
                          {#if input.error}
                            <span class="refused">{input.error}</span>
                          {:else}
                            {input.bytes.toLocaleString()} bytes{input.truncated ? ', cut at the row limit' : ''}{input.took_ms ? ` in ${input.took_ms} ms` : ''}
                            <details>
                              <summary class="faint">{input.input === 'event.request' ? 'What was sent' : 'What it answered'}{input.answer_cut ? ' (the first 64 KB)' : ''}</summary>
                              <pre class="logs">{typeof input.answer === 'string' ? input.answer : JSON.stringify(input.answer, null, 2)}</pre>
                            </details>
                          {/if}
                        </li>
                      {/each}
                    </ul>
                  {/if}
                  {#if run.state && Object.keys(run.state).length}
                    <!-- What the automation kept when this run started (adr/0029). -->
                    <details>
                      <summary class="small muted">What it kept when it started</summary>
                      <pre class="logs">{JSON.stringify(run.state, null, 2)}</pre>
                    </details>
                  {/if}
                  {#if run.logs}
                    <p class="small muted">Log</p>
                    <pre class="logs">{run.logs}</pre>
                  {/if}
                </div>
              </td>
            </tr>
          {/if}
        {/each}
      </tbody>
    </table>
  </div>
  {#if runs.length >= limit && limit < steps[steps.length - 1]}
    <button class="btn small" onclick={() => (limit = steps.find((s) => s > limit) ?? limit)}>Show more</button>
  {/if}
{/if}

<style>
  .inputs { list-style: none; margin: 0 0 var(--space-2); padding: 0; display: grid; gap: var(--space-1); }
  .inputs .refused { color: var(--danger); }
  .table td { vertical-align: top; font-size: var(--step--1); }
  .status { font-size: 0.75rem; border-radius: 4px; padding: 0.1rem 0.35rem; }
  .status-ok { background: var(--accent-bg); color: var(--accent); }
  .status-failed, .status-rejected { background: var(--danger-bg); color: var(--danger); }
  .status-refused { background: var(--warn-bg); color: var(--warn); }
  .status-timeout { background: var(--warn-bg); color: var(--warn); }
  .detail-row td { background: var(--bg-code); }
  .detail { display: flex; flex-direction: column; gap: var(--space-2); }
  .detail p { margin: 0; }
  .inner { background: transparent; }
  .mono { overflow-wrap: anywhere; }
  .logs { margin: 0; padding: var(--space-3); background: var(--bg-raised); border: 1px solid var(--border); border-radius: var(--radius); font-size: var(--step--1); white-space: pre-wrap; max-height: 16rem; overflow: auto; }
</style>
