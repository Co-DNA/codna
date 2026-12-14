<script lang="ts">
  import { pageTitle } from '$lib/title';
  import { api } from '$lib/api';
  import Field from '$lib/Field.svelte';
  import { spaceLabel } from '$lib/spaces';
  import { session } from '$lib/session.svelte';
  import { keyLabel, shortcuts } from '$lib/shortcuts.svelte';
  import ThemeToggle from '$lib/ThemeToggle.svelte';
  import { toast } from '$lib/toast.svelte';
  import { dollars, spent, tokens } from '$lib/money';
  import { ask } from '$lib/confirm.svelte';
  import { ApiError, type Group, type ModelChoices, type ModelUse, type OwnModelKeys, type Space, type Voice } from '$lib/types';

  /** Settings for oneself. Running the instance is not here, or anywhere in
   *  this UI: it is the organization's managers', with a management token. */
  const user = $derived(session.user);
  // A password can only be changed by someone who has one. An account made
  // for single sign-on has none, and a token has nothing to change.
  const hasPassword = $derived(user?.via === 'session' && user?.has_password !== false);
  // How this person signs in. Not `via`: every web session says "session",
  // whether it began with a password or at the identity provider.
  const signIn = $derived(
    user?.has_password === false
      ? 'Single sign-on'
      : session.sso
        ? 'Password, or single sign-on'
        : 'Password',
  );

  // A name comes from whoever added the person, or their identity provider,
  // which may only know the part of the address before its @. Theirs to say.
  let nameDraft = $state('');
  let nameBusy = $state(false);
  let nameError = $state<string | null>(null);
  $effect(() => {
    if (user && !nameDraft) nameDraft = user.name;
  });
  const nameChanged = $derived(!!user && nameDraft.trim() !== '' && nameDraft.trim() !== user.name);

  async function saveName(e: SubmitEvent) {
    e.preventDefault();
    nameError = null;
    nameBusy = true;
    try {
      const res = await api.setName(nameDraft.trim());
      session.user = res.user;
      nameDraft = res.user.name;
      toast.success('Name saved.');
    } catch (err) {
      nameError = err instanceof ApiError ? err.message : 'Could not save the name.';
    } finally {
      nameBusy = false;
    }
  }

  let current = $state('');
  let next = $state('');
  let again = $state('');
  let busy = $state(false);
  let error = $state<string | null>(null);

  async function changePassword(e: SubmitEvent) {
    e.preventDefault();
    error = null;
    if (next.length < 12) {
      error = 'The new password must be at least 12 characters.';
      return;
    }
    if (next !== again) {
      error = 'The two copies of the new password differ.';
      return;
    }
    busy = true;
    try {
      await api.changePassword(current, next);
      current = next = again = '';
      toast.success('Password changed. You stay signed in here.');
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not change the password.';
    } finally {
      busy = false;
    }
  }

  // An export of what this person can read; the link is rebuilt as the
  // options change, so the download is a plain navigation the browser streams
  // to disk.
  const spaceOrder: Space[] = ['wiki', 'raw', 'output'];
  let withHistory = $state(false);
  let includeDeleted = $state(false);
  let withOriginals = $state(true);
  let spaces = $state<Space[]>(['raw', 'wiki', 'output']);
  const exportHref = $derived(api.exportUrl({
    with_history: withHistory, include_deleted: includeDeleted, with_originals: withOriginals,
    spaces: spaces.length === 3 ? undefined : spaces,
  }));
  function toggleSpace(s: Space) {
    spaces = spaces.includes(s) ? spaces.filter((x) => x !== s) : [...spaces, s];
  }

  // What this person's agents asked of models this month (adr/0026), and
  // what is left of the budget everyone shares. Shown once the instance asks
  // models, or they have asked some.
  let modelUses = $state<ModelUse[] | null>(null);
  let models = $state<ModelChoices | null>(null);
  $effect(() => {
    api.ownModelUsage().then((r) => (modelUses = r.uses)).catch(() => (modelUses = []));
    api.models().then((r) => (models = r.models)).catch(() => (models = null));
  });
  const modelTotal = $derived((modelUses ?? []).reduce((n, u) => n + u.cost_micros, 0));

  // Model keys of the person's own (adr/0072): their chat may then talk to
  // the models each reaches, billed to them by the provider. Shown once the
  // instance allows it. A key is sent once and never shown again.
  const providerNames: Record<string, string> = { anthropic: 'Anthropic', openai: 'OpenAI', gemini: 'Google Gemini' };
  const keyHints: Record<string, string> = {
    anthropic: 'console.anthropic.com → API keys',
    openai: 'platform.openai.com → API keys',
    gemini: 'aistudio.google.com → Get API key',
  };
  let ownKeys = $state<OwnModelKeys | null>(null);
  let keyDraft = $state<Record<string, string>>({});
  let keyBusy = $state<string | null>(null);
  let keyError = $state<Record<string, string>>({});
  $effect(() => {
    api.ownModelKeys().then((r) => (ownKeys = r)).catch(() => (ownKeys = null));
  });
  const keyOf = (p: string) => ownKeys?.keys.find((k) => k.provider === p);
  async function keyAction(p: string, run: () => Promise<OwnModelKeys>, done: string) {
    keyBusy = p;
    keyError = { ...keyError, [p]: '' };
    try {
      ownKeys = await run();
      keyDraft = { ...keyDraft, [p]: '' };
      toast.success(done);
    } catch (err) {
      keyError = { ...keyError, [p]: err instanceof ApiError ? err.message : 'That did not work. Try again.' };
    } finally {
      keyBusy = null;
    }
  }
  function saveKey(e: SubmitEvent, p: string) {
    e.preventDefault();
    const key = (keyDraft[p] ?? '').trim();
    if (!key) return;
    keyAction(p, () => api.setOwnModelKey(p, key), `${providerNames[p]} key kept. Its models are in your chat.`);
  }
  async function removeKey(p: string) {
    const ok = await ask({
      title: `Remove your ${providerNames[p]} key?`,
      body: 'Your chat stops offering its models. The key is forgotten here; it still works at the provider until you revoke it there.',
      confirmLabel: 'Remove',
      danger: true,
    });
    if (ok) keyAction(p, () => api.removeOwnModelKey(p), `${providerNames[p]} key removed.`);
  }

  // The groups this person is in: what is shared with one reaches them.
  let myGroups = $state<Group[] | null>(null);
  $effect(() => {
    api.myGroups().then((r) => (myGroups = r.groups)).catch(() => (myGroups = []));
  });

  // The people this person named in transcripts, whose voices are remembered
  // for them (adr/0067): theirs to see and to forget. Shown once there is one.
  let voices = $state<Voice[]>([]);
  $effect(() => {
    api.voices().then((r) => (voices = r.voices ?? [])).catch(() => (voices = []));
  });
  async function forget(v: Voice) {
    const ok = await ask({
      title: `Forget ${v.name}’s voice?`,
      body: `Your later recordings stop naming ${v.name} by voice. The transcripts that already carry the name keep it.`,
      confirmLabel: 'Forget',
      danger: true,
    });
    if (!ok) return;
    try {
      await api.forgetVoice(v.name);
      voices = voices.filter((x) => x.name !== v.name);
      toast.success(`${v.name}’s voice is forgotten`);
    } catch (err) {
      toast.error(err instanceof ApiError ? err.message : 'The voice could not be forgotten.');
    }
  }
</script>

<svelte:head><title>{pageTitle('Settings')}</title></svelte:head>

<div class="page">
  <h1 class="page-title-sm">Settings</h1>

  {#if user}
    <section>
      <h2>Account</h2>
      <form class="name" onsubmit={saveName}>
        {#if nameError}<p class="notice notice-error" role="alert">{nameError}</p>{/if}
        <Field label="Name" hint="Shown as the owner of your pages and the author of your changes.">
          {#snippet children(a)}<input {...a} class="input" bind:value={nameDraft} maxlength="200" autocomplete="name" required />{/snippet}
        </Field>
        <button class="btn" type="submit" disabled={nameBusy || !nameChanged}>{nameBusy ? 'Saving…' : 'Save name'}</button>
      </form>
      <dl>
        <dt class="small muted">Email</dt><dd>{user.email}</dd>
        <dt class="small muted">Sign-in</dt><dd>{signIn}</dd>
      </dl>
      <p class="muted small">Accounts and groups are run by your organization's managers.</p>
    </section>

    {#if hasPassword}
    <section>
      <h2>Password</h2>
        <form class="pw" onsubmit={changePassword}>
          {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
          <Field label="Current password">
            {#snippet children(a)}<input {...a} class="input" type="password" bind:value={current} autocomplete="current-password" required />{/snippet}
          </Field>
          <Field label="New password" hint="At least 12 characters.">
            {#snippet children(a)}<input {...a} class="input" type="password" bind:value={next} autocomplete="new-password" minlength="12" required />{/snippet}
          </Field>
          <Field label="New password, again">
            {#snippet children(a)}<input {...a} class="input" type="password" bind:value={again} autocomplete="new-password" required />{/snippet}
          </Field>
          <button class="btn btn-primary" type="submit" disabled={busy}>{busy ? 'Changing…' : 'Change password'}</button>
        </form>
    </section>
    {/if}

    <section>
      <h2>Your groups</h2>
      {#if myGroups === null}
        <p class="faint small">Loading…</p>
      {:else}
        <ul class="chips">
          {#each myGroups as g (g.id)}<li class="tag" title={g.description ?? ''}>{g.name}</li>{/each}
        </ul>
      {/if}
      <p class="muted small">
        What is shared with a group reaches everyone in it. <a href="/groups">All groups, and who is in them</a>
      </p>
    </section>
  {/if}

  {#if ownKeys?.allowed}
    <section data-testid="own-model-keys">
      <h2>Your AI keys</h2>
      <p class="muted small">
        Add an API key of your own and the chat can answer with any model it reaches. Your provider bills you for
        those answers, so they use none of the chat budget here. A key is kept sealed and never shown again.
      </p>
      <ul class="keys">
        {#each ownKeys.providers as p (p)}
          {@const k = keyOf(p)}
          <li>
            <div class="key-head">
              <strong>{providerNames[p] ?? p}</strong>
              {#if k}
                <span class="faint small">· {k.models.length} {k.models.length === 1 ? 'model' : 'models'}, checked {new Date(k.checked_at).toLocaleDateString()}</span>
                <span class="grow"></span>
                <button class="btn small" disabled={keyBusy === p}
                  onclick={() => keyAction(p, () => api.checkOwnModelKey(p), `Checked: the ${providerNames[p]} key works.`)}>Check again</button>
                <button class="btn small" disabled={keyBusy === p} onclick={() => removeKey(p)}>Remove</button>
              {/if}
            </div>
            {#if k}
              <p class="faint small mono">{k.models.join(', ')}</p>
            {:else}
              <form class="key-form" onsubmit={(e) => saveKey(e, p)}>
                <input type="password" autocomplete="off" spellcheck="false" placeholder="API key"
                  aria-label="{providerNames[p]} API key" bind:value={keyDraft[p]} />
                <button class="btn small" type="submit" disabled={keyBusy === p || !(keyDraft[p] ?? '').trim()}>
                  {keyBusy === p ? 'Checking…' : 'Add'}
                </button>
              </form>
              <p class="faint small">From {keyHints[p]}.</p>
            {/if}
            {#if keyError[p]}<p class="notice notice-error" role="alert">{keyError[p]}</p>{/if}
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  {#if modelUses && (modelUses.length > 0 || models?.on)}
    <section data-testid="own-model-use">
      <h2>Your agents this month</h2>
      {#if modelUses.length === 0}
        <p class="muted small">None of your agents has asked a model this month.</p>
      {:else}
        <p class="muted small">
          {spent(modelTotal)} so far{models?.on ? `, of a budget everyone here shares: ${dollars(models.budget_left_cents)} left` : ''}.
        </p>
        <ul class="uses small">
          {#each modelUses as u (`${u.automation_id}-${u.model}`)}
            <li>
              {#if u.automation_id}<a href="/automations/{u.automation_id}">{u.automation_name}</a>{:else}{u.automation_name || 'A deleted agent'}{/if}
              <span class="faint">
                · <span class="mono">{u.model}</span> · {u.asks} {u.asks === 1 ? 'ask' : 'asks'}{u.failed ? `, ${u.failed} failed` : ''}
                · {tokens(u.tokens_in)} in, {tokens(u.tokens_out)} out · {spent(u.cost_micros)}
              </span>
            </li>
          {/each}
        </ul>
      {/if}
      <a class="btn" href="/agents">Your agents</a>
    </section>
  {/if}

  {#if voices.length > 0}
    <section id="voices" data-testid="voices">
      <h2>Remembered voices</h2>
      <p class="muted small">
        People you named in a transcript. When one of them speaks in a recording you add later, the transcript
        carries their name by itself, marked as named by voice. Only your recordings use them.
      </p>
      <ul class="uses small">
        {#each voices as v (v.name)}
          <li class="voice">
            <span>{v.name} <span class="faint">· named in {v.samples} {v.samples === 1 ? 'recording' : 'recordings'}</span></span>
            <button class="btn small" onclick={() => forget(v)}>Forget</button>
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  <section>
    <h2>AI agents</h2>
    <p class="muted small">Claude, or any agent that speaks MCP, can read and write here as you.</p>
    <a class="btn" href="/connect">Connect an AI agent</a>
  </section>

  <section>
    <h2>Appearance</h2>
    <div class="theme">
      <ThemeToggle />
      <span class="muted small">System follows the operating system's choice.</span>
    </div>
  </section>

  <section>
    <h2>Keyboard shortcuts</h2>
    <p class="muted small">
      Press <kbd>?</kbd> anywhere for the list: <kbd>{keyLabel('mod')}</kbd><kbd>K</kbd> to find a page,
      <kbd>e</kbd> to edit one.
    </p>
    <button class="btn" onclick={() => (shortcuts.sheetOpen = true)}>Show keyboard shortcuts</button>
  </section>

  <section>
    <h2>Export what you can read</h2>
    <p class="muted small">
      Everything you can read, as markdown files with frontmatter in a tar.gz, browsable without CoDNA.
      It holds your share of the knowledge base, not all of it.
    </p>
    <div class="options">
      <label><input type="checkbox" bind:checked={withHistory} /> Every revision, not only the current text</label>
      <label><input type="checkbox" bind:checked={includeDeleted} /> Deleted documents too</label>
      <label><input type="checkbox" bind:checked={withOriginals} /> Original uploaded files</label>
      <span class="spaces">
        Spaces:
        {#each spaceOrder as s (s)}
          <label><input type="checkbox" checked={spaces.includes(s)} onchange={() => toggleSpace(s)} /> {spaceLabel(s)}</label>
        {/each}
      </span>
    </div>
    <a class="btn btn-primary" href={exportHref} download aria-disabled={spaces.length === 0} class:disabled={spaces.length === 0}>Download export</a>
  </section>
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-6); }
  /* Forms read best narrow; at the shared left edge, not centred. */
  .page > :global(*) { max-width: 40rem; }
  h2 { font-size: var(--step-1); margin-bottom: var(--space-2); }
  section { display: flex; flex-direction: column; gap: var(--space-2); }
  section > p { margin: 0; }
  dl { display: grid; grid-template-columns: max-content 1fr; gap: var(--space-1) var(--space-4); margin: 0; }
  kbd + kbd { margin-left: 0.15em; }
  dd { margin: 0; }
  .pw, .name { display: flex; flex-direction: column; gap: var(--space-3); max-width: 24rem; }
  .name .btn { align-self: flex-start; }
  .pw .btn { align-self: flex-start; }
  .theme { display: flex; align-items: center; gap: var(--space-3); flex-wrap: wrap; }
  .chips { list-style: none; margin: 0; padding: 0; display: flex; gap: var(--space-2); flex-wrap: wrap; }
  .btn { align-self: flex-start; }
  .btn.disabled { pointer-events: none; opacity: 0.5; }
  .options { display: flex; flex-direction: column; gap: var(--space-2); }
  .options label { display: inline-flex; gap: var(--space-2); align-items: center; }
  .spaces { display: inline-flex; gap: var(--space-3); align-items: center; flex-wrap: wrap; }
  .voice { display: flex; align-items: center; justify-content: space-between; gap: var(--space-3); }
  .voice .btn { align-self: auto; }
  .uses { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: var(--space-1); overflow-wrap: anywhere; }
  .keys { list-style: none; padding: 0; margin: 0.5rem 0 0; display: grid; gap: 0.9rem; }
  .key-head { display: flex; align-items: baseline; gap: 0.5rem; flex-wrap: wrap; }
  .key-head .grow { flex: 1; }
  .key-form { display: flex; gap: 0.5rem; margin-top: 0.35rem; }
  .key-form input { flex: 1; min-width: 0; }
  .keys .mono { margin: 0.25rem 0 0; overflow-wrap: anywhere; }
</style>
