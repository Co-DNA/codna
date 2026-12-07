<script lang="ts">
  import { tick } from 'svelte';
  import X from '@lucide/svelte/icons/x';
  import { api } from '$lib/api';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type Person } from '$lib/types';

  /** Saying who a speaker of a transcript is (adr/0067). The engine tells
   *  voices apart and calls them Speaker 1 and Speaker 2; the people who were
   *  there know who they are: whoever added the recording, and the people its
   *  page is shared with. The name goes on every paragraph of that speaker,
   *  as the page's next version; the words stay the engine's. The people of
   *  the workspace are offered, and any name can be typed, since a speaker is
   *  often someone outside it. On someone else's recording the dialog says
   *  that its owner is told.
   *
   *  Where the recording came with a voiceprint of the speaker, naming them
   *  remembers their voice, unless the box is cleared, and this person's own
   *  later recordings name that voice by themselves. A name that came that
   *  way is confirmed or put right here too. */
  let {
    speaker = $bindable(null),
    documentId,
    speakers,
    voiced = [],
    byVoice = [],
    mine = true,
    onnamed,
  }: {
    /** The speaker being named, as the page calls them now; null closes the dialog. */
    speaker?: string | null;
    documentId: string;
    /** Everyone the transcript lists, to say when a name is already someone's. */
    speakers: string[];
    /** The speakers the recording has a voiceprint of: their voice can be remembered. */
    voiced?: string[];
    /** The names given by voice, which nobody has confirmed. */
    byVoice?: string[];
    /** Whether the one naming added the recording. Someone it is shared with
     *  is told that whoever did hears of it. */
    mine?: boolean;
    onnamed: () => void;
  } = $props();

  let el = $state<HTMLDialogElement>();
  let field = $state<HTMLInputElement>();
  let name = $state('');
  let busy = $state(false);
  let error = $state<string | null>(null);
  let people = $state<Person[]>([]);
  let asked = false;
  let remember = $state(true);

  // Who is being named stays on screen while the dialog closes.
  let who = $state('');
  const typed = $derived(name.trim().replace(/\s+/g, ' '));
  const joins = $derived(typed !== '' && typed !== who && speakers.includes(typed));
  const offered = $derived(people.filter((p) => !p.agent && p.name && p.name !== who));
  const hasVoice = $derived(voiced.includes(who));
  const guessed = $derived(byVoice.includes(who));
  // Saying the name a voice gave again confirms it.
  const confirms = $derived(guessed && typed === who);

  $effect(() => {
    if (!el) return;
    if (speaker !== null && !el.open) {
      who = speaker;
      // An engine's label is replaced; a name given before is there to correct.
      name = /^Speaker \d+$/.test(speaker) ? '' : speaker;
      error = null;
      remember = true;
      el.showModal();
      tick().then(() => {
        field?.focus();
        field?.select();
      });
      if (!asked) {
        asked = true;
        api.people().then((r) => (people = r.people)).catch(() => (people = []));
      }
    } else if (speaker === null && el.open) {
      el.close();
    }
  });

  async function save(event: SubmitEvent) {
    event.preventDefault();
    // The same name changes the page only when a voice gave it; with a
    // voiceprint, it can still change what is remembered.
    if (!typed || (typed === who && !guessed && !hasVoice)) {
      speaker = null;
      return;
    }
    busy = true;
    error = null;
    try {
      const res = await api.nameSpeaker(documentId, who, typed, remember);
      const kept = res.remembered > 0 ? ` Their voice is remembered.` : '';
      if (typed === who) {
        toast.success(confirms ? `${typed} confirmed.${kept}` : res.remembered > 0 ? `${typed}’s voice is remembered.` : `${typed}’s voice from this recording is forgotten.`);
      } else {
        toast.success((joins ? `${who} and ${typed} are one speaker now.` : `${who} is ${typed} through the transcript.`) + kept);
      }
      speaker = null;
      onnamed();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'The name could not be saved.';
    } finally {
      busy = false;
    }
  }
</script>

<dialog bind:this={el} class="speaker" aria-labelledby="speaker-title" data-testid="speaker-dialog"
  onclose={() => { if (!el?.open) speaker = null; }}>
  <header>
    <h2 id="speaker-title">{guessed ? `Is this ${who}?` : `Who is ${who}?`}</h2>
    <button class="icon-btn" aria-label="Close" onclick={() => (speaker = null)}><X /></button>
  </header>
  {#if guessed}
    <p class="small muted" data-testid="speaker-by-voice">
      {#if mine}
        Nobody said so: the voice is close to one you named {who} before. Confirm it, or type who it really is.
      {:else}
        Nobody said so: the voice is close to one that whoever added this recording named {who} before. Confirm it,
        or type who it really is.
      {/if}
    </p>
  {:else}
    <p class="small muted">
      Every line of theirs in this transcript carries the name. What was said stays as it was transcribed, and the
      page gains a version, so the one before is in its history.
    </p>
  {/if}
  {#if !mine}
    <p class="small muted" data-testid="speaker-not-mine">
      This recording is someone else’s, shared with you. They are told that you named its speakers.
    </p>
  {/if}
  <form onsubmit={save} novalidate>
    <label class="field">
      <span>Name</span>
      <input bind:this={field} class="input" bind:value={name} maxlength="200" autocomplete="off" list="speaker-people"
        placeholder="Someone here, or anyone else" />
    </label>
    <datalist id="speaker-people">
      {#each offered as p (p.id)}<option value={p.name}></option>{/each}
    </datalist>
    {#if joins}
      <p class="small muted" role="status" data-testid="speaker-joins">
        {typed} is already in this transcript. {who}’s lines join theirs, and the two become one speaker.
      </p>
    {/if}
    {#if hasVoice}
      <label class="remember small">
        <input type="checkbox" bind:checked={remember} data-testid="speaker-remember" />
        <span>
          Remember this voice
          <span class="muted">· {mine ? 'your later recordings name it' : 'recordings you add yourself name it'} by themselves. Forget it any time in <a href="/settings#voices">Settings</a>.</span>
        </span>
      </label>
    {/if}
    {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
    <div class="actions">
      <button class="btn btn-primary" type="submit" disabled={busy || !typed}>{busy ? 'Saving…' : confirms ? 'Confirm' : 'Name'}</button>
      <button class="btn" type="button" onclick={() => (speaker = null)}>Cancel</button>
    </div>
  </form>
</dialog>

<style>
  .speaker {
    width: min(28rem, calc(100vw - 2 * var(--space-4)));
    margin-top: 10vh;
    padding: var(--space-5);
  }
  .speaker[open] { display: flex; flex-direction: column; gap: var(--space-4); }
  header { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
  h2 { font-size: var(--step-1); overflow-wrap: anywhere; }
  p { margin: 0; }
  form { display: flex; flex-direction: column; gap: var(--space-3); }
  .field { display: flex; flex-direction: column; gap: var(--space-1); }
  .field > span { font-size: var(--step--1); font-weight: 500; }
  .actions { display: flex; gap: var(--space-2); }
  .remember { display: flex; gap: var(--space-2); align-items: baseline; }
</style>
