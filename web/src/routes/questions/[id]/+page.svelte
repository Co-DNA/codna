<script lang="ts">
  import { page } from '$app/state';
  import { createTwoFilesPatch } from 'diff';
  import { api } from '$lib/api';
  import { ask } from '$lib/confirm.svelte';
  import { inbox } from '$lib/inbox.svelte';
  import { live } from '$lib/live';
  import Loading from '$lib/Loading.svelte';
  import { renderMarkdown } from '$lib/markdown';
  import { answerProblem, askerWords, draftEditable, dueWords, endedWords, titleFor, toWords } from '$lib/questions';
  import { session } from '$lib/session.svelte';
  import { dateTime, relativeTime } from '$lib/time';
  import { pageTitle } from '$lib/title';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type Question } from '$lib/types';
  import WordDiff from '$lib/WordDiff.svelte';

  // A question put to people (adr/0045). To someone it waits on, the page
  // where they answer it: what is being decided, the draft they may correct,
  // the answers they may give, and a comment. Their answer is final and goes
  // back to whoever asked. To whoever asked, the same page says how it
  // stands, and what went back.

  let q = $state<Question | null>(null);
  let loading = $state(true);
  let error = $state<string | null>(null);

  let chosen = $state('');
  let comment = $state('');
  let draft = $state('');
  let busy = $state(false);
  let sendError = $state<string | null>(null);

  const me = $derived(session.user?.email);
  const option = $derived(q?.answers.find((o) => o.label === chosen));
  const editable = $derived(q ? draftEditable(q) : false);
  const edited = $derived(Boolean(q && q.draft !== null && draft !== q.draft));
  const problem = $derived(answerProblem(option, comment));

  // Only the latest fetch is shown; a question opened afresh starts its
  // answer afresh, and one fetched again keeps what the person was writing.
  let asked = 0;
  let shownId = '';
  async function load(id: string) {
    const mine = ++asked;
    const { question } = await api.question(id);
    if (mine !== asked) return;
    if (shownId !== id) {
      shownId = id;
      chosen = '';
      comment = '';
      draft = question.draft ?? '';
    }
    q = question;
  }

  $effect(() => {
    const id = page.params.id;
    if (!id) return;
    loading = true;
    error = null;
    load(id)
      .catch((err) => {
        error = err instanceof ApiError && err.status === 404
          ? "This question doesn't exist, or it wasn't put to you."
          : err instanceof Error ? err.message : String(err);
      })
      .finally(() => (loading = false));
  });

  // Answered by someone else in its group, or withdrawn, while it is open:
  // the page says so without a reload.
  $effect(() =>
    live.subscribe(() => {
      if (!busy && shownId) void load(shownId).catch(() => {});
    }),
  );

  // A question has no address of its own. Its text is read as if it sat at
  // the top of output, so a link to a page as /wiki/x.md (the form agents are
  // told to write) opens that page here; the reader's own access decides.
  // It is an agent's text, written from whatever the agent read, shown to the
  // person asked: an image on another site is held back as a link, since
  // loading it would tell that site the question was opened, and by whom.
  const AT = 'output:question';
  const text = $derived(q ? renderMarkdown(q.text, AT, { noRemoteLoads: true }).html : '');
  // The draft is what gets approved, character for character, so it is
  // shown as written, not rendered: the one asked, or as it was left once
  // answered.
  const draftShown = $derived(q?.answer?.changed && q.answer.draft !== null ? q.answer.draft : (q?.draft ?? ''));
  const answeredByMe = $derived(Boolean(me && q?.answer && q.answer.by.email.toLowerCase() === me.toLowerCase()));
  // What they changed, as a word diff, once it is answered with changes.
  const changes = $derived(
    q?.answer?.changed && q.draft !== null && q.answer.draft !== null
      ? createTwoFilesPatch('asked', 'answered', `${q.draft}\n`, `${q.answer.draft}\n`, '', '', { context: 2 })
          .split('\n').slice(2).join('\n').replace(/^=+\n/, '')
      : '',
  );

  async function send() {
    if (!q || !option || problem) return;
    busy = true;
    sendError = null;
    try {
      const { question } = await api.answerQuestion(q.id, {
        answer: option.label,
        comment: comment.trim() || undefined,
        draft: option.changes && edited ? draft : undefined,
      });
      q = question;
      inbox.questions = Math.max(0, inbox.questions - 1);
      void inbox.refresh();
      toast.success(`Answered “${option.label}”`);
    } catch (err) {
      sendError = err instanceof Error ? err.message : String(err);
      // Answered by someone else meanwhile: show how it stands.
      if (err instanceof ApiError && err.status === 409) void load(q.id).catch(() => {});
    } finally {
      busy = false;
    }
  }

  async function withdraw() {
    if (!q) return;
    const yes = await ask({
      title: 'Withdraw this question?',
      body: 'It leaves every inbox, and nobody can answer it. To change a question, withdraw it and ask again.',
      confirmLabel: 'Withdraw',
      danger: true,
    });
    if (!yes) return;
    busy = true;
    try {
      ({ question: q } = await api.withdrawQuestion(q.id));
      toast.success('Withdrawn');
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      busy = false;
    }
  }
</script>

<svelte:head><title>{pageTitle(q ? titleFor(q, me) : 'Question')}</title></svelte:head>

<div class="question">
  <p class="crumbs small"><a href="/inbox">Inbox</a> <span aria-hidden="true">/</span> Question</p>

  {#if loading && !q}
    <Loading />
  {:else if error}
    <p class="notice notice-error" role="alert">{error}</p>
  {:else if q}
    <h1 class="page-title-sm">{titleFor(q, me)}</h1>
    <p class="meta small">
      Put to {toWords(q.to)}
      · <time datetime={q.created_at} title={dateTime(q.created_at)}>{relativeTime(q.created_at)}</time>
      {#if q.status === 'waiting' && q.due}· <span title={dateTime(q.due)}>{dueWords(q.due)}</span>{/if}
    </p>

    {#if q.status !== 'waiting' || !q.may_answer}
      <div class="state" class:ended={q.status !== 'waiting'} role="status">
        {#if q.status === 'waiting'}
          <p>
            <strong>{q.mine ? `It waits for ${toWords(q.to)} to answer it` : 'Its time has passed, and it is no longer answered'}</strong>{#if q.mine && q.due}, {dueWords(q.due)}{/if}.
          </p>
        {:else}
          <p>
            <strong>{endedWords(q, me)}</strong>{#if q.answer}, <time datetime={q.answer.at} title={dateTime(q.answer.at)}>{relativeTime(q.answer.at)}</time>{:else if q.ended_at}, <time datetime={q.ended_at}>{relativeTime(q.ended_at)}</time>{/if}.
          </p>
        {/if}
        {#if q.answer?.comment}<p class="comment">“{q.answer.comment}”</p>{/if}
      </div>
    {/if}

    <section class="prose text" aria-label="What is being decided">{@html text}</section>

    {#if q.draft !== null}
      {#if editable}
        <section class="draft">
          <label class="label" for="draft">The draft</label>
          <p class="hint small">
            You may correct it before you answer.
            {#each q.answers.filter((o) => o.changes) as o, i (o.label)}{#if i > 0}, {/if}“{o.label}”{/each}
            {q.answers.filter((o) => o.changes).length === 1 ? 'sends it' : 'send it'} as you leave it; the other answers leave it as it was asked.
          </p>
          <textarea id="draft" class="input mono-edit" bind:value={draft} rows={Math.min(18, Math.max(6, draft.split('\n').length + 1))}></textarea>
          {#if edited}<button class="btn small" type="button" onclick={() => (draft = q?.draft ?? '')}>Put back the draft as asked</button>{/if}
        </section>
      {:else}
        <section class="draft">
          <h2 class="label">
            {q.answer?.changed ? `The draft, as ${answeredByMe ? 'you' : 'they'} corrected it` : 'The draft'}
          </h2>
          <div class="draft-view">{draftShown}</div>
          {#if changes}
            <details class="changes">
              <summary>What {answeredByMe ? 'you' : 'they'} changed</summary>
              <WordDiff unified={changes} />
            </details>
          {/if}
        </section>
      {/if}
    {/if}

    {#if q.may_answer}
      <form class="answer" onsubmit={(e) => { e.preventDefault(); void send(); }}>
        <fieldset>
          <legend class="label">Your answer</legend>
          <div class="choices">
            {#each q.answers as o (o.label)}
              <label class="choice" class:on={chosen === o.label}>
                <input type="radio" name="answer" value={o.label} bind:group={chosen} />
                <span>{o.label}</span>
                {#if o.comment}<span class="faint small">needs a comment</span>{/if}
                {#if o.changes && edited}<span class="faint small">with your changes</span>{/if}
              </label>
            {/each}
          </div>
        </fieldset>
        <label class="label" for="comment">Comment{option?.comment ? '' : ' (optional)'}</label>
        <textarea id="comment" class="input" bind:value={comment} rows="3" maxlength="4000"
          placeholder={option?.comment ? 'Say why' : ''}></textarea>
        {#if option && !option.changes && edited}
          <p class="warn small">“{option.label}” leaves the draft as it was asked: your changes are not sent.</p>
        {/if}
        {#if sendError}<p class="notice notice-error small" role="alert">{sendError}</p>{/if}
        <div class="decide">
          <button class="btn btn-primary" type="submit" disabled={busy || Boolean(problem)}>Send answer</button>
          {#if chosen && problem}<span class="faint small">{problem}</span>{/if}
        </div>
        <p class="after small">
          Your answer is final: it goes back to {askerWords(q, me).replace(/,$/, '')}, and nobody can change it.
        </p>
      </form>
    {/if}

    {#if q.mine}
      <section class="asker">
        {#if q.status === 'waiting'}
          <button class="btn btn-danger" disabled={busy} onclick={withdraw}>Withdraw the question</button>
        {/if}
        {#if q.reply}
          <details>
            <summary class="small">What goes back to whoever asked</summary>
            <pre class="reply">{JSON.stringify(q.reply, null, 2)}</pre>
            <p class="faint small">
              <code>shown</code> is a hash of the text, draft and answers as everyone was shown them. It never changes, and the
              answer carries it.
            </p>
          </details>
        {/if}
      </section>
    {/if}
  {/if}
</div>

<style>
  .question { display: flex; flex-direction: column; gap: 16px; max-width: 720px; }
  .crumbs { margin: 0; color: var(--text-faint); }
  .crumbs a { color: inherit; }
  h1 { margin: 0; }
  .meta { margin: -8px 0 0; color: var(--text-muted); }
  .state { display: flex; flex-direction: column; gap: 4px; padding: 10px 14px; border-radius: var(--radius-lg); background: var(--bg-code); }
  .state p { margin: 0; }
  .comment { color: var(--text-muted); overflow-wrap: anywhere; }
  .label { display: block; margin: 0 0 4px; font-size: var(--step-0); font-weight: 600; }
  .hint { margin: 0 0 6px; color: var(--text-muted); }
  .draft { display: flex; flex-direction: column; gap: 6px; }
  .draft .btn { align-self: flex-start; }
  .draft-view {
    padding: 10px 14px; border-radius: var(--radius-lg); background: var(--bg-code);
    white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.5;
  }
  .mono-edit { font: inherit; line-height: 1.5; resize: vertical; }
  .changes summary { cursor: pointer; color: var(--text-muted); font-size: var(--step--1); }
  .changes :global(.wdiff) { margin-top: 8px; }
  .answer { display: flex; flex-direction: column; gap: 8px; padding-top: 8px; border-top: 1px solid var(--border); }
  fieldset { margin: 0; padding: 0; border: 0; }
  legend { padding: 0; }
  .choices { display: flex; flex-wrap: wrap; gap: 6px; }
  .choice {
    display: inline-flex; align-items: center; gap: 8px; min-height: 32px; padding: 0 12px;
    border: 1px solid var(--border-strong); border-radius: var(--radius); cursor: pointer;
  }
  .choice:hover { background: var(--bg-hover); }
  .choice.on { border-color: var(--text); background: var(--bg-active); }
  .choice:focus-within { outline: 2px solid var(--focus); outline-offset: 1px; }
  .choice input { margin: 0; accent-color: var(--text); }
  textarea.input { resize: vertical; line-height: 1.5; }
  .warn { margin: 0; color: var(--warn); }
  .decide { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
  .after { margin: 0; color: var(--text-faint); }
  .asker { display: flex; flex-direction: column; align-items: flex-start; gap: 10px; }
  .asker details { align-self: stretch; }
  .asker summary { cursor: pointer; color: var(--text-muted); }
  .reply {
    margin: 8px 0; padding: 10px 14px; border-radius: var(--radius-lg); background: var(--bg-code);
    font-family: var(--font-mono); font-size: var(--step--1); white-space: pre-wrap; overflow-wrap: anywhere;
  }
</style>
