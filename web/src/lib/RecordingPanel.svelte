<script lang="ts">
  import { untrack } from 'svelte';
  import { replaceState } from '$app/navigation';
  import { page } from '$app/state';
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import Video from '@lucide/svelte/icons/video';
  import PhoneOff from '@lucide/svelte/icons/phone-off';
  import UserPlus from '@lucide/svelte/icons/user-plus';
  import Pencil from '@lucide/svelte/icons/pencil';
  import FileText from '@lucide/svelte/icons/file-text';
  import CalendarX from '@lucide/svelte/icons/calendar-x';
  import CalendarClock from '@lucide/svelte/icons/calendar-clock';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { api } from '$lib/api';
  import { ask } from '$lib/confirm.svelte';
  import CopyBlock from '$lib/CopyBlock.svelte';
  import InviteDialog from '$lib/InviteDialog.svelte';
  import ScheduleMeetingDialog from '$lib/ScheduleMeetingDialog.svelte';
  import SpeakerDialog from '$lib/SpeakerDialog.svelte';
  import { clockTime, cutShortBrief, namedByVoice, openCall, plannedFor, speakersOf, transcriptionWords } from '$lib/recordings';
  import { toast } from '$lib/toast.svelte';
  import { tree } from '$lib/tree.svelte';
  import { ApiError, type MeetingPart, type Recording } from '$lib/types';

  // A raw page that holds a recording: the recording itself, to listen to
  // against the transcript, and where the transcript stands. While it is on
  // its way the page looks again every few seconds, and shows the transcript
  // when it arrives. A meeting's page, while the call is on, is where people
  // join it and are invited to it, and where the guest link is. What happens
  // to the recording is said once, on the meeting app's camera check, which
  // everyone passes, so not here. While the call is on, what has been said so
  // far can be transcribed onto the page at once, for an AI tool to start on.
  // A meeting planned for a time has its page before its call opens: when it
  // is, the guest link to send now, people to invite, and calling it off.
  // Once the transcript is here, whoever can read it says who its speakers
  // are (adr/0067): here, or by pressing a name in the transcript.
  // A name the page gave by voice is marked, to be confirmed or put right.

  /** A time in the meeting, as the call's clock shows it: 12:34, 1:02:03. */
  function clock(seconds: number): string {
    const t = Math.max(0, Math.floor(seconds));
    const two = (n: number) => String(n).padStart(2, '0');
    const h = Math.floor(t / 3600);
    const m = Math.floor((t % 3600) / 60);
    return h > 0 ? `${h}:${two(m)}:${two(t % 60)}` : `${m}:${two(t % 60)}`;
  }

  function partWords(p: MeetingPart): string {
    switch (p.status) {
      case 'cutting':
        return p.asked_by ? `Transcribing what was said until ${p.asked_by} asked…` : 'Transcribing what was said so far…';
      case 'queued':
      case 'transcribing':
        return `Transcribing what was said up to ${clock(p.until)}…`;
      case 'done':
        return `What was said up to ${clock(p.until)} is transcribed below.`;
      case 'failed':
        return `What was said up to ${clock(p.until)} could not be transcribed now; it will be with the rest at the end.`;
    }
  }

  let {
    recording,
    title = '',
    frontmatter = {},
    canShare = false,
    naming = $bindable(null),
    onchange,
  }: {
    recording: Recording;
    /** The page's title: a meeting's name. */
    title?: string;
    frontmatter?: Record<string, unknown>;
    /** Whether the one reading may share the page, and so invite people. */
    canShare?: boolean;
    /** The speaker being named, when one is: the page sets it when a name in
     *  the transcript is pressed. */
    naming?: string | null;
    onchange: () => void;
  } = $props();

  let busy = $state(false);
  const pending = $derived(recording.status === 'queued' || recording.status === 'transcribing');
  const meeting = $derived(recording.status === 'meeting' ? recording.meeting : undefined);
  const planned = $derived(meeting?.status === 'scheduled');
  const inCall = $derived(meeting ? meeting.participants.filter((p) => !p.left_at).map((p) => p.name) : []);
  const canInvite = $derived(Boolean((meeting?.on || planned) && canShare && recording.document_id));
  const parts = $derived(meeting?.parts ?? []);
  // The latest transcribed part is all that needs saying of those done: the
  // transcript below holds them all.
  const shownParts = $derived(
    parts.filter((p, i) => p.status !== 'done' || !parts.slice(i + 1).some((q) => q.status === 'done')),
  );
  const partOnItsWay = $derived(parts.some((p) => p.status === 'cutting' || p.status === 'queued' || p.status === 'transcribing'));
  const speakers = $derived(recording.can_name_speakers ? speakersOf(frontmatter) : []);
  const byVoice = $derived(namedByVoice(frontmatter));
  let inviting = $state(false);
  let moving = $state(false);
  let renaming = $state(false);
  let name = $state('');
  // WebM, MP4 and Ogg sniff as video whether or not they hold a picture, so
  // a video player shows one only once the file says it has one.
  const video = $derived(recording.mime_type.startsWith('video/') && recording.source !== 'browser');
  let picture = $state(false);

  $effect(() => {
    if (!pending) return;
    const id = setInterval(onchange, 5000);
    return () => clearInterval(id);
  });

  // A meeting is asked after every half minute by the server; the page looks
  // a little more often, so the recording shows soon after. A planned one
  // changes only when its call opens: the page looks then, and each minute.
  const meetingOn = $derived(recording.status === 'meeting');
  $effect(() => {
    if (!meetingOn) return;
    const id = setInterval(onchange, planned ? 60_000 : 10_000);
    return () => clearInterval(id);
  });
  $effect(() => {
    const opens = planned && meeting?.opens_at ? Date.parse(meeting.opens_at) - Date.now() : NaN;
    if (!(opens > 0) || opens > 3_600_000) return;
    const id = setTimeout(onchange, opens + 15_000);
    return () => clearTimeout(id);
  });

  // Arriving with ?invite (the link the meeting app shows members) opens the
  // picker once; the address loses it, so a reload does not open it again.
  let askedToInvite = false;
  $effect(() => {
    if (askedToInvite || !page.url.searchParams.has('invite')) return;
    askedToInvite = true;
    untrack(() => {
      if (canInvite) inviting = true;
      const url = new URL(page.url);
      url.searchParams.delete('invite');
      replaceState(url, page.state);
    });
  });

  function startRenaming() {
    name = title;
    renaming = true;
  }

  async function rename(event: SubmitEvent) {
    event.preventDefault();
    if (!recording.document_id) return;
    busy = true;
    try {
      await api.renameMeeting(recording.document_id, name);
      renaming = false;
      tree.invalidate('raw');
      onchange();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Could not rename the meeting.');
    } finally {
      busy = false;
    }
  }

  async function join() {
    if (!recording.document_id) return;
    busy = true;
    try {
      const opened = await openCall(async () => (await api.joinMeeting(recording.document_id!)).url);
      if (!opened) toast.error('The browser would not open a new tab. Allow pop-ups for this site and try again.');
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Could not open the call.');
      onchange();
    } finally {
      busy = false;
    }
  }

  async function end() {
    if (!recording.document_id) return;
    const sure = await ask(
      planned
        ? {
            title: 'Call off the meeting?',
            body: 'Its guest link stops working, and the people invited no longer see it. The page stays, saying it was called off.',
            confirmLabel: 'Call it off',
            danger: true,
          }
        : {
            title: 'End the meeting for everyone?',
            body: 'Everyone still in the call leaves it, and the recording is put together.',
            confirmLabel: 'End for everyone',
            danger: true,
          },
    );
    if (!sure) return;
    busy = true;
    try {
      await api.endMeeting(recording.document_id);
      toast.success(planned ? 'The meeting is called off.' : 'The meeting is over. Its recording arrives here shortly.');
      onchange();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : planned ? 'Could not call the meeting off.' : 'Could not end the meeting.');
    } finally {
      busy = false;
    }
  }

  async function transcribeSoFar() {
    if (!recording.document_id) return;
    busy = true;
    try {
      await api.transcribeMeeting(recording.document_id);
      toast.success('What was said so far is being transcribed. It appears on this page in a minute or two.');
      onchange();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'What was said could not be sent to be transcribed.');
    } finally {
      busy = false;
    }
  }

  function meetingWords(): string {
    if (!meeting) return '';
    if (meeting.status === 'scheduled') return meeting.starts_at ? `Planned for ${plannedFor(new Date(meeting.starts_at))}` : 'Planned';
    if (meeting.status === 'live') return inCall.length > 0 ? `In the call: ${inCall.join(', ')}` : 'The call is on';
    if (meeting.status === 'waiting') return 'Waiting for people to join';
    return 'The call is over. Its recording is being put together.';
  }

  async function again() {
    busy = true;
    try {
      await api.transcribeAgain(recording.id);
      toast.success('Sent to be transcribed again');
      onchange();
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Could not send it again.');
    } finally {
      busy = false;
    }
  }

  // Whether a copy was kept is said once: in the service's own words when it
  // gave some, and among the facts otherwise.
  const keptNotice = $derived(typeof frontmatter.transcription_notice === 'string' ? frontmatter.transcription_notice : '');
  const facts = $derived(
    [
      frontmatter.length ? String(frontmatter.length) : '',
      frontmatter.language ? String(frontmatter.language) : '',
      frontmatter.engine ? `by ${frontmatter.engine}` : '',
      frontmatter.kept_for_training === true && !keptNotice ? 'a copy was kept for training' : '',
    ].filter(Boolean),
  );
</script>

<section class="recording" class:meeting={!!meeting} data-testid="recording-panel" aria-label={meeting ? 'Meeting' : 'Recording'}>
  {#if meeting}
    <div class="meet-head">
      <span class="live" class:on={meeting.status === 'live'} aria-hidden="true"></span>
      <p class="status" data-testid="meeting-status">{meetingWords()}</p>
    </div>
    {#if planned}
      {#if meeting.opens_at}
        <p class="small muted" data-testid="meeting-opens">
          The call opens at {clockTime(new Date(meeting.opens_at))}, ten minutes before. People you invite see Join
          in CoDNA then.
        </p>
      {/if}
      {#if canInvite || meeting.can_end}
        <div class="actions">
          {#if canInvite}
            <button class="btn btn-outline" onclick={() => (inviting = true)} disabled={busy}><UserPlus /> Invite people</button>
          {/if}
          {#if meeting.can_end && recording.document_id && meeting.starts_at}
            <button class="btn btn-outline" onclick={() => (moving = true)} disabled={busy}><CalendarClock /> Change time</button>
          {/if}
          {#if meeting.can_end}
            <button class="btn btn-danger" onclick={end} disabled={busy}><CalendarX /> Call off</button>
          {/if}
        </div>
      {/if}
    {/if}
    {#if meeting.on}
      <div class="actions">
        <button class="btn btn-primary" onclick={join} disabled={busy}><Video /> Join the call</button>
        {#if canInvite}
          <button class="btn btn-outline" onclick={() => (inviting = true)} disabled={busy}><UserPlus /> Invite people</button>
        {/if}
        {#if meeting.can_transcribe}
          <button class="btn btn-outline" onclick={transcribeSoFar} disabled={busy || partOnItsWay}
            title="Transcribe what has been said so far onto this page now, so an AI tool can start on it while the call goes on">
            <FileText /> Transcribe so far
          </button>
        {/if}
        {#if meeting.can_end}
          <button class="btn btn-danger" onclick={end} disabled={busy}><PhoneOff /> End for everyone</button>
        {/if}
      </div>
    {/if}
    {#if shownParts.length > 0}
      <ul class="parts" data-testid="meeting-parts">
        {#each shownParts as p (p.n)}
          <li class="part-{p.status}"><span class="ai-dot" aria-hidden="true"></span> {partWords(p)}</li>
        {/each}
      </ul>
    {/if}
    {#if (meeting.on || planned) && meeting.guest_url}
      <div class="guests" data-testid="meeting-guest-link">
        <p class="small muted">
          Guests from outside the workspace join with this link, typing their own name{planned
            ? '. Send it now: until the call opens, it says when'
            : ''}:
        </p>
        <CopyBlock value={meeting.guest_url} label="Copy the guest link" />
      </div>
    {/if}
  {/if}
  {#if recording.meeting && recording.mine}
    {#if renaming}
      <form class="rename" onsubmit={rename}>
        <label class="sr-only" for="meeting-name">The meeting's name</label>
        <input id="meeting-name" class="input" bind:value={name} autocomplete="off" />
        <button class="btn btn-primary small" disabled={busy || !name.trim()}>Rename</button>
        <button class="btn small" type="button" onclick={() => (renaming = false)}>Cancel</button>
      </form>
    {:else}
      <button class="btn small rename-button" onclick={startRenaming}><Pencil /> Rename the meeting</button>
    {/if}
  {/if}
  {#if recording.media_url}
    {#if video}
      <!-- svelte-ignore a11y_media_has_caption -->
      <video controls preload="metadata" src={recording.media_url} class:sound-only={!picture}
        onloadedmetadata={(e) => (picture = e.currentTarget.videoWidth > 0)}></video>
    {:else}
      <audio controls preload="metadata" src={recording.media_url}></audio>
    {/if}
  {/if}
  {#if !meeting}
    <p class="small status status-{recording.status}" data-testid="recording-status">
      {transcriptionWords(recording)}{#if recording.status === 'done' && facts.length > 0}: {facts.join(' · ')}{/if}
    </p>
  {/if}
  {#if speakers.length > 0}
    <div class="speakers" data-testid="recording-speakers">
      <span class="small muted">Who spoke:</span>
      {#each speakers as sp (sp)}
        {#if byVoice.includes(sp)}
          <button class="btn small" onclick={() => (naming = sp)} title="Named by voice: confirm {sp}, or say who it is">
            <Pencil /> {sp} <span class="faint by-voice">by voice</span>
          </button>
        {:else}
          <button class="btn small" onclick={() => (naming = sp)} title="Say who {sp} is"><Pencil /> {sp}</button>
        {/if}
      {/each}
    </div>
  {/if}
  {#if recording.cut_short}
    <!-- The page opens with the whole of it; here, a few words beside the status. -->
    <p class="small cut" data-testid="recording-cut-short"><TriangleAlert aria-hidden="true" /> {cutShortBrief(recording)}</p>
  {/if}
  {#if pending}
    <div class="bar" role="progressbar" aria-label="Transcription progress" aria-valuemin={0} aria-valuemax={100}
      aria-valuenow={recording.progress != null ? Math.round(recording.progress * 100) : undefined}>
      <div class:indeterminate={recording.progress == null} style:width="{recording.progress != null ? Math.round(recording.progress * 100) : 30}%"></div>
    </div>
  {/if}
  {#if keptNotice}
    <p class="faint small">{keptNotice}</p>
  {/if}
  {#if recording.can_retry}
    <button class="btn small" onclick={again} disabled={busy}>
      <RotateCcw /> {recording.status === 'untranscribed' ? 'Transcribe' : 'Transcribe again'}
    </button>
  {/if}
</section>

{#if recording.document_id && meeting?.starts_at && meeting.can_end}
  <ScheduleMeetingDialog bind:open={moving} move={{ documentId: recording.document_id, startsAt: meeting.starts_at, onmoved: onchange }} />
{/if}
{#if recording.can_name_speakers && recording.document_id}
  <SpeakerDialog bind:speaker={naming} documentId={recording.document_id} speakers={speakersOf(frontmatter)}
    voiced={recording.voiced_speakers ?? []} {byVoice} mine={recording.mine} onnamed={onchange} />
{/if}
{#if canInvite && recording.document_id}
  <InviteDialog documentId={recording.document_id} {title} bind:open={inviting} />
{/if}

<style>
  .recording {
    display: flex; flex-direction: column; gap: var(--space-3); align-items: stretch;
    padding: var(--space-3) var(--space-4); border-radius: var(--radius-lg);
    background: var(--bg-code);
  }
  .recording p { margin: 0; }
  .meet-head { display: flex; align-items: center; gap: var(--space-2); }
  .meet-head .status { font-weight: 500; }
  /* The call is on: a red dot, as on a camera; grey while nobody is in it. */
  .live { width: 8px; height: 8px; border-radius: 50%; flex: none; background: var(--border-strong); }
  .live.on { background: #e5484d; box-shadow: 0 0 0 3px rgb(229 72 77 / 0.2); }
  .parts { list-style: none; margin: 0; padding: 0; display: grid; gap: var(--space-1); font-size: var(--step--1); color: var(--text-muted); }
  .parts li { display: flex; align-items: baseline; gap: var(--space-2); }
  .parts li .ai-dot { transform: translateY(-1px); }
  .parts .part-done { color: var(--text); }
  .parts .part-failed { color: var(--warn); }
  @media (forced-colors: active) { .live.on { background: CanvasText; } }
  audio, video { width: 100%; max-height: 22rem; }
  video.sound-only { height: 3.5rem; }
  .status-failed { color: var(--warn); }
  .cut { color: var(--warn); display: flex; align-items: center; gap: var(--space-1); }
  .cut :global(svg) { width: 14px; height: 14px; flex: none; }
  .bar { height: 0.35rem; border-radius: 999px; background: var(--bg-code); overflow: hidden; }
  .bar > div { height: 100%; background: var(--accent); transition: width 0.3s ease; }
  .bar > div.indeterminate { animation: slide 1.6s ease-in-out infinite; }
  @keyframes slide { from { transform: translateX(-100%); } to { transform: translateX(340%); } }
  @media (prefers-reduced-motion: reduce) { .bar > div.indeterminate { animation: none; } }
  .btn { align-self: flex-start; }
  .actions { display: flex; flex-wrap: wrap; gap: var(--space-2); }
  .rename { display: flex; flex-wrap: wrap; gap: var(--space-2); align-items: center; }
  .rename .input { flex: 1; min-width: 12rem; }
  .guests { display: grid; gap: var(--space-1); }
  .speakers { display: flex; flex-wrap: wrap; gap: var(--space-2); align-items: center; }
  .speakers .btn { align-self: auto; max-width: 100%; overflow-wrap: anywhere; }
  .by-voice { font-weight: 400; }
</style>
