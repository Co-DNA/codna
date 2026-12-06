<script lang="ts">
  import type { Snippet } from 'svelte';
  import Sparkles from '@lucide/svelte/icons/sparkles';
  import Workflow from '@lucide/svelte/icons/workflow';
  import { firesWords, kindWord, runWords, scopeWords } from '$lib/automationWords';
  import AutomationSwitch from '$lib/AutomationSwitch.svelte';
  import SwitchedOff from '$lib/SwitchedOff.svelte';
  import { dateTime } from '$lib/time';
  import type { Automation } from '$lib/types';

  /** An automation as a row, on Automations and on Agents: its name, which
   *  opens its page; one line saying what fires it and what it is for; when
   *  it last ran or runs next; then its switch and Edit, the row's own. An
   *  agent is one that asks a model, so its tile is the AI's square. */
  let {
    automation: a,
    agent = false,
    lead,
    more,
    onchange,
    onerror,
  }: {
    automation: Automation;
    agent?: boolean;
    /** What leads the line under the name: an agent's model. */
    lead?: Snippet;
    /** What the row holds under that line: an agent's latest report. */
    more?: Snippet;
    onchange: (a: Automation) => void;
    onerror: (message: string) => void;
  } = $props();

  const line = $derived([`${kindWord(a)}: ${firesWords(a)}`, scopeWords(a), a.description ?? ''].filter(Boolean).join(' · '));
  const when = $derived(runWords(a));
  const switchedOff = $derived(!a.enabled && Boolean(a.disabled_reason));
</script>

<li class="list-row" class:dim={!a.enabled} id="automation-{a.id}" data-testid={agent ? 'agent-card' : undefined}>
  <a class="list-row-main" href="/automations/{a.id}">
    <span class="list-row-icon" class:ai={agent} aria-hidden="true">{#if agent}<Sparkles />{:else}<Workflow />{/if}</span>
    <span class="list-row-text">
      <span class="list-row-title">{a.name}</span>
      <span class="list-row-sub">{#if lead}{@render lead()}{' · '}{/if}{line}</span>
    </span>
  </a>
  {#if when}
    <span class="list-row-when">{when.label} <time datetime={when.at} title={dateTime(when.at)}>{when.text}</time></span>
  {/if}
  <span class="list-row-acts">
    <!-- On or off, the one thing changed often enough to sit here.
         Deleting is on the edit page, away from it. -->
    <AutomationSwitch automation={a} {onchange} {onerror} />
    <a class="btn btn-quiet" href="/automations/{a.id}/edit">Edit</a>
  </span>
  {#if more || switchedOff}
    <div class="list-row-more">
      {#if more}{@render more()}{/if}
      <SwitchedOff automation={a} href="/automations/{a.id}#runs" />
    </div>
  {/if}
</li>

<style>
  .list-row-more { display: flex; flex-direction: column; gap: var(--space-2); }
</style>
