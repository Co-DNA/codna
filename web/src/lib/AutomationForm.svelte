<script lang="ts">
  import { untrack } from 'svelte';
  import { api } from '$lib/api';
  import Editor from '$lib/Editor.svelte';
  import Field from '$lib/Field.svelte';
  import { SPACE_INFO, SPACE_ORDER } from '$lib/spaces';
  import TagInput from '$lib/TagInput.svelte';
  import { goto } from '$app/navigation';
  import { ask } from '$lib/confirm.svelte';
  import { toast } from '$lib/toast.svelte';
  import { asksModel, dollars, perMillion } from '$lib/money';
  import { ApiError, type Automation, type AutomationInput, type AutomationKind, type ModelChoices, type Reach } from '$lib/types';

  /** Writing an automation by hand, field for field what the server takes.
   *  Kind is fixed once registered: an event script and a scheduled one are
   *  called with different things, so changing it means a new script. */
  let {
    initial,
    triggers,
    agent = false,
    onsaved,
  }: { initial?: Automation; triggers: string[]; agent?: boolean; onsaved: (a: Automation) => void } = $props();

  // Read once: the form owns its fields from here on.
  const start = untrack(() => initial);
  const editing = Boolean(start);

  const DEFAULT_SCRIPT = `export default function ({ event, doc, actor, actions }) {
  // Propose what should happen; CoDNA checks each action against your permissions.
  actions.log('ran for ' + (doc ? doc.address : event.type));
}
`;

  let name = $state(start?.name ?? '');
  let description = $state(start?.description ?? '');
  // A new agent (adr/0026) starts each morning, asking its model for a report.
  const AGENT_SCRIPT = `export default function ({ event, codna, actions }) {
  // What to report on: pages you can read, or a source's data (export inputs).
  const runbooks = codna.find({ space: 'wiki', tags: ['runbook'], limit: 20 });
  const day = event.at.slice(0, 10);
  actions.ask('Write a short report on these runbooks: which look out of date, and why.\\n\\n' +
    runbooks.map((d) => d.address + ' (updated ' + d.updatedAt + ')').join('\\n'),
    { documents: runbooks.map((d) => d.address), into: 'output:reports/runbooks/' + day, title: 'Runbooks, ' + day });
}
`;
  // One that listens to an incoming connection (adr/0027) files what another
  // app sent.
  const INCOMING_SCRIPT = `export default function ({ event, actions }) {
  // What the app sent: event.request.body (JSON, or a form's fields), or .text.
  const body = event.request.body || {};
  actions.write({
    into: 'output:received/' + event.at.slice(0, 10) + '-' + event.id.slice(-8),
    title: 'From ' + event.request.from + ', ' + event.at.slice(0, 16).replace('T', ' '),
    content: Object.keys(body).map((k) => '- **' + k + ':** ' + JSON.stringify(body[k])).join('\\n') + '\\n',
  });
}
`;
  const startAgent = untrack(() => agent) && !start;
  let kind = $state<AutomationKind>(start?.kind ?? (startAgent ? 'schedule' : 'event'));
  let enabled = $state(start?.enabled ?? false);
  let chosen = $state<string[]>(start?.triggers ?? []);
  let space = $state(start?.scope?.space ?? '');
  let pathPrefix = $state(start?.scope?.path_prefix ?? '');
  let tags = $state<string[]>(start?.scope?.tags ?? []);
  // One page (adr/0055): kept by id, shown by its address once found.
  let scopePage = $state(start?.scope?.document ?? '');
  if (start?.scope?.document) {
    const id = start.scope.document;
    api.get(id).then((r) => { if (scopePage === id) scopePage = r.document.address; }).catch(() => {});
  }
  let schedule = $state(start?.schedule ?? (startAgent ? '0 8 * * 1-5' : ''));
  let timezone = $state(start?.timezone ?? (startAgent ? Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC' : 'UTC'));
  let script = $state(start?.script ?? (startAgent ? AGENT_SCRIPT : DEFAULT_SCRIPT));
  let from = $state(start?.from ?? '');
  // A new script for the kind chosen, while it is still the one a kind starts with.
  $effect(() => {
    if (editing) return;
    const k = kind;
    untrack(() => {
      if (k === 'incoming' && script === DEFAULT_SCRIPT) script = INCOMING_SCRIPT;
      if (k !== 'incoming' && script === INCOMING_SCRIPT) script = DEFAULT_SCRIPT;
    });
  });
  let busy = $state(false);
  let error = $state<string | null>(null);
  let reach = $state<Reach | null>(null);

  // Not an error to show if it fails: the contract above stands without it.
  api.automationReach().then((r) => (reach = r)).catch(() => {});
  const incomingOnes = $derived((reach?.connections ?? []).filter((c) => c.kind === 'incoming'));

  // The model its actions.ask goes to (docs/adr/0026): empty is the
  // instance's default. Offered once the instance asks models at all, or the
  // script asks one, or one is already chosen.
  let model = $state(start?.model ?? '');
  let models = $state<ModelChoices | null>(null);
  api.models().then((r) => (models = r.models)).catch(() => {});
  const asks = $derived(asksModel(script));
  const showModel = $derived(!!models && (models.on || asks || model !== ''));
  const priced = (ref: string) => {
    const p = models?.prices[ref];
    return p ? ` · ${perMillion(p.in)} / ${perMillion(p.out)} per million tokens` : ' · no price yet';
  };
  let errorField = $state<string | null>(null);

  const zones: string[] = typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : ['UTC'];

  function toggleTrigger(t: string) {
    chosen = chosen.includes(t) ? chosen.filter((x) => x !== t) : [...chosen, t];
  }

  /** Which field a server message is about, so it can sit beside it. */
  function fieldOf(message: string): string | null {
    const m = message.toLowerCase();
    if (/trigger/.test(m)) return 'triggers';
    if (/cron|schedule/.test(m)) return 'schedule';
    if (/from|incoming|connection/.test(m)) return 'from';
    if (/timezone/.test(m)) return 'timezone';
    if (/script/.test(m)) return 'script';
    if (/scope names|one page/.test(m)) return 'page';
    if (/space/.test(m)) return 'space';
    if (/model/.test(m)) return 'model';
    if (/name/.test(m)) return 'name';
    return null;
  }

  function fail(message: string) {
    error = message;
    errorField = fieldOf(message);
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    error = null;
    errorField = null;
    // The same checks the server makes, answered before a round trip.
    if (!name.trim()) return fail('An automation needs a name.');
    if (!script.trim()) return fail('An automation needs a script.');
    if (kind === 'event' && chosen.length === 0) return fail('An event automation needs at least one trigger.');
    if (kind === 'schedule' && !schedule.trim()) return fail("A scheduled automation needs a cron expression, for example '0 9 * * 1'.");
    if (kind === 'incoming' && !from) return fail('An incoming automation needs the connection it listens to.');

    const input: AutomationInput = {
      name: name.trim(), description: description.trim(), kind, enabled,
      triggers: kind === 'event' ? chosen : [],
      scope: kind === 'incoming'
        ? { space: '', path_prefix: '', tags: [] }
        : { space, path_prefix: pathPrefix.trim(), tags, document: kind === 'event' ? scopePage.trim() : '' },
      schedule: kind === 'schedule' ? schedule.trim() : '',
      timezone: kind === 'schedule' ? timezone.trim() || 'UTC' : '',
      script,
      // Sent only where it could be chosen: an update without it keeps it.
      ...(showModel ? { model } : {}),
      ...(kind === 'incoming' && from !== (start?.from ?? '') ? { from } : {}),
    };
    busy = true;
    try {
      const { automation } = editing && start
        ? await api.updateAutomation(start.id, input)
        : await api.createAutomation(input);
      toast.success(editing ? 'Saved' : `Registered ${automation.name}${automation.enabled ? '' : ', switched off: try it here, then switch it on'}`);
      onsaved(automation);
    } catch (err) {
      fail(err instanceof ApiError ? err.message : 'Could not save this automation.');
    } finally {
      busy = false;
    }
  }

  const errFor = (f: string) => (errorField === f ? error : null);

  async function remove() {
    if (!start) return;
    const ok = await ask({ title: `Delete “${start.name}”?`, body: 'Its run history goes with it.', confirmLabel: 'Delete', danger: true });
    if (!ok) return;
    busy = true;
    try {
      await api.deleteAutomation(start.id);
      toast.info(`Deleted ${start.name}`);
      await goto('/automations');
    } catch (err) {
      fail(err instanceof ApiError ? err.message : 'Could not delete this automation.');
    } finally {
      busy = false;
    }
  }
</script>

<form class="form" onsubmit={submit} novalidate>
  {#if error && !errorField}
    <p class="notice notice-error" role="alert">{error}</p>
  {/if}

  <Field label="Name" error={errFor('name')}>
    {#snippet children(a)}<input {...a} class="input" bind:value={name} required maxlength="200" />{/snippet}
  </Field>
  <Field label="Description" hint="What this does and why, for whoever reads it in six months." optional>
    {#snippet children(a)}<input {...a} class="input" bind:value={description} />{/snippet}
  </Field>

  <Field label="Kind" hint={editing ? 'Fixed once registered; a different kind is a different script.' : undefined}>
    {#snippet children(a)}
      <select {...a} class="input narrow" bind:value={kind} disabled={editing}>
        <option value="event">event — runs when something happens</option>
        <option value="schedule">schedule — runs on a timetable</option>
        <option value="incoming">incoming — runs when another app sends to it</option>
      </select>
    {/snippet}
  </Field>

  {#if kind === 'event'}
    <fieldset class="group" aria-describedby={errFor('triggers') ? 'triggers-error' : undefined}>
      <legend>Triggers</legend>
      <div class="checks">
        {#each triggers as t (t)}
          <label><input type="checkbox" checked={chosen.includes(t)} onchange={() => toggleTrigger(t)} /> <span class="mono small">{t}</span></label>
        {/each}
      </div>
      {#if errFor('triggers')}<p id="triggers-error" class="error small" role="alert">{errFor('triggers')}</p>{/if}
    </fieldset>
  {:else if kind === 'incoming'}
    <Field label="Listens to" error={errFor('from')}
      hint={incomingOnes.length
        ? 'The incoming connection whose requests it runs on. The script reads what was sent in event.request.'
        : undefined}>
      {#snippet children(a)}
        {#if incomingOnes.length === 0 && !from}
          <p class="small muted">
            You have no incoming connection to listen to yet. <a href="/connections">Make one on the Connections page</a>,
            and copy its address into the app that should send.
          </p>
        {:else}
          <select {...a} class="input narrow" bind:value={from}>
            <option value="" disabled>Choose a connection…</option>
            {#each incomingOnes as c (c.name)}
              <option value={c.name}>{c.name}{c.owner ? ` · ${c.owner}'s` : ''}{c.description ? ` · ${c.description}` : ''}</option>
            {/each}
            {#if from && !incomingOnes.some((c) => c.name === from)}
              <option value={from}>{from}</option>
            {/if}
          </select>
        {/if}
      {/snippet}
    </Field>
  {:else}
    <div class="row">
      <Field label="Schedule" hint="Five-field cron: '0 9 * * 1' is Mondays at nine." error={errFor('schedule')}>
        {#snippet children(a)}<input {...a} class="input mono" bind:value={schedule} placeholder="0 9 * * 1" />{/snippet}
      </Field>
      <Field label="Timezone" error={errFor('timezone')}>
        {#snippet children(a)}<input {...a} class="input" bind:value={timezone} list="tz-list" />{/snippet}
      </Field>
      <datalist id="tz-list">{#each zones as z (z)}<option value={z}></option>{/each}</datalist>
    </div>
  {/if}

  {#if kind !== 'incoming'}
  <fieldset class="group">
    <legend>Scope <span class="faint small">(optional; cheaper than checking inside the script)</span></legend>
    <div class="row">
      <Field label="Space" error={errFor('space')}>
        {#snippet children(a)}
          <select {...a} class="input narrow" bind:value={space}>
            <option value="">Any</option>
            {#each SPACE_ORDER as s (s)}<option value={s}>{SPACE_INFO[s].label}</option>{/each}
          </select>
        {/snippet}
      </Field>
      <Field label="Under folder" optional>
        {#snippet children(a)}<input {...a} class="input" bind:value={pathPrefix} placeholder="engineering/adr" />{/snippet}
      </Field>
    </div>
    <div class="tags">
      <span class="small muted">Only documents carrying all of these tags</span>
      <TagInput bind:tags label="Scope tags" placeholder="Add a tag…" />
    </div>
    {#if kind === 'event'}
      <Field label="Only this page" optional error={errFor('page')}
        hint="A dashboard, say: with state.changed it runs as soon as someone clicks in it.">
        {#snippet children(a)}<input {...a} class="input" bind:value={scopePage} placeholder="output:studio/requests" />{/snippet}
      </Field>
    {/if}
  </fieldset>
  {/if}

  {#if showModel && models}
    {@const m = models}
    <Field label="Model" error={errFor('model')}
      hint={m.on
        ? `What actions.ask in the script writes with. ${dollars(m.budget_left_cents)} is left of this month's budget, shared by everyone here.`
        : 'Asking a model is switched off here: until management switches it on, each ask is refused, saying so.'}>
      {#snippet children(a)}
        <select {...a} class="input narrow" bind:value={model}>
          <!-- Naming the default model is not the same as leaving it to the
               default: management may choose another default later. -->
          <option value="">Whichever is the default, now {m.default}</option>
          {#each m.allowed as ref (ref)}
            <option value={ref}>{ref}{priced(ref)}</option>
          {/each}
          {#if model && !m.allowed.includes(model)}
            <option value={model}>{model} · no longer allowed here</option>
          {/if}
        </select>
      {/snippet}
    </Field>
  {/if}

  <div class="script" class:invalid={Boolean(errFor('script'))}>
    <div class="script-head">
      <span class="label">Script</span>
      <details class="contract">
        <summary class="small">What the script is called with, and what it may do</summary>
        <pre class="small">{CONTRACT}</pre>
        <!-- What this instance lets a script reach, from its managers
             (docs/adr/0023): an agent is told the same by list_connections. -->
        {#if reach}
          {#if !reach.capabilities.connections}
            <p class="small muted">This instance has connections switched off: a script cannot post anywhere.</p>
          {:else if reach.connections.filter((c) => c.kind !== 'incoming').length === 0}
            <p class="small muted">Connections are on, and there are none yet that a script may post to or read.</p>
          {:else}
            <p class="small muted">Connections a script may post to or read:</p>
            <ul class="small reach">
              {#each reach.connections.filter((c) => c.kind !== 'incoming') as c (c.name)}
                <li>
                  <code>{c.call}</code>
                  <span class="faint">· posts to {c.host}{c.description ? ` · ${c.description}` : ''}</span>
                </li>
              {/each}
            </ul>
          {/if}
          {#if reach.capabilities.email}
            <p class="small muted">
              Email is on: <code>actions.email(principal, subject, body)</code> reaches members of this instance, at most
              100 a day.
            </p>
          {:else}
            <p class="small muted">This instance has email switched off: a script cannot email anyone.</p>
          {/if}
        {/if}
      </details>
    </div>
    <Editor bind:value={script} language="javascript" label="Script" minHeight="18rem" />
    {#if errFor('script')}<p class="error small" role="alert">{errFor('script')}</p>{/if}
  </div>

  <label class="enabled">
    <input type="checkbox" bind:checked={enabled} />
    <span>Enabled</span>
    <span class="faint small">Off by default: try it on its page first, then switch it on. It runs as you.</span>
  </label>

  <div class="actions">
    {#if editing}
      <button class="btn btn-danger delete" type="button" onclick={remove} disabled={busy}>Delete automation</button>
    {/if}
    <a class="btn" href={start ? `/automations/${start.id}` : '/automations'}>Cancel</a>
    <button class="btn btn-primary" type="submit" disabled={busy}>{busy ? 'Saving…' : editing ? 'Save' : 'Register'}</button>
  </div>
</form>

<script lang="ts" module>
  /** The contract, word for word what the MCP tool tells an agent. */
  const CONTRACT = `The script is one default-exported synchronous function taking a single
context object:

  export default function ({ event, doc, actor, recipient, codna, actions, state }) { }

  event      { type, at, id } -- 'schedule.tick' for scheduled runs, with due
             and previous: the tick's period is [previous, due);
             'request.received' for an incoming one, with request
             { from, method, contentType, query, headers, body, text }:
             body is the JSON, or a form's fields; text anything else
  doc        the subject document, frozen (absent on scheduled runs)
  actor      who caused the event
  recipient  who gained or lost access (access.* triggers only)
  event.question  on question.put and question.reminder, a question the
             owner may see: { id, url, text, answers, who, waiting_on:
             [{ email, name }], due, status }: send its notice with actions.post
  event.state  on state.changed, what changed in the page's kept state:
             { changes: [{ key, value }], drawing }; actor is who changed it
  event.check  on document.checked, a wiki page's check changed, its running
             out included: { state, was, mark: { kind, by, reason, until } };
             doc.check is where the subject stands
  event.feedback  on document.feedback, an AI tool said whether a page helped:
             { verdict: helped|fell_short, note, tool, version }; no person
  event.gap  on gap.reported, what an AI tool could not find, in a folder the
             owner reads: { id, topic, folder, reports, people, tools }; no doc
  event.session  on session.ended, one of the owner's chat sub-sessions, or a
             session an AI tool started, ended: { name, title, state, answer,
             pages, changed, costMicros, conversation, from }; no doc
  state      what earlier runs kept (also given to inputs): change it with
             actions.remember(key, value), null forgetting, and
             actions.add(key, number), which counts even when runs overlap
  actions.later(when, then, { key })   runs it again later: when is '30m',
             '2h', '3d' or a time to come, a minute to 90 days ahead; the run
             is told event.type 'later', event.then, event.step, event.due.
             A key replaces the step waiting under it

Reads, executed as the owner and returning only what the owner can see:
  codna.find({ space, pathPrefix, tags, status, check, updatedBefore, updatedAfter, limit })
  codna.get('wiki:engineering/onboarding')   -- null if absent or not visible
  codna.backlinks(docOrRef)
  codna.gaps({ pathPrefix, status, limit })   -- what AI tools could not find

Actions, which are PROPOSED and then checked against the owner's permissions:
  actions.share(principal, 'read'|'write')   principal: email or 'group:ops'
  actions.unshare(principal)
  actions.addTag(tag) / actions.removeTag(tag)
  actions.notify(principal, message)         'me' means the owner
  actions.suggestLink(targetRef, rationale)
  actions.markOutdated(reason)               a wiki page is wrong: its owner is told;
                                             a script never marks one checked
  actions.log(message)
Each takes an optional last argument { document: ref } to target another document.
  actions.post(connection, payload)          to a connection listed below, sent after
                                             the run; never a URL of the script's own
  actions.call(connection, { method, path, query, body | form, headers }, { then })
                                             to an API connection listed below whose
                                             owner allows the method, after the run,
                                             in order. At most 20 a run. With then,
                                             its answer runs this script again:
                                             event.type 'call.answered', event.answer
                                             { status, data | text | error }, and
                                             event.then as given; 10 steps a chain
  codna.mediaLink(page, { expires: '2h', as: actor })
                                             a stand-in for a link to the recording
                                             a page holds (or null): put it in a
                                             call's body or query, and the call
                                             sends a link good for 5m to 6h; as:
                                             who asked must be able to open it too
  actions.import(connection, { path, query, into, title, tags }, { then })
                                             fetches a file from an http connection
                                             after the run and keeps it as a
                                             recording in raw (into: raw:folder),
                                             transcribed; at most 5 a run; then
                                             gets event.answer { address, bytes }
  actions.email(principal, subject, body)    to members only, sent after the run:
                                             an email, 'me', 'group:ops' or 'everyone';
                                             plain text, at most 100 a day
  actions.write({ into, title, content })    a page in output, written as the owner:
                                             made, or a new version; at most 256 KB;
                                             data: a dashboard's datasets; drawing: a
                                             page whose drawing you published, copied
                                             to draw this one as a dashboard
  actions.ask(prompt, { into, documents })   the automation's model writes the page
                                             at into, after the run, from the prompt
                                             and up to 20 pages; at most 3 a run

Data from outside, read BEFORE the run from a source listed below:
  export function inputs({ event, doc, codna }) {
    return { ads: source('ads', { path: '/v1/stats', query: { day: event.at.slice(0, 10) } }) }
  }
  The default export then gets inputs.ads.data (an http source's JSON),
  inputs.x.rows (a postgres source's, from { sql, params }), or inputs.x.error.
  A jira source pages its own search: source('jira', { jql, fields, max }) gives
  inputs.x.rows (key, summary, status, assignee, dates…), .total and .truncated.
  10 reads a run, 30s, 5 MB and 10,000 rows each. A dry run reads nothing.

Not available: fetch, require, process, Date, Math.random, setTimeout, eval, async/await.
Date and Math.random are withheld so a run can be replayed and produce the same actions;
use event.at for the time. Limits per run: 100ms, 16MB, 50 actions, 20 reads.`;
</script>

<style>
  .form { display: flex; flex-direction: column; gap: var(--space-4); }
  .row { display: grid; grid-template-columns: repeat(auto-fit, minmax(14rem, 1fr)); gap: var(--space-3); }
  .narrow { width: auto; max-width: 100%; }
  .group { border: 1px solid var(--border); border-radius: var(--radius); padding: var(--space-3) var(--space-4) var(--space-4); margin: 0; display: flex; flex-direction: column; gap: var(--space-3); }
  legend { font-weight: 500; padding: 0 var(--space-1); }
  .checks { display: grid; grid-template-columns: repeat(auto-fill, minmax(12rem, 1fr)); gap: var(--space-2); }
  .checks label { display: flex; gap: var(--space-2); align-items: center; }
  .tags { display: flex; flex-direction: column; gap: var(--space-1); }
  .error { color: var(--danger); margin: 0; }
  .script { display: flex; flex-direction: column; gap: var(--space-2); }
  .script.invalid :global(.cm-editor) { border-color: var(--danger); }
  .script-head { display: flex; align-items: baseline; justify-content: space-between; gap: var(--space-3); flex-wrap: wrap; }
  .label { font-weight: 500; }
  .contract summary { cursor: pointer; color: var(--text-muted); }
  .reach { margin: var(--space-1) 0 0; padding-left: var(--space-4); display: flex; flex-direction: column; gap: var(--space-1); overflow-wrap: anywhere; }
  .contract pre { margin: var(--space-2) 0 0; padding: var(--space-3); background: var(--bg-code); border: 1px solid var(--border); border-radius: var(--radius); white-space: pre-wrap; max-height: 20rem; overflow: auto; }
  .enabled { display: flex; gap: var(--space-2); align-items: center; flex-wrap: wrap; }
  .actions { display: flex; gap: var(--space-2); justify-content: flex-end; }
  .actions .delete { margin-right: auto; }
</style>
