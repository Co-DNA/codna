<script lang="ts">
  import { tick } from 'svelte';
  import { api } from '$lib/api';
  import Field from '$lib/Field.svelte';
  import { freeName, kindLabel, picks, providerName, reads, type Pick } from '$lib/connections';
  import ConnectionIcon from '$lib/ConnectionIcon.svelte';
  import { ApiError, type Connection, type ConnectionInput, type ConnectionsPage, type OAuthApp } from '$lib/types';

  /** Making a connection, or changing one (adr/0025): the kind first, then
   *  only that kind's fields, with what most people leave alone under
   *  Advanced. A secret is pasted here and only here -- never to an AI -- and
   *  never shown again; changing one, an empty field keeps what it has. */
  let {
    data,
    apps,
    editing,
    onsaved,
    oncancel,
    onerror,
  }: {
    data: ConnectionsPage;
    apps: OAuthApp[];
    editing?: Connection;
    /** Saved; made is true for a new one. */
    onsaved: (c: Connection, made: boolean) => void;
    oncancel: () => void;
    onerror: (message: string) => void;
  } = $props();

  const offered = $derived(picks(apps));
  const appOf = (name: string) => apps.find((a) => a.name === name);
  const startSignIn = (id: string) => { window.location.href = `/api/connections/${id}/oauth/start`; };
  // Where a known provider's API is: a sign-in pick starts there.
  const APIS: Record<string, string> = { google: 'https://sheets.googleapis.com/v4', microsoft: 'https://graph.microsoft.com/v1.0' };
  const apiOf = (name: string) => APIS[appOf(name)?.provider ?? ''] ?? '';
  const METHODS = ['POST', 'PUT', 'PATCH', 'DELETE'];
  const plainText = (h: Record<string, string> | undefined) =>
    Object.entries(h ?? {}).map(([k, v]) => `${k}: ${v}`).join('\n');
  function plainHeaders(text: string): Record<string, string> | string {
    const out: Record<string, string> = {};
    for (const line of text.split('\n').map((l) => l.trim()).filter(Boolean)) {
      const at = line.indexOf(':');
      if (at < 1) return `“${line}” is not Name: value`;
      out[line.slice(0, at).trim()] = line.slice(at + 1).trim();
    }
    return out;
  }

  // Who sent a request, shown by a signature made with a secret the app
  // gives (adr/0027, step 2).
  const signatures: { value: string; label: string }[] = [
    { value: '', label: 'No: the address alone is enough' },
    { value: 'github', label: 'GitHub' },
    { value: 'stripe', label: 'Stripe' },
    { value: 'standard-webhooks', label: 'Standard Webhooks (Resend, Clerk, Svix and others)' },
    { value: 'hmac-sha256', label: 'HMAC-SHA256 in a header I name (Shopify, Typeform…)' },
  ];

  const blank = {
    name: '', kind: 'webhook' as Connection['kind'], url: '', header_name: 'Authorization', header_value: '', description: '', example: '',
    signature: '', signature_header: '', signature_secret: '',
    methods: [] as string[], plain: '',
    signin: '', scopes: [] as string[],
    email: '', token: '',
  };
  // Filled once from the connection being changed; a new one starts blank.
  // svelte-ignore state_referenced_locally
  let fields = $state(editing
    ? {
        ...blank, name: editing.name, kind: editing.kind, header_name: editing.header_name || 'Authorization',
        description: editing.description, example: editing.example,
        signature: editing.signature ?? '', signature_header: editing.signature_header ?? '',
        methods: [...(editing.methods ?? [])], plain: plainText(editing.plain_headers),
        signin: editing.oauth_app ?? '', scopes: [...(editing.scopes ?? [])],
      }
    : { ...blank });
  /** The pick a new one was made from; a changed one keeps its kind. */
  let picked = $state<Pick | null>(null);
  // Changing one whose advanced settings are not the defaults opens them.
  // svelte-ignore state_referenced_locally
  let advanced = $state(Boolean(editing && (editing.signature || editing.methods?.length || Object.keys(editing.plain_headers ?? {}).length
    || (editing.header_name && editing.header_name !== 'Authorization') || editing.example)));
  let busy = $state(false);
  let nameInput = $state<HTMLInputElement>();
  const kind = $derived(fields.kind);
  const signApp = $derived(fields.signin ? appOf(fields.signin) : undefined);

  async function choose(p: Pick) {
    const before = picked;
    picked = p;
    const own = data.own.map((c) => c.name);
    // The name follows the pick until the person writes their own.
    if (!fields.name || (before && fields.name === freeName(before.name, own))) fields.name = freeName(p.name, own);
    fields.kind = p.kind;
    fields.signin = p.app ?? '';
    fields.scopes = p.app ? (appOf(p.app)?.scopes.slice(0, 1) ?? []) : [];
    if (p.app && (!fields.url || Object.values(APIS).includes(fields.url))) fields.url = apiOf(p.app);
    if (!p.app && Object.values(APIS).includes(fields.url)) fields.url = '';
    await tick();
    nameInput?.focus();
    nameInput?.select();
  }

  /** Signing in chosen or dropped on the API form itself. */
  function signinChanged() {
    const app = fields.signin ? appOf(fields.signin) : undefined;
    fields.scopes = app ? app.scopes.slice(0, 1) : [];
    if (app && !fields.url) fields.url = apiOf(fields.signin);
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const body: ConnectionInput = {};
    if (!editing) {
      body.name = fields.name;
      body.kind = fields.kind;
    }
    if (!editing || fields.url.trim()) body.url = fields.url.trim();
    if (!editing && fields.kind === 'http' && fields.signin) {
      if (fields.scopes.length === 0) {
        advanced = true;
        onerror('Choose at least one scope it asks for, under Advanced.');
        return;
      }
      body.oauth_app = fields.signin;
      body.scopes = fields.scopes;
    } else if (editing?.oauth_app && fields.scopes.join() !== (editing.scopes ?? []).join()) {
      body.scopes = fields.scopes;
    }
    if (fields.header_value.trim()) {
      body.header_value = fields.header_value.trim();
      if (fields.kind === 'webhook' || fields.kind === 'http') body.header_name = fields.header_name.trim();
    }
    if (fields.kind === 'http') {
      const plain = plainHeaders(fields.plain);
      if (typeof plain === 'string') {
        advanced = true;
        onerror(`Plain headers go one a line, as Name: value: ${plain}`);
        return;
      }
      const methods = METHODS.filter((m) => fields.methods.includes(m));
      if (!editing || methods.join() !== (editing.methods ?? []).join()) body.methods = methods;
      if (!editing || fields.plain.trim() !== plainText(editing.plain_headers)) body.plain_headers = plain;
    }
    if (fields.kind === 'jira') {
      // Empty keeps what it has; CoDNA makes the header from them.
      if (fields.email.trim()) body.email = fields.email.trim();
      if (fields.token.trim()) body.token = fields.token.trim();
      const methods = fields.methods.includes('POST') ? ['POST'] : [];
      if (!editing || methods.join() !== (editing.methods ?? []).join()) body.methods = methods;
    }
    if (fields.kind === 'incoming') {
      // Only what changed; an empty secret keeps the one it has.
      const scheme = fields.signature;
      if (!editing ? scheme : scheme !== (editing.signature ?? '')) body.signature = scheme;
      if (scheme === 'hmac-sha256' && (!editing || fields.signature_header !== (editing.signature_header ?? ''))) {
        body.signature_header = fields.signature_header.trim();
      }
      if (scheme && fields.signature_secret.trim()) body.signature_secret = fields.signature_secret.trim();
    }
    if (!editing || fields.description !== editing.description) body.description = fields.description;
    if (!editing || fields.example !== editing.example) body.example = fields.example;
    busy = true;
    try {
      if (editing) {
        const { connection } = await api.updateConnection(editing.id, body);
        onsaved(connection, false);
      } else {
        const { connection } = await api.createConnection(body);
        if (connection.oauth_app) {
          // Off to the provider; it sends them back here.
          startSignIn(connection.id);
          return;
        }
        onsaved(connection, true);
      }
    } catch (err) {
      onerror(err instanceof ApiError ? err.message : err instanceof Error ? err.message : 'Could not save the connection.');
    } finally {
      busy = false;
    }
  }

  const keepHint = 'Leave it empty to keep the one it has.';
  const urlLabel = $derived(
    kind === 'claude-routine' ? 'Fire URL' : kind === 'slack' ? 'Webhook URL' : kind === 'teams' ? 'Workflow URL' : kind === 'postgres' ? 'Connection URL' : 'Address',
  );
  const urlHint = $derived(
    editing
      ? keepHint
      : kind === 'postgres'
        ? 'Such as postgres://reader:password@db.example.com:5432/marketing. Give it a user that can only read. Never shown again.'
        : kind === 'teams'
          ? 'The URL the workflow shows once it is saved. Never shown again.'
          : kind === 'slack'
            ? 'From Slack’s Incoming Webhooks, https://hooks.slack.com/… Never shown again.'
            : kind === 'http' && fields.signin
              ? `Where ${providerName(signApp)}'s API is; change it for another of its APIs.`
              : data.policy.hosts.length
                ? `https only, and here only at ${data.policy.hosts.join(', ')} or below. Never shown again.`
                : 'https only, at a public address. Never shown again.',
  );
</script>

<form class="card conn-form" onsubmit={submit} aria-label={editing ? `Change ${editing.name}` : 'New connection'}>
  {#if editing}
    <h2>Change {editing.name} <span class="faint">· {kindLabel(editing, apps)}</span></h2>
  {:else}
    <h2>New connection</h2>
    <fieldset class="kinds">
      <legend class="small muted">What does it connect to?</legend>
      <div class="tiles" role="radiogroup" aria-label="Kind">
        {#each offered as p (p.id)}
          <label class="tile" class:on={picked?.id === p.id}>
            <input type="radio" name="kind" value={p.id} aria-label={p.label} checked={picked?.id === p.id} onchange={() => choose(p)} />
            <span class="tile-icon" aria-hidden="true"><ConnectionIcon kind={p.kind} provider={p.app ? appOf(p.app)?.provider : undefined} /></span>
            <span class="tile-text"><span class="tile-label">{p.label}</span><span class="tile-hint">{p.hint}</span></span>
          </label>
        {/each}
      </div>
    </fieldset>
  {/if}

  {#if editing || picked}
    {#if !editing}
      <Field label="Name" hint="What your scripts call it: lowercase letters, digits and hyphens.">
        {#snippet children(a)}<input {...a} class="input" bind:this={nameInput} bind:value={fields.name} required autocomplete="off" spellcheck="false" />{/snippet}
      </Field>
    {/if}

    {#if kind === 'incoming'}
      {#if !editing}
        <p class="small muted">
          CoDNA makes its address. Copy it into the app that should send, such as Raycast, a form, Stripe or n8n,
          and an automation listening to it runs on each request. Only you are shown the address.
        </p>
      {/if}
    {:else if kind === 'jira'}
      <Field label="Site" optional={Boolean(editing)} hint={editing ? keepHint : 'Your Jira Cloud site.'}>
        {#snippet children(a)}<input {...a} class="input" bind:value={fields.url} required={!editing} autocomplete="off" spellcheck="false" placeholder="your-team.atlassian.net" />{/snippet}
      </Field>
      <div class="pair">
        <Field label="Atlassian account email" optional={Boolean(editing)} hint={editing ? keepHint : 'It reads what this account can see.'}>
          {#snippet children(a)}<input {...a} class="input" type="email" bind:value={fields.email} required={!editing} autocomplete="off" spellcheck="false" />{/snippet}
        </Field>
        <Field label="API token" optional={Boolean(editing)} hint={editing ? keepHint : 'From id.atlassian.com → Security → API tokens. Never shown again.'}>
          {#snippet children(a)}<input {...a} class="input" type="password" bind:value={fields.token} required={!editing} autocomplete="new-password" />{/snippet}
        </Field>
      </div>
    {:else}
      {#if kind === 'teams' && !editing}
        <ol class="small steps">
          <li>In Teams, open the channel, choose <b>⋯</b> beside its name, then <b>Workflows</b>.</li>
          <li>Pick <b>Post to a channel when a webhook request is received</b>, and add it.</li>
          <li>Copy the URL it shows at the end, and paste it below.</li>
        </ol>
      {/if}
      <Field label={urlLabel} hint={urlHint} optional={Boolean(editing)}>
        {#snippet children(a)}<input {...a} class="input" type={kind === 'postgres' ? 'password' : 'url'} bind:value={fields.url} required={!editing} autocomplete="off" spellcheck="false" />{/snippet}
      </Field>
      {#if kind === 'http' && !picked?.app && (apps.length > 0 || editing?.oauth_app)}
        <Field label="How it gets its token" hint="Signing in keeps it signed in, as you. Whoever runs this CoDNA registers the apps.">
          {#snippet children(a)}
            <select {...a} class="input" bind:value={fields.signin} onchange={signinChanged} disabled={Boolean(editing)}>
              <option value="">I paste it</option>
              {#each apps as app (app.name)}<option value={app.name}>Sign in with {providerName(app)}{app.provider === 'oauth2' ? '' : ` (${app.name})`}</option>{/each}
            </select>
          {/snippet}
        </Field>
      {/if}
      {#if (kind === 'webhook' || kind === 'http') && !fields.signin}
        <Field label="Token" optional hint={editing ? keepHint : `Sent as ${fields.header_name || 'Authorization'}, such as Bearer and the token. Never shown again.`}>
          {#snippet children(a)}<input {...a} class="input" type="password" bind:value={fields.header_value} autocomplete="new-password" />{/snippet}
        </Field>
      {:else if kind === 'claude-routine'}
        <Field label="Token" optional={Boolean(editing)} hint={editing ? keepHint : 'The one its API trigger generated. Never shown again.'}>
          {#snippet children(a)}<input {...a} class="input" type="password" bind:value={fields.header_value} required={!editing} autocomplete="new-password" />{/snippet}
        </Field>
      {/if}
      {#if kind === 'http' && signApp && !editing}
        <p class="small muted">Next, you sign in with {providerName(signApp)} and come back here. It asks for <span class="mono">{fields.scopes.map((sc) => sc.replace('https://www.googleapis.com/auth/', '')).join(', ') || 'nothing yet'}</span>; change that under Advanced.</p>
      {/if}
    {/if}

    <Field label="What it is for" optional hint={kind === 'incoming' ? 'And which app sends to it. Your AI reads this when it writes a script.' : 'Your AI reads this when it writes a script.'}>
      {#snippet children(a)}<input {...a} class="input" bind:value={fields.description} autocomplete="off" />{/snippet}
    </Field>

    <details class="advanced" bind:open={advanced}>
      <summary>Advanced</summary>
      <div class="advanced-body">
        {#if kind === 'incoming'}
          <Field label="Check who sent it" hint="Where the app signs what it sends, CoDNA refuses what it did not sign, even from someone who has the address.">
            {#snippet children(a)}
              <select {...a} class="input" bind:value={fields.signature}>
                {#each signatures as s (s.value)}<option value={s.value}>{s.label}</option>{/each}
              </select>
            {/snippet}
          </Field>
          {#if fields.signature === 'hmac-sha256'}
            <Field label="The header it signs in" hint="Such as X-Shopify-Hmac-Sha256 or Typeform-Signature.">
              {#snippet children(a)}<input {...a} class="input" bind:value={fields.signature_header} required autocomplete="off" spellcheck="false" />{/snippet}
            </Field>
          {/if}
          {#if fields.signature}
            {@const keeps = Boolean(editing?.signature) && fields.signature === editing?.signature}
            <Field
              label="Its signing secret"
              optional={keeps}
              hint={keeps
                ? keepHint
                : fields.signature === 'stripe'
                  ? "The endpoint's signing secret, whsec_…. Never shown again."
                  : fields.signature === 'standard-webhooks'
                    ? 'whsec_ and the rest, as the app shows it. Never shown again.'
                    : 'The secret you gave the app, or it gave you. Never shown again.'}
            >
              {#snippet children(a)}<input {...a} class="input" type="password" bind:value={fields.signature_secret} required={!keeps} autocomplete="new-password" />{/snippet}
            </Field>
          {/if}
        {/if}

        {#if kind === 'http' && signApp}
          <fieldset class="checks-box">
            <legend class="small">What it may reach, as you</legend>
            <div class="checks">
              {#each signApp.scopes as sc (sc)}
                <label class="small">
                  <input type="checkbox" checked={fields.scopes.includes(sc)}
                    onchange={(e) => (fields.scopes = e.currentTarget.checked ? [...fields.scopes, sc] : fields.scopes.filter((x) => x !== sc))} />
                  <span class="mono">{sc.replace('https://www.googleapis.com/auth/', '')}</span>
                </label>
              {/each}
            </div>
            {#if editing}<p class="faint small">Changed, it needs signing in again.</p>{/if}
          </fieldset>
        {/if}

        {#if (kind === 'webhook' || kind === 'http') && !fields.signin}
          <Field label="Header" hint="The header the token is sent in.">
            {#snippet children(a)}<input {...a} class="input" bind:value={fields.header_name} autocomplete="off" spellcheck="false" />{/snippet}
          </Field>
        {/if}

        {#if kind === 'http'}
          <fieldset class="checks-box">
            <legend class="small">What scripts may send it, besides reading</legend>
            <div class="checks">
              {#each METHODS as m (m)}
                <label class="small">
                  <input type="checkbox" checked={fields.methods.includes(m)}
                    onchange={(e) => (fields.methods = e.currentTarget.checked ? [...fields.methods, m] : fields.methods.filter((x) => x !== m))} />
                  <span class="mono">{m}</span>
                </label>
              {/each}
            </div>
            <p class="faint small">
              None ticked, scripts only read it. Ticked, a script's <code>actions.call</code> may change data there with
              this connection's token, and so may whoever you share it with.
            </p>
          </fieldset>
          <Field label="Plain headers" optional hint="Sent with every read and call, one a line, such as Notion-Version: 2022-06-28. Not secret: whoever may use it sees them.">
            {#snippet children(a)}<textarea {...a} class="input mono" rows="2" bind:value={fields.plain} spellcheck="false"></textarea>{/snippet}
          </Field>
        {/if}

        {#if kind === 'jira'}
          <label class="small check">
            <input type="checkbox" checked={fields.methods.includes('POST')}
              onchange={(e) => (fields.methods = e.currentTarget.checked ? ['POST'] : [])} />
            Let scripts move issues and comment on them
          </label>
          <p class="faint small">Unticked, scripts only read it. Ticked, a script's <code>actions.call</code> may move or comment on an issue, as this account, and so may whoever you share it with.</p>
        {/if}

        <Field
          label={reads(kind) ? 'Example read' : kind === 'incoming' ? 'Example of what it is sent' : 'Example payload'}
          optional
          hint={kind === 'incoming'
            ? 'As JSON. An automation is tried on it until the app has sent something.'
            : kind === 'http'
              ? 'What a script asks it, as JSON, such as {"path": "/v1/stats"}.'
              : kind === 'postgres'
                ? 'What a script asks it, as JSON, such as {"sql": "select …", "params": []}.'
                : kind === 'jira'
                  ? 'What a script asks it, as JSON, such as {"jql": "assignee = currentUser()", "max": 1000}.'
                  : 'As JSON, such as {"text": "…"}. A test post sends it.'}
        >
          {#snippet children(a)}<input {...a} class="input mono" bind:value={fields.example} autocomplete="off" spellcheck="false" />{/snippet}
        </Field>
      </div>
    </details>

    <div class="actions">
      <button class="btn btn-primary" type="submit" disabled={busy}>{editing ? 'Save' : signApp ? `Sign in with ${providerName(signApp)}` : 'Make it'}</button>
      <button class="btn" type="button" onclick={oncancel}>Cancel</button>
    </div>
  {:else}
    <div class="actions">
      <button class="btn" type="button" onclick={oncancel}>Cancel</button>
    </div>
  {/if}
</form>

<style>
  .conn-form { padding: var(--space-4); display: flex; flex-direction: column; gap: var(--space-3); max-width: var(--measure); }
  .conn-form p { margin: 0; }
  h2 { font-size: var(--step-1); margin: 0; font-weight: 600; }
  h2 .faint { font-weight: 400; }
  .kinds { border: 0; padding: 0; margin: 0; display: grid; gap: var(--space-2); }
  .kinds legend { padding: 0; margin-bottom: var(--space-2); }
  .tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(10.5rem, 1fr)); gap: var(--space-2); }
  .tile {
    position: relative; display: flex; align-items: center; gap: var(--space-2);
    padding: var(--space-2) var(--space-3); border: 1px solid var(--border); border-radius: var(--radius);
    cursor: pointer; transition: background var(--dur-1), border-color var(--dur-1);
  }
  .tile:hover { background: var(--bg-hover); }
  .tile.on { border-color: var(--text); background: var(--bg-active); }
  .tile:has(input:focus-visible) { outline: 2px solid var(--focus); outline-offset: 1px; }
  .tile input { position: absolute; inset: 0; width: 100%; height: 100%; margin: 0; opacity: 0; cursor: pointer; }
  .tile-icon { display: grid; place-items: center; width: 28px; height: 28px; flex: none; border-radius: var(--radius); background: var(--bg-sunken); color: var(--text-muted); }
  .tile-icon :global(svg) { width: 16px; height: 16px; }
  .tile-text { display: flex; flex-direction: column; min-width: 0; }
  .tile-label { font-size: var(--step--1); font-weight: 500; }
  .tile-hint { font-size: var(--step--2); color: var(--text-muted); }
  .pair { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-3); }
  @media (max-width: 40rem) { .pair { grid-template-columns: 1fr; } }
  .steps { margin: 0; padding-left: 1.25rem; display: grid; gap: 0.25rem; }
  .advanced { border-top: 1px solid var(--border); padding-top: var(--space-2); }
  .advanced summary { cursor: pointer; font-size: var(--step--1); color: var(--text-muted); width: max-content; }
  .advanced summary:hover { color: var(--text); }
  .advanced-body { display: flex; flex-direction: column; gap: var(--space-3); padding-top: var(--space-3); }
  .checks-box { border: 1px solid var(--border); border-radius: var(--radius); padding: var(--space-2) var(--space-3) var(--space-3); margin: 0; display: grid; gap: var(--space-2); }
  .checks { display: flex; gap: var(--space-4); flex-wrap: wrap; }
  .checks label, .check { display: flex; gap: var(--space-1); align-items: center; }
  .actions { display: flex; gap: var(--space-2); }
</style>
