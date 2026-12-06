<script lang="ts">
  import Video from '@lucide/svelte/icons/video';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { invites } from '$lib/invites.svelte';
  import { inbox } from '$lib/inbox.svelte';
  import { openCall } from '$lib/recordings';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type MeetingInvite } from '$lib/types';

  /** "Dana invites you to Weekly sync", in whatever page the person has open,
   *  for as long as the meeting is on. Join opens the call as the meeting's
   *  page does; either answer marks the invitation read. */

  async function answered(invite: MeetingInvite) {
    invites.drop(invite.id);
    try {
      await api.markRead(invite.id);
      void inbox.refresh();
    } catch {
      // Left unread, it comes back on the next refresh; nothing worse.
    }
  }

  async function join(invite: MeetingInvite) {
    try {
      const opened = await openCall(async () => (await api.joinMeeting(invite.document_id)).url);
      if (!opened) toast.error('The browser would not open a new tab. Allow pop-ups for this site, or join from the page.');
      await answered(invite);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Could not open the call.');
      if (err instanceof ApiError && err.status === 409) await answered(invite);
    }
  }
</script>

{#if invites.list.length > 0}
  <div class="invites" role="region" aria-label="Meeting invitations">
    {#each invites.list as invite (invite.id)}
      <div class="invite" data-testid="meeting-invite">
        <Video />
        <p>
          <strong>{invite.invited_by || 'Someone'}</strong> invites you to
          <a href={docHref(invite.address)}>{invite.title}</a>
        </p>
        <span class="actions">
          <button class="btn btn-primary small" onclick={() => join(invite)}>Join</button>
          <button class="btn small" onclick={() => answered(invite)}>Dismiss</button>
        </span>
      </div>
    {/each}
  </div>
{/if}

<style>
  /* Placed and padded by the layout, in a row of its own above the page. */
  .invites { display: flex; flex-direction: column; align-items: center; gap: var(--space-2); }
  .invite {
    width: 100%;
    max-width: var(--content-max);
    display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2) var(--space-3);
    padding: var(--space-2) var(--space-3); border: 1px solid var(--accent); border-radius: var(--radius);
    background: color-mix(in srgb, var(--accent) 10%, var(--bg-raised));
  }
  .invite p { margin: 0; flex: 1; min-width: 12rem; overflow-wrap: anywhere; }
  .actions { display: flex; gap: var(--space-2); }
</style>
