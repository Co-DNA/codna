<script lang="ts">
  import Bell from '@lucide/svelte/icons/bell';
  import X from '@lucide/svelte/icons/x';
  import { page } from '$app/state';
  import { chat, standing, type ActivityGroup, type ActivityRow } from '$lib/chat.svelte';

  // Activity (docs/adr/0070): every open conversation and sub-session, by
  // what it needs from the person. What waits for a yes is answered here,
  // without opening it; a line opens its conversation. ⌘. or /sessions
  // opens it from anywhere.

  const groups: { key: ActivityGroup; label: string }[] = [
    { key: 'waiting', label: 'Waiting on you' },
    { key: 'working', label: 'Working' },
    { key: 'done', label: 'Finished, not yet seen' },
    { key: 'failed', label: 'Failed or stopped' },
    { key: 'rest', label: 'The rest' },
  ];

  let panel = $state<HTMLElement | null>(null);
  const act = $derived(chat.activity);
  const empty = $derived(groups.every((g) => act[g.key].length === 0));

  $effect(() => {
    if (!chat.activityOpen) return;
    void chat.load();
    requestAnimationFrame(() => panel?.focus());
  });

  function open(r: ActivityRow) {
    // Off the Chat page, the panel beside the page shows it.
    if (page.route.id !== '/chat') chat.show();
    chat.openOne(r.id);
  }

  function onKey(e: KeyboardEvent) {
    if (chat.activityOpen && e.key === 'Escape') {
      e.preventDefault();
      chat.activityOpen = false;
    }
  }
</script>

<svelte:window onkeydown={onKey} />

{#if chat.activityOpen}
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions (Escape closes it too) -->
  <div class="scrim" onclick={() => (chat.activityOpen = false)}></div>
  <div class="activity" role="dialog" aria-modal="true" aria-label="Activity" tabindex="-1" bind:this={panel}>
    <header>
      <h2>Activity</h2>
      <span class="faint small">⌘.</span>
      <span class="grow"></span>
      {#if chat.notifications === 'default'}
        <button class="btn small" type="button" onclick={() => chat.allowNotifications()} title="When one waits on you, finishes or fails while you look elsewhere">
          <Bell /> Notify me
        </button>
      {/if}
      <button class="icon-btn" type="button" aria-label="Close Activity" onclick={() => (chat.activityOpen = false)}><X /></button>
    </header>
    {#if empty}
      <p class="faint">No conversation is open. Write to the chat, and each one shows here with where it stands.</p>
    {/if}
    {#each groups as g (g.key)}
      {#if act[g.key].length}
        <h3 class="group {g.key}">{g.label} <span class="faint">{act[g.key].length}</span></h3>
        <ul>
          {#each act[g.key] as r (r.id)}
            {@const st = standing(r)}
            <li class:current={r.id === chat.current}>
              <button class="row" type="button" onclick={() => open(r)}>
                <span class="dot {st?.tone ?? ''}" aria-hidden="true"></span>
                <span class="what">
                  {#if r.name}<b>{r.name}</b> <span class="faint">in {r.parent}</span>
                  {:else}{r.title || 'Untitled'}{/if}
                </span>
                <span class="faint small">{st?.word ?? 'Open'}{r.mode ? ` · ${r.mode}` : ''}</span>
              </button>
              {#if r.reason && (r.state === 'failed' || r.state === 'stopped')}<p class="faint small reason">{r.reason}</p>{/if}
              {#each r.asking as a (a.id)}
                <div class="ask">
                  <span class="small">{a.sentence}</span>
                  <span class="grow"></span>
                  <button class="btn small" type="button" onclick={() => chat.decideIn(r.id, a, false)}>Don't</button>
                  <button class="btn btn-primary small" type="button" onclick={() => chat.decideIn(r.id, a, true)}>Do it</button>
                </div>
              {/each}
            </li>
          {/each}
        </ul>
      {/if}
    {/each}
  </div>
{/if}

<style>
  .scrim { position: fixed; inset: 0; z-index: 60; }
  .activity {
    position: fixed; z-index: 61; top: 64px; left: 50%; transform: translateX(-50%);
    width: min(560px, calc(100vw - 32px)); max-height: calc(100vh - 128px); overflow: auto;
    padding: 14px 16px 16px; border: 1px solid var(--border); border-radius: 12px;
    background: var(--bg); box-shadow: var(--shadow-lg, 0 12px 40px rgb(0 0 0 / 0.18)); outline: none;
  }
  header { display: flex; align-items: center; gap: 8px; margin-bottom: 6px; }
  h2 { margin: 0; font-size: 1rem; }
  .grow { flex: 1; }
  h3.group { margin: 12px 0 4px; font-size: 0.78rem; font-weight: 600; text-transform: uppercase; letter-spacing: 0.04em; color: var(--text-muted); }
  h3.waiting { color: var(--warn); }
  ul { margin: 0; padding: 0; list-style: none; }
  li { border-radius: 8px; }
  li.current { background: var(--bg-hover, rgb(0 0 0 / 0.04)); }
  .row {
    display: flex; align-items: center; gap: 8px; width: 100%; padding: 6px 8px; border: 0; border-radius: 8px;
    background: none; color: var(--text); font: inherit; text-align: left; cursor: pointer;
  }
  .row:hover { background: var(--bg-hover, rgb(0 0 0 / 0.04)); }
  .what { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .reason { margin: 0 8px 6px 23px; }
  .ask { display: flex; align-items: center; gap: 6px; margin: 0 8px 6px 23px; padding: 6px 8px; border: 1px solid var(--border); border-radius: 8px; }
  .dot { flex: none; width: 7px; height: 7px; border-radius: 50%; background: var(--text-faint); }
  .dot.working { background: var(--text-muted); animation: pulse 1.4s ease-in-out infinite; }
  .dot.waiting { background: var(--warn); }
  .dot.failed { background: var(--danger); }
  .dot.done { background: var(--success, var(--text-muted)); }
  @keyframes pulse { 50% { opacity: 0.35; } }
  @media (prefers-reduced-motion: reduce) { .dot.working { animation: none; } }
  .btn :global(svg), .icon-btn :global(svg) { width: 14px; height: 14px; }
</style>
