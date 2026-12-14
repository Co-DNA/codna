<script lang="ts">
  import CornerUpLeft from '@lucide/svelte/icons/corner-up-left';
  import { chat, standing } from '$lib/chat.svelte';
  import type { ChatSub } from '$lib/types';

  // A conversation's sub-sessions (docs/adr/0070, phase 3), above the
  // thread: each with where it stands, to open. Shown in a sub-session, it
  // leads back to the conversation that started it and says what it may
  // change, and what it reported.

  let { compact = false }: { compact?: boolean } = $props();

  const family = $derived(chat.family);
  const subs = $derived<ChatSub[]>(family?.subs ?? chat.shown?.subs ?? []);
  const inSub = $derived(Boolean(chat.shown?.parent));
  const report = $derived(chat.shown?.report);

  const modes: Record<string, string> = {
    write: 'Changes pages without asking; sharing, deleting and sending outside still ask you.',
    ask: 'Asks you before every change.',
    suggest: 'Only suggests changes, comments and asks questions.',
    read: 'Only reads.',
  };

  function cost(micros: number): string {
    return `$${(micros / 1e6).toFixed(2)}`;
  }
</script>

{#if subs.length > 0 || inSub}
  <section class="subs" class:compact aria-label="Sub-sessions">
    {#if inSub && family}
      <div class="back-row">
        <button class="link-btn back" type="button" onclick={() => chat.choose(family.id)}>
          <CornerUpLeft /> {family.title || 'Untitled'}
        </button>
        <span class="faint small">Sub-session <b>{chat.shown?.name}</b>, {chat.shown?.mode} mode. {modes[chat.shown?.mode ?? ''] ?? ''}</span>
      </div>
    {/if}
    {#if subs.length > 0}
      <ul class="chips">
        {#each subs as s (s.id)}
          {@const st = standing(s)}
          <li><button class="chip" class:current={s.id === chat.current} type="button"
            aria-current={s.id === chat.current ? 'true' : undefined}
            title={`${s.title}${st ? `: ${st.word}` : ''}`}
            onclick={() => chat.choose(s.id)}>
            <span class="dot {st?.tone ?? ''}" aria-hidden="true"></span>
            <span class="name">{s.name}</span>
            {#if s.report}<span class="cost">{cost(s.report.cost_micros)}</span>{/if}
            {#if st}<span class="sr-only">, {st.word}</span>{/if}
          </button></li>
        {/each}
      </ul>
    {/if}
    {#if inSub && report && !chat.streaming}
      <p class="faint small report">
        Reported {report.state === 'done' ? '' : `(${report.state}) `}· {cost(report.cost_micros)}
        {#if report.changed?.length}· changed {#each report.changed as a, i (a)}{i > 0 ? ', ' : ''}<a href="/d/{a}">{a}</a>{/each}{/if}
      </p>
    {/if}
  </section>
{/if}

<style>
  .subs { display: flex; flex-direction: column; gap: 6px; margin: 0 0 10px; }
  .back-row { display: flex; flex-wrap: wrap; align-items: baseline; gap: 8px; }
  .back {
    display: inline-flex; align-items: center; gap: 4px; max-width: 100%; padding: 0; border: 0; background: none;
    color: var(--text-muted); font: inherit; font-weight: 500; cursor: pointer;
    overflow: hidden; text-overflow: ellipsis; white-space: nowrap;
  }
  .back:hover { color: var(--text); text-decoration: underline; }
  .back :global(svg) { width: 14px; height: 14px; }
  .chips { display: flex; flex-wrap: wrap; gap: 6px; margin: 0; padding: 0; list-style: none; }
  .chip {
    display: inline-flex; align-items: center; gap: 6px; padding: 3px 10px; border-radius: 999px;
    border: 1px solid var(--border); background: transparent; color: var(--text-muted); font-size: 0.85em; cursor: pointer;
  }
  .chip:hover { color: var(--text); border-color: var(--text-faint); }
  .chip.current { color: var(--text); border-color: var(--strand); }
  .compact .chip { padding: 2px 8px; }
  .dot { flex: none; width: 7px; height: 7px; border-radius: 50%; background: var(--text-faint); }
  .dot.working { background: var(--strand); }
  .dot.waiting { background: var(--warn); }
  .dot.failed { background: var(--danger); }
  .dot.done { background: var(--text-muted); }
  .report { margin: 0; }
  .cost { color: var(--text-faint); font-size: 0.85em; font-variant-numeric: tabular-nums; }
</style>
