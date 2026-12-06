<script lang="ts">
  import { tick } from 'svelte';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import Users from '@lucide/svelte/icons/users';
  import { api } from '$lib/api';
  import { folderHref } from '$lib/address';
  import { choose } from '$lib/confirm.svelte';
  import MenuButton from '$lib/Menu.svelte';
  import RecipientInput, { type Recipient } from '$lib/RecipientInput.svelte';
  import SharePopover from '$lib/SharePopover.svelte';
  import { initialsOf, principalName } from '$lib/sharing';
  import { folderName, spaceLabel } from '$lib/spaces';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type FolderShare, type Principal, type Space } from '$lib/types';

  /** Sharing a whole folder of one's own, standing: every page of theirs in
   *  it now and every page they put there later (docs/adr/0014). Opened from
   *  a folder's page, and from an import once its pages have landed, since
   *  they are private until then. Below, whom it is shared with already. */
  let {
    folder,
    open = $bindable(false),
    anchor,
  }: {
    folder: string;
    open?: boolean;
    /** The button it hangs from. */
    anchor?: HTMLElement | null;
  } = $props();

  let picker = $state<ReturnType<typeof RecipientInput>>();
  let recipient = $state<Recipient | null>(null);
  let permission = $state<'read' | 'write'>('read');
  /** An agent is given read, and reads for whoever talks to it (adr/0021). */
  const toAgent = $derived(recipient?.kind === 'agent');
  $effect(() => {
    if (toAgent) permission = 'read';
  });
  let shares = $state<FolderShare[]>([]);
  let busy = $state(false);
  let error = $state<string | null>(null);

  // "wiki:engineering", or "wiki:" for the whole space.
  const space = $derived(folder.slice(0, folder.indexOf(':')) as Space);
  const path = $derived(folder.slice(folder.indexOf(':') + 1));
  const nameOf = (s: string, p: string) => (p ? folderName(s, p) : spaceLabel(s));
  const name = $derived(nameOf(space, path));

  // Shared as this folder, and as a folder above it, which reaches here too.
  const here = $derived(shares.filter((s) => s.folder === folder));
  const above = $derived(
    shares.filter((s) => {
      const [sSpace, sPath] = [s.folder.slice(0, s.folder.indexOf(':')), s.folder.slice(s.folder.indexOf(':') + 1)];
      return s.folder !== folder && sSpace === space && (sPath === '' || path.startsWith(`${sPath}/`));
    }),
  );

  function opened() {
    recipient = null;
    permission = 'read';
    error = null;
    void load();
    tick().then(() => picker?.focus());
  }

  async function load() {
    try {
      shares = (await api.folderShares()).folder_shares;
    } catch {
      shares = [];
    }
  }

  const words = (p: string) => (p === 'write' ? 'Can edit' : 'Can read');
  function detailOf(p: Principal): string {
    if (p.agent) return 'An agent account';
    if (p.type === 'user') return p.label;
    return p.label === 'group:everyone' ? 'Every person here' : 'A group';
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!recipient) return;
    busy = true;
    error = null;
    try {
      const result = await api.shareFolder({ folder, recipient: recipient.ref, permission });
      const n = result.granted?.length ?? 0;
      toast.success(`Shared ${folder} with ${recipient.label}${n ? ` — ${n} page${n === 1 ? '' : 's'} so far` : ''}`);
      recipient = null;
      await load();
      picker?.focus();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not share the folder.';
    } finally {
      busy = false;
    }
  }

  async function remove(s: FolderShare) {
    const who = principalName(s.principal);
    const answer = await choose({
      title: `Stop sharing ${name} with ${who}?`,
      body:
        `Pages you put here from now on won't be shared with ${who}. ` +
        'The ones it has shared already can stay shared, or go too. A page you shared with them by hand stays shared either way.',
      alternativeLabel: 'Keep them shared',
      confirmLabel: 'Take them back',
      danger: true,
    });
    if (answer === 'cancel') return;
    error = null;
    try {
      // By id: the label is a display string ("group:ops").
      const { revoked } = await api.unshareFolder(folder, s.principal.id, answer === 'confirm');
      await load();
      toast.success(
        answer === 'confirm'
          ? `Stopped sharing ${name} with ${who}${revoked ? `, and took back ${revoked} page${revoked === 1 ? '' : 's'}` : ''}`
          : `Stopped sharing ${name} with ${who}; what it shared stays shared`,
      );
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not stop sharing the folder.';
    }
  }
</script>

{#snippet avatar(p: Principal)}
  <span class="ava" class:ai={p.agent} aria-hidden="true">
    {#if p.type === 'group'}<Users />{:else}{initialsOf(principalName(p)).slice(0, p.agent ? 1 : 2)}{/if}
  </span>
{/snippet}

<SharePopover bind:open {anchor} labelledby="folder-share-title" onopen={opened}>
  <h2 id="folder-share-title">{path ? 'Share this folder' : 'Share this space'}</h2>
  <p class="intro">
    Every page of yours in <strong>{name}</strong> <code class="addr">{folder}</code> and beneath it, and every page you
    put there later. Pages other people keep here stay theirs to share.
  </p>

  <form class="invite" onsubmit={submit}>
    <RecipientInput bind:this={picker} bind:recipient label="Share with people, groups or agent accounts" placeholder="Add people, groups or agents" />
    <select class="input select" bind:value={permission} aria-label="Permission">
      <option value="read">Can read</option>
      <option value="write" disabled={toAgent}>Can edit</option>
    </select>
    <button type="submit" class="btn btn-primary" disabled={busy || !recipient}>{busy ? 'Sharing…' : 'Share folder'}</button>
  </form>
  {#if toAgent}
    <p class="hint">{#if recipient?.askers}{recipient.askers} {recipient.askers === 1 ? 'person' : 'people'} can ask {recipient.label} and can learn what these pages say from it; so can anyone who talks to it elsewhere.{:else}Anyone who can talk to {recipient?.label} can get these pages from it.{/if} An agent account is given read.</p>
  {:else if permission === 'write'}
    <p class="hint">People who can edit a page can share it too. To keep who sees them up to you, give read.</p>
  {/if}

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  <section aria-labelledby="folder-access-h">
    <h3 class="sec-label" id="folder-access-h">Shared as a folder</h3>
    {#if here.length + above.length > 0}
      <ul class="rows access">
        {#each here as s (s.id)}
          <li class="prow">
            {@render avatar(s.principal)}
            <span class="who"><span class="name">{principalName(s.principal)}</span><span class="detail">{detailOf(s.principal)}</span></span>
            <MenuButton
              items={[{ label: 'Stop sharing…', danger: true, onselect: () => remove(s) }]}
              label="Folder share with {principalName(s.principal)}"
              ariaLabel="{words(s.permission)}: change sharing with {principalName(s.principal)}"
              triggerClass="btn perm"
              placement="bottom-end"
            >
              {#snippet trigger()}{words(s.permission)}<ChevronDown />{/snippet}
            </MenuButton>
          </li>
        {/each}
        {#each above as s (s.id)}
          {@const sSpace = s.folder.slice(0, s.folder.indexOf(':')) as Space}
          {@const sPath = s.folder.slice(s.folder.indexOf(':') + 1)}
          <li class="prow">
            {@render avatar(s.principal)}
            <span class="who">
              <span class="name">{principalName(s.principal)}</span>
              <span class="detail">{detailOf(s.principal)}, with <a href={folderHref(sSpace, sPath)}>{nameOf(sSpace, sPath)}</a></span>
            </span>
            <!-- Shared with a folder above: ended there, not here. -->
            <span class="perm plain" title="Shared with {nameOf(sSpace, sPath)}: stop it there">{words(s.permission)}</span>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="hint">Not shared as a folder yet. Its pages may still be shared one by one.</p>
    {/if}
  </section>
</SharePopover>

<style>
  p { margin: 0; }
  .intro { margin: 0 0 12px; color: var(--text-muted); font-size: var(--step--1); }
  code { overflow-wrap: anywhere; }
</style>
