<script lang="ts">
  import { pageTitle } from '$lib/title';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import Field from '$lib/Field.svelte';
  import Helix from '$lib/Helix.svelte';
  import Mark from '$lib/Mark.svelte';
  import { helix } from '$lib/helix';
  import { returnPath, ssoPath } from '$lib/returnTo';
  import { session } from '$lib/session.svelte';
  import { ApiError } from '$lib/types';

  // Why a sign-in through the identity provider came back without a session.
  // The server logs the detail; these say what the person can do about it.
  const ssoErrors: Record<string, string> = {
    no_account: "You signed in, but there is no account here for that address. Ask your organization's managers to add you.",
    inactive: "Your account here has been deactivated. If that is a mistake, tell your organization's managers.",
    denied: 'The sign-in was cancelled.',
    expired: 'That sign-in took too long or was opened in another browser. Try again.',
    unavailable: 'The identity provider could not be reached. Try again in a moment.',
    failed: "The sign-in through your identity provider did not work. Try again, or ask your organization's managers."
  };

  let email = $state('');
  let password = $state('');
  let error = $state<string | null>(null);
  let busy = $state(false);
  // The moving helix could not be fetched: the still one stands in for it.
  let still = $state(false);

  // Where the person was going when they were sent here: a link opened from
  // Slack or an email ends at its page, whichever way they sign in.
  const back = $derived(returnPath(page.url.searchParams.get('return')));

  const ssoError = $derived.by(() => {
    const code = page.url.searchParams.get('sso_error');
    return code ? (ssoErrors[code] ?? ssoErrors.failed) : null;
  });

  // Where an instance offers single sign-on, that is the way in for most
  // people -- on a hosted instance, for everyone -- so it comes first and the
  // password form waits behind a link. Whoever signed in with a password on
  // this browser last time finds the form open.
  const METHOD_KEY = 'codna:sign-in-with';
  let usePassword = $state(false);
  $effect(() => {
    try {
      usePassword = localStorage.getItem(METHOD_KEY) === 'password';
    } catch {
      usePassword = false;
    }
  });
  const remember = (method: 'password' | 'sso') => {
    try {
      localStorage.setItem(METHOD_KEY, method);
    } catch {
      // Remembered for this visit only.
    }
  };

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    error = null;
    busy = true;
    try {
      await session.login(email, password);
      remember('password');
      // A path the server answers, like /auth/desktop, is not a page of
      // this app: load it rather than navigate inside the app.
      if (back.startsWith('/auth/')) window.location.assign(back);
      else await goto(back);
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not sign in.';
    } finally {
      busy = false;
    }
  }
</script>

<svelte:head><title>{pageTitle('Sign in')}</title></svelte:head>

{#snippet passwordForm()}
  <form class="pw" id="password-form" onsubmit={submit}>
    <Field label="Email">
      {#snippet children(a)}<input {...a} class="input" type="email" bind:value={email} autocomplete="username" required />{/snippet}
    </Field>
    <Field label="Password">
      {#snippet children(a)}<input {...a} class="input secret" type="password" bind:value={password} autocomplete="current-password" required />{/snippet}
    </Field>
    <button class="btn btn-lg btn-block {session.sso ? 'btn-outline' : 'btn-primary'}" type="submit" disabled={busy}>
      {busy ? 'Signing in…' : session.sso ? 'Sign in with password' : 'Sign in'}
    </button>
    <p class="faint small forgot">Forgot your password? Your organization's managers can set a new one.</p>
  </form>
{/snippet}

<!-- Two panes: the art (the helix, drawn once, and the tagline) beside the
     card; on a phone the art is a band above it. The canvas fills the art
     by CSS alone, so drawing never moves anything. -->
<div class="login">
  <aside class="art" aria-label="CoDNA">
    <div class="helix">
      {#if still}<Helix />{/if}
      <canvas use:helix={() => (still = true)}></canvas>
    </div>
    <p class="tagline">The memory under your AI tools</p>
  </aside>
  <div class="pane">
    <main class="signin-card">
      <p class="lockup">
        <Mark large />
        {#if session.org}
          <b>{session.org}</b><span class="sep" aria-hidden="true">·</span>
        {/if}
        <span class="wordmark">Co<span class="dna">DNA</span></span>
      </p>
      <h1>Sign in</h1>

      {#if error ?? ssoError}
        <p class="notice notice-error" role="alert">{error ?? ssoError}</p>
      {/if}

      {#if !session.versionKnown}
        <p class="faint small loading">Loading…</p>
      {:else if session.sso}
        <p class="lede">
          {#if session.org}
            Use your {session.org} account. Your pages stay on {session.org}'s own CoDNA.
          {:else}
            Use your organization's account. Your pages stay on its own CoDNA.
          {/if}
        </p>
        <!-- A plain link: the sign-in is a navigation to the provider and back,
             not a request this page makes. -->
        <a class="btn btn-primary btn-lg btn-block sso" href={ssoPath(back)} onclick={() => remember('sso')}>
          Continue with {session.org || 'single'} sign-in
        </a>
        <!-- The password form waits behind the divider: on a hosted CoDNA
             almost everyone signs in through their organization. -->
        <button class="or" type="button" aria-expanded={usePassword || Boolean(error)} aria-controls="password-form" onclick={() => (usePassword = !usePassword)}>
          <span>or use a password</span>
        </button>
        {#if usePassword || error}
          {@render passwordForm()}
        {/if}
      {:else}
        {@render passwordForm()}
      {/if}
    </main>
  </div>
</div>

<style>
  .login { display: grid; grid-template-columns: minmax(0, 1fr) minmax(440px, 40%); min-height: 100dvh; background: var(--bg); }
  .art { position: relative; min-height: 240px; overflow: hidden; background: var(--bg-sunken); }
  .art .helix { position: absolute; inset: 0; }
  .art canvas { position: absolute; inset: 0; display: block; width: 100%; height: 100%; }
  /* The still, where the canvas stays empty: centred, as wide as the drawn
     helix would be. */
  .art .helix :global(.dna-still) {
    position: absolute;
    inset: 0;
    margin: auto;
    width: min(80%, 600px);
    height: auto;
    --dna-bg: var(--bg-sunken);
  }
  /* Over the art, clear of the helix, at text contrast on its surface. */
  .tagline {
    position: absolute;
    left: 56px;
    right: 32px;
    bottom: 48px;
    margin: 0;
    max-width: 22ch;
    color: var(--text);
    font-size: var(--step-3);
    font-weight: 600;
    line-height: 1.3;
    letter-spacing: -0.01em;
    text-wrap: balance;
  }
  .pane { display: flex; align-items: center; justify-content: center; padding: 48px 56px; }
  .signin-card { width: 100%; max-width: 360px; display: flex; flex-direction: column; }
  .lockup { display: flex; align-items: center; gap: 8px; margin: 0; font-size: var(--step-0); }
  .lockup :global(.mark) { width: 28px; height: 28px; flex: none; }
  .lockup b { font-weight: 600; }
  .sep { color: var(--text-faint); }
  .wordmark { font-weight: 650; letter-spacing: -0.01em; }
  h1 { margin: 40px 0 0; font-size: 2rem; font-weight: 700; line-height: 1.2; letter-spacing: -0.015em; }
  .lede { margin: 8px 0 0; color: var(--text-muted); font-size: var(--step-0); line-height: 20px; }
  .notice { margin: 16px 0 0; }
  .loading { margin: 24px 0 0; }
  .btn-block { width: 100%; justify-content: center; }
  .sso { margin-top: 24px; }
  /* The divider, which opens the password form. */
  .or {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    margin: 20px 0 0;
    padding: 4px 0;
    border: 0;
    background: none;
    color: var(--text-faint);
    font: inherit;
    font-size: var(--step--1);
    cursor: pointer;
  }
  .or::before, .or::after { content: ''; flex: 1; height: 1px; background: var(--border); }
  .or:hover { color: var(--text-muted); }
  .or:focus-visible { outline: 2px solid var(--focus); outline-offset: 2px; border-radius: var(--radius-sm); }
  .pw { display: flex; flex-direction: column; gap: 12px; margin-top: 12px; }
  .pw :global(.input) { width: 100%; }
  .pw :global(.input.secret) { font-family: var(--font-mono); font-weight: 450; letter-spacing: 0.05em; }
  .pw .btn { margin-top: 4px; }
  .forgot { margin: 0; text-align: center; }

  /* Narrower: the art is a band above the card; the helix centres above
     the tagline, never under it. */
  @media (max-width: 979px) {
    .login { grid-template-columns: minmax(0, 1fr); grid-template-rows: min(320px, 40vh) 1fr; }
    .art { min-height: 0; }
    .art .helix { bottom: 64px; }
    .pane { align-items: flex-start; }
  }
  @media (min-width: 600px) and (max-width: 979px) and (max-height: 700px) {
    .tagline { bottom: 16px; font-size: 1.25rem; }
  }
  @media (max-width: 599px) {
    .login { grid-template-rows: 260px 1fr; }
    .art .helix { bottom: 56px; }
    .tagline { left: 16px; bottom: 18px; font-size: 1.25rem; }
    .pane { padding: 28px 16px 48px; }
    h1 { margin-top: 28px; }
  }
  :global(:lang(ka)) .tagline, :global(:lang(ka)) h1 { letter-spacing: 0; line-height: 1.3; }
</style>
