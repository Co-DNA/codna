<script lang="ts">
  import { untrack } from 'svelte';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import Plug from '@lucide/svelte/icons/plug';
  import Plus from '@lucide/svelte/icons/plus';
  import X from '@lucide/svelte/icons/x';
  import { api } from '$lib/api';
  import { ask } from '$lib/confirm.svelte';
  import { pageTitle } from '$lib/title';
  import { relativeTime } from '$lib/time';
  import { toast } from '$lib/toast.svelte';
  import ConnectionForm from '$lib/ConnectionForm.svelte';
  import ConnectionIcon from '$lib/ConnectionIcon.svelte';
  import { kindLabel, providerName, reads, status, statusLabel } from '$lib/connections';
  import CopyBlock from '$lib/CopyBlock.svelte';
  import EmptyState from '$lib/EmptyState.svelte';
  import { listKeys } from '$lib/listKeys';
  import Loading from '$lib/Loading.svelte';
  import PageHeader from '$lib/PageHeader.svelte';
  import RecipientInput, { type Recipient } from '$lib/RecipientInput.svelte';
  import { ApiError, type Connection, type ConnectionsPage, type OAuthApp, type ReceivedRequest } from '$lib/types';
  import { page } from '$app/state';
  import { goto } from '$app/navigation';

  // Where a person's automations post and read (adr/0025), and the addresses
  // other apps send to (adr/0027). Each is one row: what it is, whether it is
  // on, and one line of what it is for; the rest opens under it. Their own
  // are private to them until they share one. A secret is pasted here and
  // only here -- never to an AI -- and never shown again, to its owner or
  // anyone; an incoming connection's address is shown to its owner alone.

  let data = $state<ConnectionsPage | null>(null);
  /** The one just back from signing in, opened once it is loaded. */
  let signedIn: string | null = null;
  let error = $state<string | null>(null);
  let busy = $state<string | null>(null);
  /** The form: 'new', a connection's id while changing it, or closed. */
  let form = $state<string | null>(null);
  /** The rows opened to show what they hold. */
  let opened = $state<Record<string, boolean>>({});
  let sharingId = $state<string | null>(null);
  let recipient = $state<Recipient | null>(null);
  /** What a share allows (adr/0038): see the pages holding its data, or use
   *  it in their own scripts as well. */
  let sharePermission = $state<'see' | 'use'>('see');
  let apps = $state<OAuthApp[]>([]);
  const appOf = (name: string) => apps.find((a) => a.name === name);
  const startSignIn = (id: string) => { window.location.href = `/api/connections/${id}/oauth/start`; };

  // Who sent a request, shown by a signature (adr/0027).
  const SIGNED: Record<string, string> = { github: "GitHub's signature", stripe: "Stripe's signature", 'standard-webhooks': 'a Standard Webhooks signature' };
  const checks = (c: Connection) =>
    !c.signature ? 'Not checked: the address alone is enough' : `Checks ${c.signature === 'hmac-sha256' ? `the HMAC in ${c.signature_header}` : SIGNED[c.signature]}`;
  const reach = (c: Connection) =>
    c.kind === 'incoming' ? 'starts the automations listening to it' : `${reads(c.kind) ? 'reads from' : 'posts to'} ${c.host}`;
  const scopeText = (c: Connection) => (c.scopes ?? []).map((sc) => sc.replace('https://www.googleapis.com/auth/', '')).join(', ');

  /** What an incoming connection was sent, by its id, once asked for. */
  let arrived = $state<Record<string, ReceivedRequest[]>>({});
  let showing = $state<string | null>(null);

  load();
  api.oauthApps().then((r) => (apps = r.apps)).catch(() => {});
  // Back from a provider (adr/0032): say how signing in went.
  $effect(() => {
    const done = page.url.searchParams.get('signed_in');
    const failed = page.url.searchParams.get('oauth_error');
    if (!done && !failed) return;
    // Untracked: a toast it shows must not run it again.
    untrack(() => {
      if (done) {
        toast.success(`${done} is signed in`);
        // Opened, to show whose account it reaches.
        signedIn = done;
        void load();
      }
      if (failed) error = failed;
      void goto('/connections', { replaceState: true, noScroll: true });
    });
  });

  async function load() {
    try {
      data = await api.connections();
      error = null;
      const back = signedIn && data.own.find((c) => c.name === signedIn);
      if (back) {
        opened[back.id] = true;
        signedIn = null;
      }
    } catch (err) {
      error = message(err, 'Could not load connections.');
    }
  }

  function message(err: unknown, fallback: string): string {
    return err instanceof ApiError ? err.message : err instanceof Error ? err.message : fallback;
  }

  async function saved(c: Connection, made: boolean) {
    form = null;
    error = null;
    if (made) {
      // Opened, so an incoming one's address is there to copy.
      opened[c.id] = true;
      toast.success(c.kind === 'incoming' ? `Made ${c.name}: copy its address into the app that sends` : `Made ${c.name}: your scripts call it ${c.ref}`);
    } else {
      toast.success(`Changed ${c.name}`);
    }
    await load();
  }

  async function toggle(c: Connection) {
    busy = c.id;
    try {
      await api.updateConnection(c.id, { enabled: !c.enabled });
      toast.success(c.enabled ? `${c.name} is off` : `${c.name} is on`);
      await load();
    } catch (err) {
      error = message(err, 'Could not switch it.');
    } finally {
      busy = null;
    }
  }

  async function test(c: Connection) {
    busy = c.id;
    try {
      const r = await api.testConnection(c.id);
      const read = reads(c.kind);
      if (r.delivered && r.signed_in_as) toast.success(`${c.name} is signed in as ${r.signed_in_as}`);
      else if (r.delivered) toast.success(read ? `${c.name} answered a test read` : r.link ? `${c.name} took the test post and started a run` : `${c.name} took the test post`);
      else toast.error(read ? `${c.name} did not answer a test read: ${r.reason}` : `${c.name} did not take the test post: ${r.reason}`);
      await load();
    } catch (err) {
      error = message(err, 'Could not send a test post.');
    } finally {
      busy = null;
    }
  }

  async function remove(c: Connection) {
    let body = 'Posts to it not yet sent will fail, saying so.';
    try {
      const uses = await api.connectionUses(c.id);
      if (uses.automations > 0) {
        const whose = uses.owners.map((o) => o.name || o.email).join(', ');
        body = `${uses.automations} automation${uses.automations === 1 ? '' : 's'} use${uses.automations === 1 ? 's' : ''} it (${whose}), and will be refused from their next run. ${body}`;
      }
      if (uses.pages) {
        body += ` ${uses.pages} page${uses.pages === 1 ? ' holds' : 's hold'} its data: once it is removed, only you will see ${uses.pages === 1 ? 'it' : 'them'}.`;
      }
    } catch {
      // Asked anyway: knowing who uses it is a courtesy, not a condition.
    }
    if (!(await ask({ title: `Remove ${c.name}?`, body, confirmLabel: 'Remove', danger: true }))) return;
    busy = c.id;
    try {
      await api.deleteConnection(c.id);
      toast.success(`Removed ${c.name}`);
      await load();
    } catch (err) {
      error = message(err, 'Could not remove it.');
    } finally {
      busy = null;
    }
  }

  async function share(c: Connection) {
    if (!recipient) return;
    busy = c.id;
    try {
      await api.shareConnection(c.id, recipient.ref, sharePermission);
      toast.success(
        sharePermission === 'see'
          ? `${recipient.label} may see ${c.name}'s data, and is told`
          : `${recipient.label} may use ${c.name}, and is told`,
      );
      recipient = null;
      sharingId = null;
      await load();
    } catch (err) {
      error = message(err, 'Could not share it.');
    } finally {
      busy = null;
    }
  }

  async function unshare(c: Connection, g: NonNullable<Connection['shared']>[number]) {
    const who = g.everyone ? 'everyone' : g.name || g.ref;
    if (!(await ask({
      title: `Stop sharing ${c.name} with ${who}?`,
      body:
        g.permission === 'see'
          ? 'They are told, and the pages holding its data are hidden from them.'
          : 'They are told: the pages holding its data are hidden from them, and their scripts naming it are refused from their next run.',
      confirmLabel: 'Stop sharing',
      danger: true,
    }))) return;
    busy = c.id;
    try {
      await api.unshareConnection(c.id, g.ref);
      await load();
    } catch (err) {
      error = message(err, 'Could not stop sharing it.');
    } finally {
      busy = null;
    }
  }

  async function newAddress(c: Connection) {
    if (!(await ask({
      title: `Give ${c.name} a new address?`,
      body: 'The address it has stops at once: every app sending to it must be given the new one.',
      confirmLabel: 'Make a new address',
      danger: true,
    }))) return;
    busy = c.id;
    try {
      await api.newConnectionAddress(c.id);
      toast.success(`${c.name} has a new address; the old one is answered 404`);
      await load();
    } catch (err) {
      error = message(err, 'Could not give it a new address.');
    } finally {
      busy = null;
    }
  }

  async function showArrived(c: Connection) {
    if (showing === c.id) {
      showing = null;
      return;
    }
    busy = c.id;
    try {
      arrived[c.id] = (await api.connectionRequests(c.id)).requests;
      showing = c.id;
    } catch (err) {
      error = message(err, 'Could not read what it was sent.');
    } finally {
      busy = null;
    }
  }

  function shown(r: ReceivedRequest): string {
    const text = r.body !== undefined ? JSON.stringify(r.body, null, 2) : (r.text ?? '');
    return text.length > 4000 ? text.slice(0, 4000) + '\n…' : text;
  }

  function health(c: Connection): string {
    const d = c.deliveries;
    if (c.kind === 'incoming') {
      if (!d?.received && !d?.refused) return 'Nothing sent to it this week';
      const parts = [`${d.received ?? 0} taken this week`];
      if (d.refused) parts.push(`${d.refused} refused`);
      if (d.last_received_at) parts.push(`the last ${relativeTime(d.last_received_at)}`);
      return parts.join(', ');
    }
    if (!d || d.delivered + d.failed + d.queued === 0) return reads(c.kind) ? 'Nothing read or called this week' : 'Nothing posted this week';
    const parts = [`${d.delivered} landed this week`];
    if (d.failed) parts.push(`${d.failed} failed`);
    if (d.queued) parts.push(`${d.queued} waiting`);
    let line = parts.join(', ');
    if (d.failing && d.last_failed_at) line += `; the last failed ${relativeTime(d.last_failed_at)}${d.last_failure ? `: ${d.last_failure}` : ''}`;
    return line;
  }

  /** The one line under its name: what it is for, or where it reaches. */
  const line = (c: Connection) => c.description || reach(c);
</script>

<svelte:head><title>{pageTitle('Connections')}</title></svelte:head>

{#snippet row(c: Connection, mine: boolean)}
  {@const st = status(c)}
  {@const open = Boolean(opened[c.id]) || form === c.id}
  <li class="list-row conn" class:dim={!c.enabled} class:open id="connection-{c.id}">
    <button
      class="list-row-main"
      aria-expanded={open}
      aria-controls="connection-{c.id}-more"
      onclick={() => { opened[c.id] = !open; if (open && form === c.id) form = null; }}
    >
      <span class="chev" aria-hidden="true"><ChevronRight /></span>
      <span class="list-row-icon" aria-hidden="true"><ConnectionIcon kind={c.kind} provider={c.oauth_app ? appOf(c.oauth_app)?.provider : undefined} /></span>
      <span class="list-row-text">
        <span class="list-row-head">
          <span class="list-row-title">{c.name}</span>
          <span class="kind">{kindLabel(c, apps)}</span>
          {#if !mine && c.owner}<span class="faint small">from {c.owner.name || c.owner.email}</span>{/if}
        </span>
        <span class="list-row-sub">{line(c)}</span>
      </span>
    </button>
    <span class="list-row-acts">
      <span class="status st-{st}" title={st === 'failing' || st === 'sign-in' ? (c.needs_sign_in ?? health(c)) : undefined}>
        <span class="dot" aria-hidden="true"></span>{statusLabel[st]}
      </span>
      {#if mine}
        <button class="switch" role="switch" aria-checked={c.enabled} aria-label="{c.name} on" onclick={() => toggle(c)} disabled={busy === c.id}>
          <span class="track" aria-hidden="true"><span class="knob"></span></span>
        </button>
      {/if}
    </span>
    {#if open}
      <div class="list-row-more" id="connection-{c.id}-more">
        {#if mine && form === c.id && data}
          <ConnectionForm {data} {apps} editing={c} onsaved={saved} oncancel={() => (form = null)} onerror={(m) => (error = m)} />
        {:else}
          {#if c.description && line(c) !== c.description}<p class="small">{c.description}</p>{/if}
          {#if mine && c.needs_sign_in}
            <p class="notice notice-warn small" role="status">
              {#if c.oauth_app}
                <!-- Signed in through one of the instance's apps (adr/0032). -->
                It needs signing in{c.needs_sign_in.includes('not signed in') ? '' : ' again'}: {c.needs_sign_in}.
                <button class="btn small" onclick={() => startSignIn(c.id)}>Sign in{c.needs_sign_in.includes('not signed in') ? '' : ' again'}</button>
              {:else if c.kind === 'jira'}
                It stopped: {c.needs_sign_in}. Give it a new token with Change.
              {:else}
                <!-- The app it signed in through was removed: a pasted token starts it again. -->
                It stopped: {c.needs_sign_in}. Give it a token to paste with Change, or remove it.
              {/if}
            </p>
          {/if}
          {#if mine && c.kind === 'incoming' && c.address}
            <div class="address">
              <span class="small muted">Its address, shown only to you</span>
              <div class="address-row">
                <CopyBlock value={c.address} label="Copy address" />
                <button class="btn" onclick={() => newAddress(c)} disabled={busy === c.id}>New address</button>
              </div>
            </div>
          {/if}
          <dl class="facts small">
            <dt>Scripts</dt><dd><code>{c.call}</code></dd>
            <dt>Reaches</dt><dd>It {reach(c)}</dd>
            {#if c.header_name || Object.keys(c.plain_headers ?? {}).length}
              <dt>Headers</dt>
              <dd>Sends {[c.header_name, ...Object.keys(c.plain_headers ?? {})].filter(Boolean).join(' and ')}</dd>
            {/if}
            {#if c.methods?.length}
              <dt>Calls</dt><dd>Scripts may send {c.methods.join(', ')}</dd>
            {/if}
            {#if c.kind === 'incoming'}
              <dt>Who sent it</dt><dd>{checks(c)}</dd>
            {/if}
            {#if c.oauth_app && !c.needs_sign_in}
              <dt>Signed in</dt>
              <dd>With {providerName(appOf(c.oauth_app)) || c.oauth_app} as <strong>{c.signed_in_as || 'you'}</strong>{#if scopeText(c)} · <span class="faint">{scopeText(c)}</span>{/if}</dd>
            {:else if c.kind === 'jira' && c.signed_in_as}
              <dt>Signed in</dt><dd>As <strong>{c.signed_in_as}</strong></dd>
            {/if}
            {#if mine}
              <dt>This week</dt><dd class:fail={c.deliveries?.failing}>{health(c)}</dd>
              <dt>Shared with</dt>
              <dd class="shared">
                {#if !c.shared?.length}<span class="faint">nobody</span>{/if}
                {#each c.shared ?? [] as g (g.type + g.id)}
                  <span class="chip">
                    {g.everyone ? 'Everyone' : g.name || g.ref}{#if g.permission === 'see'}<span class="faint"> · sees its data</span>{/if}
                    <button class="icon" aria-label="Stop sharing with {g.everyone ? 'everyone' : g.name || g.ref}" onclick={() => unshare(c, g)}><X /></button>
                  </span>
                {/each}
              </dd>
            {/if}
          </dl>
          {#if mine && sharingId === c.id}
            <form class="share" onsubmit={(e) => { e.preventDefault(); share(c); }}>
              <RecipientInput bind:recipient label="Share with" />
              <label class="small">
                To
                <select bind:value={sharePermission}>
                  <option value="see">see its data</option>
                  <option value="use">use it in their scripts</option>
                </select>
              </label>
              <button class="btn btn-primary" type="submit" disabled={!recipient || busy === c.id}>Share</button>
              <button class="btn" type="button" onclick={() => (sharingId = null)}>Cancel</button>
            </form>
            {#if sharePermission === 'see'}
              <p class="faint small">A page an automation wrote its data into, such as a dashboard it refreshes, opens only for those who may see its data, whoever the page is shared with. They see those pages; their scripts cannot name it.</p>
            {:else}
              <p class="faint small">They see the pages holding its data, and may name it in their scripts as {c.owner?.email ?? 'you'}/{c.name}, or {c.name} when that is the only one by the name. They cannot change it or read its secret.{#if c.signed_in_as} Their automations will reach {providerName(appOf(c.oauth_app ?? '')) || c.oauth_app} as {c.signed_in_as}.{/if}{#if c.methods?.length} Their scripts may send it {c.methods.join(', ')}, with your token.{/if}</p>
            {/if}
          {/if}
          {#if mine}
            <div class="acts">
              {#if c.kind === 'incoming'}
                <button class="btn" onclick={() => showArrived(c)} disabled={busy === c.id} aria-expanded={showing === c.id}>What arrived</button>
              {:else}
                <button class="btn" onclick={() => test(c)} disabled={busy === c.id}>Test</button>
              {/if}
              <button class="btn" onclick={() => (form = c.id)}>Change</button>
              {#if sharingId !== c.id}
                <button class="btn" onclick={() => { sharingId = c.id; recipient = null; sharePermission = 'see'; }}>Share…</button>
              {/if}
              <button class="btn btn-quiet btn-danger" onclick={() => remove(c)} disabled={busy === c.id}>Remove</button>
            </div>
          {/if}
          {#if showing === c.id}
            {@const got = arrived[c.id] ?? []}
            {#if got.length === 0}
              <p class="small muted">Nothing has been sent to it in the last 7 days. Have the app send a test.</p>
            {:else}
              <ul class="arrived">
                {#each got as r (r.id)}
                  <li>
                    <p class="small">
                      <strong>{relativeTime(r.at)}</strong>
                      {#if r.status === 202}
                        · taken · {r.runs} run{r.runs === 1 ? '' : 's'}
                      {:else}
                        · <span class="fail">refused ({r.status}){r.reason ? `: ${r.reason}` : ''}</span>
                      {/if}
                      · {r.bytes < 1024 ? `${r.bytes} bytes` : `${Math.round(r.bytes / 1024)} KB`}{r.remote ? ` · from ${r.remote}` : ''}
                    </p>
                    {#if r.status === 202 && (r.body !== undefined || r.text)}<pre class="body">{shown(r)}</pre>{/if}
                  </li>
                {/each}
              </ul>
            {/if}
          {/if}
        {/if}
      </div>
    {/if}
  </li>
{/snippet}

<div class="page wide-page" {@attach listKeys}>
  <PageHeader title="Connections" description="Where your automations post, what they read from, and the addresses other apps send to.">
    {#snippet actions()}
      <a class="btn" href="/automations">Automations</a>
      {#if data?.policy.members && form !== 'new'}
        <button class="btn btn-primary" onclick={() => { form = 'new'; error = null; }}><Plus /> New connection</button>
      {/if}
    {/snippet}
  </PageHeader>

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  {#if !data}
    {#if !error}<Loading />{/if}
  {:else}
    {#if !data.posting}
      <p class="notice notice-warn small" role="status">
        Connections are switched off on this CoDNA, so no script posts to any of them until whoever runs it
        switches them on.
      </p>
    {/if}

    {#if form === 'new'}
      <ConnectionForm {data} {apps} onsaved={saved} oncancel={() => (form = null)} onerror={(m) => (error = m)} />
    {/if}

    <section aria-labelledby="own-h">
      <h2 id="own-h">Yours</h2>
      {#if data.own.length === 0}
        {#if data.policy.members}
          {#if form !== 'new'}
            <EmptyState icon={Plug} title="You have no connections of your own">
              <p class="muted small hint">
                Connect Slack, an API, a database, or make an address other apps send to, such as Raycast. Share it with
                your team so nobody has to make it twice.
              </p>
            </EmptyState>
          {/if}
        {:else}
          <p class="muted small">Only whoever runs this CoDNA makes connections here. Ask them for one you need.</p>
        {/if}
      {:else}
        <ul class="list-rows">
          {#each data.own as c (c.id)}{@render row(c, true)}{/each}
        </ul>
      {/if}
    </section>

    {#if data.shared.length > 0}
      <section aria-labelledby="shared-h">
        <h2 id="shared-h">Shared with you</h2>
        <ul class="list-rows">
          {#each data.shared as c (c.id)}{@render row(c, false)}{/each}
        </ul>
      </section>
    {/if}

    {#if data.instance.length > 0}
      <section aria-labelledby="instance-h">
        <h2 id="instance-h">For everyone here</h2>
        <p class="muted small">Made by whoever runs this CoDNA, for every script.</p>
        <ul class="list-rows">
          {#each data.instance as c (c.id)}{@render row(c, false)}{/each}
        </ul>
      </section>
    {/if}
  {/if}

  <p class="page-note">
    Yours are private to you until you share one. A connection's address and secret are pasted here, never to an AI,
    and nobody can read them back, you included.
  </p>
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-5); }
  .page > p { margin: 0; }
  section { display: flex; flex-direction: column; gap: var(--space-2); }
  section h2 { font-size: var(--step-1); margin: 0; padding: 0 10px; }
  section > p { margin: 0; padding: 0 10px; }
  .hint { max-width: 48ch; }

  /* A row: the chevron that opens it, its kind's tile, the name and its kind,
     one line of what it is for; at the right how it is and its switch. */
  .chev { display: grid; place-items: center; width: 16px; margin-right: -6px; color: var(--text-faint); transition: rotate var(--dur-1); }
  .chev :global(svg) { width: 14px; height: 14px; }
  .conn.open .chev { rotate: 90deg; }
  .kind { color: var(--text-muted); font-size: var(--step--1); }
  .conn.open { background: var(--bg-sunken); }
  .conn .list-row-more { padding-left: 66px; padding-right: 10px; display: flex; flex-direction: column; gap: var(--space-3); max-width: calc(var(--measure) + 66px); }
  .list-row-more p { margin: 0; }

  .status { display: inline-flex; align-items: center; gap: 6px; padding: 2px 8px; border-radius: 999px; font-size: var(--step--1); white-space: nowrap; }
  .status .dot { width: 7px; height: 7px; border-radius: 50%; background: currentColor; }
  .st-on { background: var(--success-bg); color: var(--success); }
  .st-off { background: var(--bg-sunken); color: var(--text-muted); }
  .st-off .dot { background: transparent; box-shadow: inset 0 0 0 1.5px currentColor; }
  .st-sign-in { background: var(--warn-bg); color: var(--warn); }
  .st-failing { background: var(--danger-bg); color: var(--danger); }

  .switch { display: inline-flex; align-items: center; padding: 0.3rem; border: 0; border-radius: var(--radius); background: transparent; cursor: pointer; }
  .switch:hover { background: var(--bg-hover); }
  .track { position: relative; width: 2rem; height: 1.15rem; border-radius: 999px; background: var(--border-strong); transition: background 0.15s; }
  .knob { position: absolute; top: 0.15rem; left: 0.15rem; width: 0.85rem; height: 0.85rem; border-radius: 999px; background: var(--bg-raised); transition: translate 0.15s; }
  .switch[aria-checked='true'] .track { background: var(--accent); }
  .switch[aria-checked='true'] .knob { translate: 0.85rem 0; }

  .facts { display: grid; grid-template-columns: 7rem 1fr; gap: var(--space-1) var(--space-3); margin: 0; }
  .facts dt { color: var(--text-muted); }
  .facts dd { margin: 0; min-width: 0; }
  code { overflow-wrap: anywhere; }
  .fail { color: var(--danger); }

  .address { display: grid; gap: var(--space-1); }
  /* Tops together, so New address sits level with Copy address when the
     address takes two lines. */
  .address-row { display: flex; gap: var(--space-2); align-items: flex-start; flex-wrap: wrap; }
  .address-row > :global(:first-child) { flex: 1 1 20rem; min-width: 0; }
  .acts { display: flex; gap: var(--space-2); flex-wrap: wrap; }

  .shared { display: flex; gap: var(--space-2); align-items: center; flex-wrap: wrap; }
  .chip { display: inline-flex; align-items: center; gap: 0.2rem; padding: 0.1rem 0.25rem 0.1rem 0.6rem; border-radius: 999px; background: var(--bg-code); }
  .chip .icon { display: inline-flex; border: 0; background: none; padding: 0.15rem; cursor: pointer; color: inherit; border-radius: 999px; }
  .chip .icon :global(svg) { width: 0.85rem; height: 0.85rem; }
  .share { display: flex; gap: var(--space-2); align-items: flex-end; flex-wrap: wrap; }

  .arrived { list-style: none; padding: 0; margin: 0; display: grid; gap: var(--space-2); }
  .arrived li { display: grid; gap: var(--space-1); }
  .body { margin: 0; padding: var(--space-2) var(--space-3); background: var(--bg-code); border-radius: var(--radius); font-size: 0.8rem; max-height: 16rem; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
