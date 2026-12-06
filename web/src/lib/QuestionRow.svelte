<script lang="ts">
  import { askerWords, dueWords, endedWords, firstLine, toWords } from '$lib/questions';
  import { session } from '$lib/session.svelte';
  import { initialsOf } from '$lib/sharing';
  import { relativeTime } from '$lib/time';
  import type { Question } from '$lib/types';

  /** A question in the inbox (adr/0045): one put to this person, which they
   *  open to answer, or one they asked, which they open to see how it
   *  stands. Answering is on the question's own page, never in a row: an
   *  answer is final, and the page shows everything it rests on first. */
  let { question: q, asked = false }: { question: Question; asked?: boolean } = $props();

  const me = $derived(session.user?.email);
  // An agent account or a person's AI tool asked: the AI mark, as on
  // suggested changes. A person, or their automation, did not.
  const ai = $derived(Boolean(q.asked_by.agent) || q.via.startsWith('mcp'));
  const href = $derived(`/questions/${q.id}`);
</script>

<li class="question-row">
  <div class="irow">
    <span class="spacer" aria-hidden="true"></span>
    <span class="ava" class:ai aria-hidden="true">{initialsOf(q.asked_by.name || q.asked_by.email || '?')}</span>
    <p class="s">
      {#if asked}
        <span class="who">{askerWords(q, me)}</span> asked {toWords(q.to)}:
      {:else}
        <span class="who">{askerWords(q, me)}</span> asked you:
      {/if}
      <a {href}>{firstLine(q.text)}</a>
      {#if q.status === 'waiting' && q.due}
        <span class="why">{dueWords(q.due)}</span>
      {:else if q.status !== 'waiting'}
        <span class="why">{endedWords(q, me)}</span>
      {/if}
    </p>
    <span class="acts">
      <a class="btn btn-outline" {href}>{q.may_answer ? 'Answer' : 'Open'}</a>
    </span>
    <time datetime={q.created_at}>{relativeTime(q.created_at)}</time>
  </div>
</li>

<style>
  /* A row with nothing to open keeps its avatar under the others'. */
  .spacer { flex: none; width: 24px; margin-left: -4px; }
  .why { display: block; color: var(--text-muted); font-size: var(--step--1); }
</style>
