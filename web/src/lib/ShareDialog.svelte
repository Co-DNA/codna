<script lang="ts">
  import { tick } from 'svelte';
  import Bot from '@lucide/svelte/icons/bot';
  import Check from '@lucide/svelte/icons/check';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import Copy from '@lucide/svelte/icons/copy';
  import Link from '@lucide/svelte/icons/link';
  import Lock from '@lucide/svelte/icons/lock';
  import Users from '@lucide/svelte/icons/users';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { ask } from '$lib/confirm.svelte';
  import MenuButton, { type MenuItem } from '$lib/Menu.svelte';
  import RecipientInput, { type Recipient } from '$lib/RecipientInput.svelte';
  import SharePopover from '$lib/SharePopover.svelte';
  import { session } from '$lib/session.svelte';
  import { agentTitle, initialsOf, principalName } from '$lib/sharing';
  import TagInput from '$lib/TagInput.svelte';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type DataSource, type Doc, type Grant, type SharePreview, type ShareResult } from '$lib/types';

  /** Sharing one page, and saying plainly who can read it: the people with
   *  access, the AI tools that can, and the linked pages a new reader still
   *  cannot open. Whom and whether they may edit is one step; when the page
   *  links to pages the recipient could not open, those are offered,
   *  unticked; otherwise it is shared at once. */
  let {
    document: doc,
    open = $bindable(false),
    anchor,
    onchanged,
  }: {
    document: Doc;
    open?: boolean;
    /** The Share button it hangs from. */
    anchor?: HTMLElement | null;
    /** After access changed: a share, a raise, a removal. */
    onchanged?: () => void;
  } = $props();

  let picker = $state<ReturnType<typeof RecipientInput>>();
  let recipient = $state<Recipient | null>(null);
  let permission = $state<'read' | 'write'>('read');
  /** An agent is given read, and reads for whoever talks to it (adr/0021). */
  const toAgent = $derived(recipient?.kind === 'agent');
  $effect(() => {
    if (toAgent) permission = 'read';
  });
  let preview = $state<SharePreview | null>(null);
  /** Whom the preview was made for: whom the linked pages are named for and
   *  a share then goes to. The field stays editable while they wait, and
   *  naming someone else in it goes back to the form, for Share to ask
   *  about them: the pages one person cannot open, left out, are never
   *  suggested for that person again, so they must not be recorded against
   *  another. */
  let previewFor = $state<Recipient | null>(null);
  const sameRecipient = (a: Recipient | null, b: Recipient | null) => !!a && !!b && a.kind === b.kind && a.ref === b.ref;
  function setRecipient(next: Recipient | null) {
    recipient = next;
    if (preview && !sameRecipient(next, previewFor)) {
      preview = null;
      previewFor = null;
    }
  }
  let chosen = $state<Set<string>>(new Set());
  let access = $state<Grant[]>([]);
  /** Connections whose data the page holds (adr/0038): only those who may see
   *  each one's data open it, whoever it is shared with. */
  let holdsDataFrom = $state<DataSource[]>([]);
  let busy = $state(false);
  let error = $state<string | null>(null);
  let notice = $state<string | null>(null);

  let tagTags = $state<string[]>([]);
  let tagResult = $state<ShareResult | null>(null);

  const me = $derived(session.user?.id);
  const asking = $derived(!!preview && preview.suggestions.length > 0);
  // People and groups first; agent accounts are AI tools, listed with them.
  const people = $derived(access.filter((g) => !g.principal.agent));
  const agents = $derived(access.filter((g) => g.principal.agent));

  function opened() {
    recipient = null;
    permission = 'read';
    preview = null;
    previewFor = null;
    error = notice = null;
    tagResult = null;
    tagTags = doc.tags.slice(0, 1);
    void loadAccess();
    tick().then(() => picker?.focus());
  }

  async function loadAccess() {
    try {
      const got = await api.access(doc.id);
      access = got.access;
      holdsDataFrom = got.holds_data_from ?? [];
    } catch {
      access = [];
      holdsDataFrom = [];
    }
  }

  const words = (p: string) => (p === 'write' ? 'Can edit' : 'Can read');
  const refs = (list: DataSource[]) =>
    list.map((d) => (d.removed ? `a removed connection of ${d.owner ?? 'its owner'}` : d.ref)).join(', ');

  async function share(event: SubmitEvent) {
    event.preventDefault();
    const to = recipient;
    if (!to) {
      error = 'Choose a person or a group to share with.';
      return;
    }
    busy = true;
    error = notice = null;
    try {
      const p = await api.sharePreview(doc.id, to.ref, permission);
      // Someone else named while it was asked: nothing shared, and Share
      // asks about them.
      if (!sameRecipient(recipient, to)) return;
      // Shared or not, the page stays hidden from them until each
      // connection whose data it holds is shared with them too: said before
      // anything is, and still there once it is.
      if (p.unseen?.length) {
        notice = `${to.label} will not see this page until ${refs(p.unseen)} ${p.unseen.length === 1 ? 'is' : 'are'} shared with them to see ${p.unseen.length === 1 ? 'its' : 'their'} data: it holds data from ${p.unseen.length === 1 ? 'that connection' : 'those connections'}.`;
      }
      const has = p.current_permission ?? (p.already_has_access ? 'read' : '');
      if (has === 'write' || (has && has === permission)) {
        // Through a group, they are not in the list below by name: say which
        // entry it is.
        const through = p.through ? `; it is shared with ${p.through.name || p.through.label}` : '';
        notice = `${to.label} ${has === 'write' ? 'can already edit' : 'can already read'} this page${through}.`;
        return;
      }
      if (p.suggestions.length === 0) {
        preview = p;
        previewFor = to;
        await grant();
        return;
      }
      // Linked pages are offered, unticked: sharing more than was asked for
      // should take a deliberate click, not an unnoticed default.
      preview = p;
      previewFor = to;
      chosen = new Set();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not share.';
    } finally {
      busy = false;
    }
  }

  async function grant() {
    const to = previewFor;
    if (!preview || !to) return;
    busy = true;
    error = null;
    try {
      const declined = preview.suggestions.map((s) => s.document.address).filter((a) => !chosen.has(a));
      const documents = [doc.address, ...chosen];
      const result = await api.share({ documents, recipient: to.ref, permission, declined });
      const n = result.granted.length;
      const name = result.recipient?.name || to.label;
      if (n > 0) toast.success(`Shared ${n === 1 ? 'it' : `${n} pages`} with ${name}`);
      // Nothing granted: they had it already (by their own share, which the
      // preview may not have known of), or it could not be shared now.
      else if (result.skipped.every((s) => s.reason === 'recipient already has access')) {
        toast.info(`${name} could already open ${documents.length === 1 ? 'it' : 'them'}`);
      } else toast.error(`Nothing was shared with ${name}: ${result.skipped[0].reason}`);
      preview = null;
      previewFor = null;
      recipient = null;
      await loadAccess();
      onchanged?.();
      picker?.focus();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not share.';
    } finally {
      busy = false;
    }
  }

  // "Share these too": every linked page, with this one.
  function grantAll() {
    if (!preview) return;
    chosen = new Set(preview.suggestions.map((s) => s.document.address));
    void grant();
  }

  function toggle(address: string) {
    const next = new Set(chosen);
    if (next.has(address)) next.delete(address);
    else next.add(address);
    chosen = next;
  }

  async function shareByTag() {
    if (!recipient || !tagTags.length) return;
    busy = true;
    error = null;
    tagResult = null;
    try {
      tagResult = await api.shareByTag({ tags: tagTags, recipient: recipient.ref, permission });
      const n = tagResult.granted.length;
      toast.success(n ? `Shared ${n} page${n === 1 ? '' : 's'} with ${recipient.label}` : 'Nothing new to share');
      await loadAccess();
      onchanged?.();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not share.';
    } finally {
      busy = false;
    }
  }

  const nameOf = (g: Grant) => principalName(g.principal);
  const you = (id: string | undefined) => (id && id === me ? ' (you)' : '');
  function detailOf(g: Grant): string {
    const reason = reasonWords[g.reason];
    let who: string;
    if (g.principal.type === 'user') who = g.principal.label;
    else if (g.principal.label === 'group:everyone') who = 'Every person here';
    else who = 'A group';
    return reason ? `${who}, ${reason}` : who;
  }
  // How a grant came about, when it was not by hand.
  const reasonWords: Record<string, string> = {
    bulk_tag: 'shared by tag',
    link_suggestion: 'along with a page that links here',
    script: 'by an automation',
    import: 'on import',
    folder: 'with its folder',
    meeting_invite: 'invited to the meeting',
  };

  // What can be done to someone's access from their row: a reader can be
  // made an editor (a share never lowers access: removing it does), and a
  // grant taken back by whoever may. An agent is only ever given read.
  function itemsFor(g: Grant): MenuItem[] {
    const items: MenuItem[] = [];
    if (g.permission === 'read' && !g.principal.agent) {
      items.push({ label: 'Can edit', hint: 'can share it too', onselect: () => raise(g) });
    }
    if (g.can_revoke) {
      if (items.length) items.push({ kind: 'separator' });
      items.push({ label: 'Remove access', danger: true, onselect: () => revoke(g) });
    }
    return items;
  }

  async function raise(g: Grant) {
    const name = nameOf(g);
    error = null;
    try {
      // By label: the email or group:slug a share names them by.
      await api.share({ documents: [doc.address], recipient: g.principal.label, permission: 'write' });
      await loadAccess();
      onchanged?.();
      toast.success(`${name} can edit it now`);
    } catch (err) {
      error = err instanceof ApiError ? err.message : `Could not let ${name} edit it.`;
    }
  }

  async function revoke(g: Grant) {
    const name = nameOf(g);
    if (!(await ask({ title: `Remove ${name}'s access?`, confirmLabel: 'Remove', danger: true }))) return;
    error = null;
    try {
      // By id: the label is a display string ("group:ops").
      await api.revoke(doc.id, g.principal.id);
      await loadAccess();
      onchanged?.();
      toast.success(`Removed ${name}'s access`);
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not remove that access.';
    }
  }

  async function copy(text: string, done: string) {
    try {
      await navigator.clipboard.writeText(text);
      toast.success(done);
    } catch {
      toast.error('The clipboard is not available here');
    }
  }
</script>

{#snippet permission_(g: Grant)}
  {@const items = itemsFor(g)}
  {#if items.length}
    <MenuButton
      {items}
      label="Access for {nameOf(g)}"
      ariaLabel="{words(g.permission)}: change {nameOf(g)}'s access"
      triggerClass="btn perm"
      placement="bottom-end"
    >
      {#snippet trigger()}{words(g.permission)}<ChevronDown />{/snippet}
    </MenuButton>
  {:else}
    <!-- Somebody else shared it: only they or the owner take it back. -->
    <span class="perm plain" title="Shared by someone else: only they or the owner can change it">{words(g.permission)}</span>
  {/if}
{/snippet}

<SharePopover bind:open {anchor} labelledby="share-title" onopen={opened}>
  <h2 id="share-title">Share “{doc.title}”</h2>

  <form class="invite" onsubmit={share}>
    <RecipientInput
      bind:this={picker}
      bind:recipient={() => recipient, setRecipient}
      label="Share with people, groups or agent accounts"
      placeholder="Add people, groups or agents"
    />
    <select class="input select" bind:value={permission} aria-label="Permission">
      <option value="read">Can read</option>
      <option value="write" disabled={toAgent}>Can edit</option>
    </select>
    <!-- While linked pages wait for an answer below, that is the one action. -->
    <button class="btn btn-primary" type="submit" disabled={busy || asking}>Share</button>
  </form>
  {#if toAgent}
    <p class="hint">{#if recipient?.askers}{recipient.askers} {recipient.askers === 1 ? 'person' : 'people'} can ask {recipient.label} and can learn what this page says from it; so can anyone who talks to it elsewhere.{:else}Anyone who can talk to {recipient?.label} can get this page from it.{/if} An agent account is given read.</p>
  {:else if permission === 'write'}
    <p class="hint">People who can edit it can share it too. To keep who sees it up to you, give read.</p>
  {/if}
  {#if holdsDataFrom.length}
    <p class="hint">It holds data from {refs(holdsDataFrom)}: only people who may see that data open it, whoever it is shared with.</p>
  {/if}

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
  {#if notice}<p class="notice" role="status">{notice}</p>{/if}

  {#if preview && asking}
    <section class="linked" aria-labelledby="linked-h">
      <h3 class="sec-label" id="linked-h">Linked pages {previewFor?.label} cannot open yet</h3>
      <!-- Dashed, not red: not being able to open a page is a fact, not an
           error. Each is ticked on its own; none is to begin with. -->
      <ul class="chips">
        {#each preview.suggestions as s (s.document.address)}
          {@const on = chosen.has(s.document.address)}
          <li>
            <label class="out-of-reach" class:on title={s.document.title}>
              <input class="sr-only" type="checkbox" checked={on} onchange={() => toggle(s.document.address)} />
              {#if on}<Check />{:else}<Lock />{/if}
              <span class="addr">{s.document.address}</span>
            </label>
          </li>
        {/each}
      </ul>
      <div class="confirm">
        <button class="btn btn-primary" onclick={grant} disabled={busy}>
          {chosen.size === 0 ? 'Share this page only' : `Share ${1 + chosen.size} pages`}
        </button>
        {#if chosen.size < preview.suggestions.length}
          <button class="btn btn-outline" onclick={grantAll} disabled={busy}>
            {preview.suggestions.length === 1 ? 'Share it too' : 'Share these too'}
          </button>
        {/if}
        <!-- Back to the form, nothing shared: "Cancel" read as skipping only
             the linked pages. -->
        <button class="btn" onclick={() => { preview = null; previewFor = null; }} disabled={busy}>Back</button>
      </div>
      <p class="hint">Pages you leave out won't be suggested for {previewFor?.label} again.</p>
    </section>
  {/if}

  <section aria-labelledby="access-h">
    <h3 class="sec-label" id="access-h">People with access</h3>
    <ul class="rows access">
      {#if doc.creator}
        <li class="prow">
          <span class="ava" aria-hidden="true">{initialsOf(doc.creator.name || doc.creator.email)}</span>
          <span class="who"><span class="name">{doc.creator.name || doc.creator.email}{you(doc.creator.id)}</span><span class="detail">{doc.creator.email}</span></span>
          <span class="perm plain">Owner</span>
        </li>
      {/if}
      {#each people as g (g.principal.id)}
        <li class="prow">
          <span class="ava" aria-hidden="true">
            {#if g.principal.type === 'group'}<Users />{:else}{initialsOf(nameOf(g))}{/if}
          </span>
          <span class="who">
            <span class="name">{g.principal.label === 'group:everyone' && session.org ? `Everyone at ${session.org}` : nameOf(g)}{you(g.principal.id)}</span>
            <span class="detail">{detailOf(g)}</span>
          </span>
          {@render permission_(g)}
        </li>
      {/each}
    </ul>
    <!-- An agent account reads for whoever talks to it: a page only one can
         read is not one only its owner can see. -->
    {#if access.length === 0}
      <p class="hint">Nobody else yet: only {doc.creator?.id === me ? 'you' : doc.creator ? doc.creator.name : 'its owner'} can see it.</p>
    {:else if people.length === 0}
      <p class="hint">
        No other people yet, but {agents.length === 1 ? 'the agent account' : `the ${agents.length} agent accounts`} below
        can read it, and so can whoever talks to {agents.length === 1 ? 'it' : 'them'}.
      </p>
    {/if}
  </section>

  <section aria-labelledby="ai-h">
    <h3 class="sec-label" id="ai-h">AI tools that can read it</h3>
    <ul class="rows">
      {#each agents as g (g.principal.id)}
        <li class="prow">
          <span class="ava ai" aria-hidden="true">{initialsOf(nameOf(g)).slice(0, 1)}</span>
          <span class="who">
            <span class="name wrap">{agentTitle(nameOf(g), g.principal.responsible, me)}</span>
            <span class="detail wrap">An agent account: whoever talks to it can read this</span>
          </span>
          {@render permission_(g)}
        </li>
      {/each}
      <li class="prow via">
        <span class="ava ai tools" aria-hidden="true"><Bot /></span>
        <span class="who">Claude, ChatGPT and other connected tools read as the person using them</span>
      </li>
    </ul>
    <p class="line">Each person's AI tools can read what that person can.</p>
  </section>

  <details class="bytag">
    <summary class="btn disclose"><ChevronRight /> Share by tag</summary>
    <p class="hint">
      Every page you can share that carries all of these tags, with whoever is chosen above. Once: to keep doing
      it as pages are tagged, ask your agent for an automation.
    </p>
    <TagInput bind:tags={tagTags} label="Tags to share" placeholder="Add a tag…" />
    <div>
      <button class="btn btn-outline" onclick={shareByTag} disabled={busy || !recipient || tagTags.length === 0}>Share everything tagged</button>
    </div>
    {#if tagResult}
      <div class="outcome" aria-live="polite">
        {#if tagResult.granted.length}
          <p class="small">Shared with {tagResult.recipient.name || tagResult.recipient.label}:</p>
          <ul>
            {#each tagResult.granted as g (g.id)}<li><a href={docHref(g.address)}>{g.title}</a></li>{/each}
          </ul>
        {:else}
          <p class="hint">Nothing new was shared.</p>
        {/if}
        {#if tagResult.skipped.length}
          <p class="hint">Skipped:</p>
          <ul>
            {#each tagResult.skipped as sk (sk.ref)}<li class="small"><span class="mono">{sk.ref}</span> <span class="faint">— {sk.reason}</span></li>{/each}
          </ul>
        {/if}
      </div>
    {/if}
  </details>

  <footer class="foot">
    <button class="btn" onclick={() => copy(new URL(docHref(doc.address), location.origin).href, 'Link copied')}><Link /> Copy link</button>
    <button class="btn" onclick={() => copy(doc.address, `Copied ${doc.address}`)}><Copy /> Copy address</button>
  </footer>
</SharePopover>

<style>
  p { margin: 0; }
  .linked { margin-top: 0; }
  .ava.tools { background: transparent; box-shadow: inset 0 0 0 1px var(--border); }
  .via { color: var(--text-muted); font-size: var(--step--1); line-height: 18px; }
  .line { margin-top: 2px; color: var(--text-muted); font-size: var(--step--1); }

  /* Dashed, with a lock: out of reach. Ticked, solid, with a check. */
  .chips { list-style: none; display: flex; flex-wrap: wrap; gap: 6px; margin: 6px 0 0; padding: 0; }
  .chips li { max-width: 100%; }
  .out-of-reach {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    max-width: 100%;
    height: 24px;
    padding: 0 8px;
    border: 1px dashed var(--border-strong);
    border-radius: var(--radius-sm);
    color: var(--text-muted);
    font-size: var(--step--1);
    cursor: pointer;
  }
  .out-of-reach:hover { background: var(--bg-hover); }
  .out-of-reach.on { border-style: solid; background: var(--bg-active); color: var(--text); }
  .out-of-reach:has(:focus-visible) { outline: 2px solid var(--focus); outline-offset: 2px; }
  .out-of-reach :global(svg) { flex: none; width: 13px; height: 13px; color: var(--text-faint); }
  .out-of-reach.on :global(svg) { color: var(--text-muted); }
  .out-of-reach .addr { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .confirm { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 10px; }

  .bytag { margin-top: 14px; }
  .disclose { margin-left: -6px; padding: 0 5px; gap: 6px; color: var(--text-muted); list-style: none; }
  .disclose::-webkit-details-marker { display: none; }
  .disclose :global(svg) { width: 16px; height: 16px; transition: rotate 0.16s cubic-bezier(0.2, 0, 0, 1); }
  .bytag[open] > .disclose :global(svg) { rotate: 90deg; }
  .bytag > :global(* + *) { margin-top: 10px; }
  .outcome ul { list-style: none; margin: 4px 0 0; padding: 0; display: flex; flex-direction: column; gap: 4px; }

  /* Copy link and Copy address, above a rule, to the popover's edges. */
  .foot { display: flex; gap: 4px; margin: 14px -14px -14px; padding: 8px 10px; border-top: 1px solid var(--border); }
  :global(.share-pop.sheet) .foot { margin-bottom: -20px; }
</style>
