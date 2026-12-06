<script lang="ts">
  import { tick } from 'svelte';
  import X from '@lucide/svelte/icons/x';
  import { api } from '$lib/api';
  import { scheduleMeeting } from '$lib/meetings';
  import { meetingTitle, plannedFor } from '$lib/recordings';
  import { toast } from '$lib/toast.svelte';
  import { ApiError } from '$lib/types';

  /** Planning a meeting for a time (docs/meetings.md): a name, a day and a
   *  time, in the person's own time zone. Its page is filed at once, with the
   *  guest link to send now and people to invite; its call opens ten minutes
   *  before the time.
   *
   *  With `move`, the same dialog gives a planned meeting another time, before
   *  its call opens: the day and time it has now, to change, or Start now. The
   *  guest link stays the same. */
  let {
    open = $bindable(false),
    move,
  }: {
    open?: boolean;
    move?: { documentId: string; startsAt: string; onmoved: () => void };
  } = $props();

  let el = $state<HTMLDialogElement>();
  let nameField = $state<HTMLInputElement>();
  let name = $state('');
  let day = $state('');
  let time = $state('10:00');
  let busy = $state(false);
  let error = $state<string | null>(null);

  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  const two = (n: number) => String(n).padStart(2, '0');
  const isoDay = (d: Date) => `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;

  /** The moment the fields say, in the person's own time; null until both are filled. */
  const at = $derived.by(() => {
    if (!day || !time) return null;
    const [y, m, d] = day.split('-').map(Number);
    const [hh, mm] = time.split(':').map(Number);
    const when = new Date(y, m - 1, d, hh, mm);
    return Number.isNaN(when.getTime()) ? null : when;
  });

  /** "Tomorrow at 15:30, in your time zone (Asia/Tbilisi)." */
  const whenLine = $derived.by(() => {
    if (!at) return `In your time zone (${zone}).`;
    const words = plannedFor(at);
    return `${words[0].toUpperCase()}${words.slice(1)}, in your time zone (${zone}).`;
  });

  $effect(() => {
    if (!el) return;
    if (open && !el.open) {
      // Tomorrow at ten, to change; or the time a meeting being moved has now.
      const from = move ? new Date(move.startsAt) : new Date();
      if (!move) from.setDate(from.getDate() + 1);
      name = '';
      day = isoDay(from);
      time = move ? `${two(from.getHours())}:${two(from.getMinutes())}` : '10:00';
      error = null;
      el.showModal();
      tick().then(() => nameField?.focus());
    } else if (!open && el.open) {
      el.close();
    }
  });

  async function plan(event: SubmitEvent) {
    event.preventDefault();
    if (!at) {
      error = 'Choose a day and a time.';
      return;
    }
    if (at.getTime() < Date.now() - 60_000) {
      error = 'That time has passed. Choose one to come.';
      return;
    }
    if (move) return moveTo(at);
    busy = true;
    error = null;
    try {
      await scheduleMeeting(name, at);
      open = false;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'The meeting could not be planned.';
    } finally {
      busy = false;
    }
  }

  /** Moves the meeting to `when`: now opens its call at once. */
  async function moveTo(when: Date | null) {
    if (!move) return;
    busy = true;
    error = null;
    try {
      const target = when ?? new Date();
      await api.moveMeeting(move.documentId, { starts_at: target.toISOString(), time_zone: zone });
      toast.success(when ? `Moved to ${plannedFor(target)}. The guest link stays the same.` : 'The call is open. Join it from this page.');
      open = false;
      move.onmoved();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'The meeting could not be moved.';
    } finally {
      busy = false;
    }
  }
</script>

<dialog bind:this={el} class="schedule" aria-labelledby="schedule-title" onclose={() => { if (!el?.open) open = false; }}>
  <header>
    <h2 id="schedule-title">{move ? 'Change the time' : 'Schedule a meeting'}</h2>
    <button class="icon-btn" aria-label="Close" onclick={() => (open = false)}><X /></button>
  </header>
  <p class="small muted">
    {#if move}
      The guest link stays the same, and the people invited are told the new time. The call opens ten minutes
      before it.
    {:else}
      Its page is made now, with the guest link to send and people to invite. The call opens ten minutes before
      the time.
    {/if}
  </p>

  <form onsubmit={plan} novalidate>
    {#if !move}
      <label class="field">
        <span>Name</span>
        <input bind:this={nameField} class="input" bind:value={name} maxlength="200" autocomplete="off"
          placeholder={at ? meetingTitle(at) : 'Meeting'} />
      </label>
    {/if}
    <div class="when">
      <label class="field">
        <span>Day</span>
        <input class="input" type="date" bind:value={day} min={isoDay(new Date())} required />
      </label>
      <label class="field">
        <span>Time</span>
        <input class="input" type="time" bind:value={time} step="300" required />
      </label>
    </div>
    <p class="small muted" data-testid="schedule-when">{whenLine}</p>
    {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
    <div class="actions">
      {#if move}
        <button class="btn btn-primary" type="submit" disabled={busy}>{busy ? 'Moving…' : 'Move'}</button>
        <button class="btn btn-outline" type="button" onclick={() => moveTo(null)} disabled={busy}>Start now</button>
      {:else}
        <button class="btn btn-primary" type="submit" disabled={busy}>{busy ? 'Scheduling…' : 'Schedule'}</button>
      {/if}
      <button class="btn" type="button" onclick={() => (open = false)}>Cancel</button>
    </div>
  </form>
</dialog>

<style>
  .schedule {
    width: min(30rem, calc(100vw - 2 * var(--space-4)));
    margin-top: 10vh;
    padding: var(--space-5);
  }
  .schedule[open] { display: flex; flex-direction: column; gap: var(--space-4); }
  header { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
  h2 { font-size: var(--step-1); }
  p { margin: 0; }
  form { display: flex; flex-direction: column; gap: var(--space-3); }
  .field { display: flex; flex-direction: column; gap: var(--space-1); }
  .field > span { font-size: var(--step--1); font-weight: 500; }
  .when { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-3); }
  @media (max-width: 420px) { .when { grid-template-columns: 1fr; } }
  .actions { display: flex; gap: var(--space-2); }
</style>
