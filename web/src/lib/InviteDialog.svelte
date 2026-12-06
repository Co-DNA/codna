<script lang="ts">
  import { tick } from 'svelte';
  import X from '@lucide/svelte/icons/x';
  import { api } from '$lib/api';
  import RecipientInput, { type Recipient } from '$lib/RecipientInput.svelte';
  import { ApiError } from '$lib/types';

  /** Inviting people from the workspace to a meeting still on: a person or a
   *  group at a time, chosen as for sharing. Each gets the meeting's page
   *  shared to read, so they join under their own name, and an invitation:
   *  an inbox item, and a banner with Join in any CoDNA page they have open
   *  while the meeting is on. Guests outside the workspace use the guest
   *  link instead. */
  let {
    documentId,
    title,
    open = $bindable(false),
  }: { documentId: string; title: string; open?: boolean } = $props();

  let el = $state<HTMLDialogElement>();
  let picker = $state<ReturnType<typeof RecipientInput>>();
  let recipient = $state<Recipient | null>(null);
  let busy = $state(false);
  let error = $state<string | null>(null);
  let invited = $state<string[]>([]);

  $effect(() => {
    if (!el) return;
    if (open && !el.open) {
      recipient = null;
      error = null;
      invited = [];
      el.showModal();
      tick().then(() => picker?.focus());
    } else if (!open && el.open) {
      el.close();
    }
  });

  async function invite(event: SubmitEvent) {
    event.preventDefault();
    if (!recipient) {
      error = 'Choose a person or a group to invite.';
      return;
    }
    busy = true;
    error = null;
    try {
      const result = await api.inviteToMeeting(documentId, [recipient.ref]);
      if (result.skipped.length > 0) {
        error = `${recipient.label} could not be invited: ${result.skipped[0].reason}.`;
      } else {
        invited = [...invited, ...result.invited.map((i) => i.name || recipient!.label)];
        recipient = null;
        await tick();
        picker?.focus();
      }
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not invite them.';
    } finally {
      busy = false;
    }
  }
</script>

<dialog bind:this={el} class="invite" aria-labelledby="invite-title" onclose={() => { if (!el?.open) open = false; }}>
  <header>
    <h2 id="invite-title">Invite people to “{title}”</h2>
    <button class="icon-btn" aria-label="Close" onclick={() => (open = false)}><X /></button>
  </header>
  <p class="small muted">
    They can join from the meeting's page, which they are given to read, and see an invitation with Join in CoDNA
    while the meeting is on.
  </p>

  <form class="line" onsubmit={invite}>
    <RecipientInput bind:this={picker} bind:recipient label="Whom to invite" />
    <button class="btn btn-primary" type="submit" disabled={busy}>Invite</button>
  </form>

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
  {#if invited.length > 0}
    <p class="small" role="status" data-testid="invited">Invited: {invited.join(', ')}.</p>
  {/if}
</dialog>

<style>
  .invite {
    width: min(34rem, calc(100vw - 2 * var(--space-4)));
    margin-top: 10vh;
    padding: var(--space-5);
    overflow: visible;
  }
  .invite[open] { display: flex; flex-direction: column; gap: var(--space-4); }
  header { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
  h2 { font-size: var(--step-1); overflow-wrap: anywhere; }
  p { margin: 0; }
  .line { display: flex; gap: var(--space-2); flex-wrap: wrap; align-items: flex-start; }
</style>
