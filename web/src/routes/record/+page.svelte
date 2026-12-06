<script lang="ts">
  import { onDestroy } from 'svelte';
  import { goto } from '$app/navigation';
  import Mic from '@lucide/svelte/icons/mic';
  import Square from '@lucide/svelte/icons/square';
  import { pageTitle } from '$lib/title';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import { relativeTime } from '$lib/time';
  import { toast } from '$lib/toast.svelte';
  import { tree } from '$lib/tree.svelte';
  import { clock, waitForPage } from '$lib/recordings';
  import { Recorder, discard, resume, unfinished, type LocalRecording, type Sender } from '$lib/recorder.svelte';
  import { ApiError, type Recording, type TranscriptionPolicy } from '$lib/types';

  // Recording a meeting in the room. The microphone is asked for only when
  // Record is pressed. While the instance's recordings are kept for training,
  // the service's notice is shown first: the people in the room are recorded,
  // and they are not the ones who decided what happens to it, so they are told.

  let policy = $state<TranscriptionPolicy | null>(null);
  let title = $state('');
  let told = $state(false);
  const recorder = new Recorder();

  // Recordings this device did not finish sending, and ones the server holds
  // from elsewhere that nobody finished.
  let local = $state<LocalRecording[]>([]);
  let elsewhere = $state<Recording[]>([]);
  let resumed = $state<Sender[]>([]);

  const mustTell = $derived(Boolean(policy?.retained && policy.notice));
  const sender = $derived(recorder.sender);
  const sentAll = $derived(sender ? sender.rec.sent >= sender.rec.saved : false);

  api.transcription().then((p) => (policy = p)).catch(() => (policy = null));
  void loadUnfinished();

  async function loadUnfinished() {
    local = await unfinished();
    try {
      const mineHere = new Set(local.map((r) => r.serverId).filter(Boolean));
      const { recordings } = await api.recordings(true);
      elsewhere = recordings.filter((r) => r.source === 'browser' && !mineHere.has(r.id));
    } catch {
      elsewhere = [];
    }
  }

  async function start() {
    await recorder.start(title);
  }

  async function stop() {
    await recorder.stop();
  }

  // Once stopped and every piece has gone, the server files the page; take
  // the person there.
  let navigating = false;
  $effect(() => {
    const s = recorder.sender;
    if (!s || recorder.state !== 'stopped' || !s.rec.finished || !s.server || navigating) return;
    navigating = true;
    void (async () => {
      try {
        const rec = await waitForPage(s.server!.id);
        tree.invalidate('raw');
        if (rec.address) {
          toast.success('Recording filed into Raw');
          await goto(docHref(rec.address));
        }
      } catch {
        navigating = false;
      }
    })();
  });

  function warnBeforeLeaving(e: BeforeUnloadEvent) {
    const busy = recorder.state === 'recording' || recorder.state === 'stopping' ||
      (recorder.sender && !recorder.sender.rec.finished) || resumed.some((s) => !s.rec.finished);
    if (busy) e.preventDefault();
  }

  function carryOn(rec: LocalRecording) {
    const s = resume(rec);
    resumed = [...resumed, s];
    local = local.filter((r) => r.localId !== rec.localId);
  }

  async function throwAway(rec: LocalRecording) {
    await discard(rec);
    local = local.filter((r) => r.localId !== rec.localId);
  }

  async function finishElsewhere(rec: Recording) {
    try {
      await api.finishRecording(rec.id, rec.pieces);
      elsewhere = elsewhere.filter((r) => r.id !== rec.id);
      const filed = await waitForPage(rec.id);
      tree.invalidate('raw');
      if (filed.address) await goto(docHref(filed.address));
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Could not finish it.');
    }
  }

  async function discardElsewhere(rec: Recording) {
    try {
      await api.discardRecording(rec.id);
      elsewhere = elsewhere.filter((r) => r.id !== rec.id);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Could not discard it.');
    }
  }

  onDestroy(() => {
    if (recorder.state === 'recording') void recorder.stop();
  });

  function size(bytes: number): string {
    if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
    return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
  }
</script>

<svelte:head><title>{pageTitle('Record a meeting')}</title></svelte:head>
<svelte:window onbeforeunload={warnBeforeLeaving} />

<div class="page">
  <h1 class="page-title">Record a meeting</h1>
  <p class="muted">
    The recording lands in <span class="space-badge space-raw">Raw</span> as a page of its own,
    {#if policy?.enabled}and its transcript, with who spoke when, follows as the page's next version.{:else}kept with the page.{/if}
    It is saved on this device every few seconds and sent as it goes, so a closed tab or a flat battery loses
    only the last moments.
  </p>

  {#if policy && policy.recordings === false}
    <p class="notice notice-error" role="alert">This server does not take recordings.</p>
  {:else}
    {#if policy && !policy.enabled}
      <p class="notice small">This CoDNA has no transcription service: recordings are kept, but not transcribed.</p>
    {:else if policy && !policy.known}
      <p class="notice notice-warn small" role="status">
        The transcription service could not be reached to check whether it keeps recordings. Recordings are
        still kept here and transcribed once it is back.
      </p>
    {/if}

    {#if recorder.state === 'idle' || recorder.state === 'starting'}
      <form class="setup" onsubmit={(e) => { e.preventDefault(); void start(); }}>
        <label class="field">
          <span class="small muted">What is it</span>
          <input class="input" bind:value={title} placeholder="Weekly sync" autocomplete="off" />
        </label>

        {#if policy?.notice}
          <div class="notice told" class:notice-warn={mustTell} data-testid="recording-notice">
            {#if mustTell}<p><strong>Tell everyone you record:</strong></p>{/if}
            <p>{policy.notice}</p>
            {#if mustTell}
              <label class="check">
                <input type="checkbox" bind:checked={told} />
                <span>I have told the people I am recording</span>
              </label>
            {/if}
          </div>
        {/if}

        {#if recorder.error}<p class="notice notice-error" role="alert">{recorder.error}</p>{/if}

        <button class="btn btn-primary record" disabled={recorder.state === 'starting' || (mustTell && !told)}>
          <Mic /> {recorder.state === 'starting' ? 'Opening the microphone…' : 'Record'}
        </button>
      </form>
    {:else}
      <section class="live" aria-live="polite">
        <div class="clock" data-testid="recording-clock">{clock(recorder.elapsed)}</div>
        {#if recorder.state === 'recording'}
          <div class="meter" aria-hidden="true"><div style:width="{Math.round(recorder.level * 100)}%"></div></div>
          <p class="faint small">Recording “{sender?.rec.title}”. Keep this page open; the screen stays on.</p>
          <button class="btn btn-primary stop" onclick={stop}><Square /> Stop</button>
        {:else if recorder.state === 'stopping'}
          <p class="small">Stopping…</p>
        {:else if sender?.failed}
          <p class="notice notice-error" role="alert">The server would not take this recording: {sender.failed}</p>
        {:else if sender && !sender.rec.finished}
          <p class="small">Sending the last pieces… {sender.rec.sent} of {sender.rec.saved}</p>
        {:else}
          <p class="small">Filed. Opening its page…</p>
        {/if}
        {#if sender}
          <p class="faint small" data-testid="recording-sent">
            {sender.rec.sent} of {sender.rec.saved} pieces sent{#if sentAll && recorder.state === 'recording'}, all caught up{/if}.
          </p>
          {#if sender.trouble}<p class="notice notice-warn small" role="status">{sender.trouble}</p>{/if}
        {/if}
        {#if recorder.error}<p class="notice notice-error" role="alert">{recorder.error}</p>{/if}
      </section>
    {/if}
  {/if}

  {#if resumed.length > 0}
    <section class="list">
      <h2>Sending</h2>
      <ul>
        {#each resumed as s (s.rec.localId)}
          <li>
            <span>{s.rec.title}</span>
            {#if s.failed}
              <span class="warn small">{s.failed}</span>
            {:else if s.rec.finished && s.server}
              <span class="faint small">Sent.</span>
              {#await waitForPage(s.server.id) then rec}
                {#if rec.address}<a href={docHref(rec.address)}>Open its page</a>{/if}
              {/await}
            {:else}
              <span class="faint small">{s.rec.sent} of {s.rec.saved} pieces sent</span>
              {#if s.trouble}<span class="warn small">{s.trouble}</span>{/if}
            {/if}
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if local.length > 0}
    <section class="list" data-testid="unfinished-here">
      <h2>Not finished sending</h2>
      <p class="faint small">These stopped before all of them reached the server. What is still on this device can be sent now.</p>
      <ul>
        {#each local as rec (rec.localId)}
          <li>
            <span>{rec.title}</span>
            <span class="faint small">{clock(rec.durationMs)} · started {relativeTime(new Date(rec.startedAt).toISOString())} · {rec.saved - rec.sent} pieces to send</span>
            <span class="actions">
              <button class="btn btn-primary small" onclick={() => carryOn(rec)}>Send the rest</button>
              <button class="btn small" onclick={() => throwAway(rec)}>Discard</button>
            </span>
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if elsewhere.length > 0}
    <section class="list" data-testid="unfinished-elsewhere">
      <h2>Unfinished, from another device</h2>
      <p class="faint small">
        Recordings that stopped arriving. Finish one to transcribe what arrived; left alone, it is finished by
        itself a day after its last piece.
      </p>
      <ul>
        {#each elsewhere as rec (rec.id)}
          <li>
            <span>{rec.title}</span>
            <span class="faint small">{size(rec.bytes)} arrived · last {relativeTime(rec.received_at ?? rec.created_at)}</span>
            <span class="actions">
              <button class="btn btn-primary small" onclick={() => finishElsewhere(rec)}>Finish with what arrived</button>
              <button class="btn small" onclick={() => discardElsewhere(rec)}>Discard</button>
            </span>
          </li>
        {/each}
      </ul>
    </section>
  {/if}
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-5); max-width: 40rem; }
  .page > h1 { margin: 0; }
  .page > p { margin: 0; }
  .setup { display: grid; gap: var(--space-4); }
  .field { display: grid; gap: var(--space-1); }
  .told { display: grid; gap: var(--space-2); }
  .told p { margin: 0; }
  .check { display: flex; gap: var(--space-2); align-items: center; font-weight: 600; }
  .record, .stop { justify-self: start; font-size: var(--step-1); padding: 0.7rem 1.4rem; gap: var(--space-2); }
  .stop { background: var(--danger); border-color: var(--danger); }
  .stop:hover:not(:disabled) { background: color-mix(in srgb, var(--danger) 85%, black); border-color: var(--danger); }
  .live {
    display: flex; flex-direction: column; gap: var(--space-3); align-items: flex-start;
    padding: var(--space-4); border: 1px solid var(--border); border-radius: 10px; background: var(--bg-raised);
  }
  .live p { margin: 0; }
  .clock { font-size: var(--step-3, 2.2rem); font-variant-numeric: tabular-nums; font-weight: 600; }
  .meter { width: 100%; height: 0.5rem; border-radius: 999px; background: var(--bg-code); overflow: hidden; }
  .meter > div { height: 100%; background: var(--accent); transition: width 0.08s linear; }
  .list h2 { font-size: var(--step-1); margin: 0 0 var(--space-2); }
  .list > p { margin: 0 0 var(--space-2); }
  .list ul { list-style: none; margin: 0; padding: 0; display: grid; gap: var(--space-3); }
  .list li { display: flex; flex-wrap: wrap; gap: var(--space-1) var(--space-3); align-items: baseline; overflow-wrap: anywhere; }
  .actions { display: flex; gap: var(--space-2); }
  .warn { color: var(--warn); }
</style>
