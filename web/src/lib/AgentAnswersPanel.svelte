<script lang="ts">
  import { api } from '$lib/api';
  import { firstLine, postWords, toWords } from '$lib/questions';
  import { relativeTime } from '$lib/time';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type AgentAnswers, type AgentPutQuestion } from '$lib/types';

  // The questions an agent account puts to people (docs/adr/0045), for the
  // people who answer for it: where their answers are posted, so the agent
  // hears at once, and each question with how its answer went back.

  let { slug, name }: { slug: string; name: string } = $props();

  let data = $state<AgentAnswers | null>(null);
  let error = $state<string | null>(null);
  let busy = $state(false);

  $effect(() => {
    void load(slug);
  });

  async function load(s: string) {
    try {
      data = await api.agentAnswers(s);
      error = null;
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not read where its answers go.';
    }
  }

  async function choose(id: string) {
    if (!data || id === (data.connection?.id ?? '')) return;
    busy = true;
    try {
      data = await api.setAgentAnswers(slug, id || null);
      toast.success(data.connection ? `${name}'s answers go to ${data.connection.label}` : `${name} reads its answers itself`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'Could not change it.');
      await load(slug);
    } finally {
      busy = false;
    }
  }

  const kindWords: Record<string, string> = { webhook: 'webhook', 'claude-routine': 'Claude routine' };

  /** The current connection, when the viewer could not choose it themselves. */
  const foreign = $derived(data?.connection && !data.choices.some((c) => c.id === data!.connection!.id) ? data.connection : null);

  function stands(q: AgentPutQuestion): string {
    switch (q.status) {
      case 'answered':
        return `${q.ended_by || 'Someone'} answered “${q.answer ?? ''}”${q.ended_at ? ` ${relativeTime(q.ended_at)}` : ''}`;
      case 'expired':
        return `expired unanswered${q.ended_at ? ` ${relativeTime(q.ended_at)}` : ''}`;
      case 'withdrawn':
        return 'withdrawn';
      default:
        return `waits for ${toWords(q.to)}`;
    }
  }
</script>

<section class="answers" aria-labelledby="answers-h">
  <h2 id="answers-h">Questions it puts to people</h2>
  <p class="faint small">
    {name} can put a question to people, who answer it in CoDNA. Choose a webhook or a Claude routine and CoDNA posts
    each answer there, so {name} hears at once. Without one, it reads its answers with get_question.
  </p>
  {#if error}
    <p class="notice notice-error small" role="alert">{error}</p>
  {:else if data}
    <div class="field">
      <label class="small muted" for="answers-to">Post answers to</label>
      <select id="answers-to" class="input" value={data.connection?.id ?? ''} disabled={busy}
        onchange={(e) => choose(e.currentTarget.value)}>
        <option value="">Nowhere: it reads them itself</option>
        {#if foreign}<option value={foreign.id}>{foreign.label} ({kindWords[foreign.kind] ?? foreign.kind})</option>{/if}
        {#each data.choices as c (c.id)}
          <option value={c.id}>{c.label} ({kindWords[c.kind] ?? c.kind})</option>
        {/each}
      </select>
      {#if data.connection}
        <span class="faint small" data-testid="answers-set">
          Set by {data.by_management ? 'management' : data.set_by || 'someone who has left'}{#if data.set_at}
            {' '}{relativeTime(data.set_at)}{/if}. Posts use that connection, as whoever set it may.
        </span>
      {:else if data.choices.length === 0}
        <span class="faint small">
          You have no webhook or Claude routine to choose. <a href="/connections">Make one in Connections</a>.
        </span>
      {/if}
    </div>
    {#if data.stopped}
      <p class="notice notice-warn small" role="status" data-testid="answers-stopped">
        Answers are not posted now: {data.stopped}. Choose a connection again.
      </p>
    {/if}

    {#if data.questions && data.questions.length > 0}
      <ul class="rows" aria-label="Questions {name} asked">
        {#each data.questions as q (q.id)}
          <li>
            <a href="/questions/{q.id}">{firstLine(q.text)}</a>
            <span class="faint small">
              asked {relativeTime(q.asked_at)} · {stands(q)}{#if q.delivery}{' · '}<span class:failed={q.delivery.status === 'failed'}>{postWords(q.delivery)}</span>{/if}
            </span>
          </li>
        {/each}
      </ul>
    {:else if data.questions}
      <p class="faint small">It has put no question to anyone yet.</p>
    {/if}
  {/if}
</section>

<style>
  .answers { display: flex; flex-direction: column; gap: var(--space-3); }
  .answers h2, .answers p { margin: 0; }
  .field { display: flex; flex-direction: column; gap: var(--space-1); }
  select.input { max-width: 24rem; }
  .rows { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; }
  .rows li { display: flex; flex-direction: column; padding: var(--space-2) 0; border-top: 1px solid var(--border); overflow-wrap: anywhere; }
  .rows li:first-child { border-top: 0; }
  .failed { color: var(--danger); }
</style>
