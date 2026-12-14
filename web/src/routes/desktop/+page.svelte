<script lang="ts">
  import { pageTitle } from '$lib/title';
  import Download from '@lucide/svelte/icons/download';
  import CopyBlock from '$lib/CopyBlock.svelte';
  import { DESKTOP_DOWNLOADS, detectOS, type DesktopOS } from '$lib/desktopApp';
  import { instance } from '$lib/instance.svelte';

  // CoDNA Desktop is the same knowledge base as an app on the computer: it
  // works with the keyboard, keeps the pages you opened for when you're
  // offline, and shows the inbox. This page offers the build for the system
  // the browser runs on, the others under it, and the address to sign in
  // with, which is this CoDNA's own.

  let os = $state<DesktopOS | null>(null);
  $effect(() => {
    os = detectOS(navigator as Navigator & { userAgentData?: { platform?: string; mobile?: boolean } });
    void instance.load().catch(() => {});
  });

  const NAMES: Record<DesktopOS, string> = { mac: 'macOS', windows: 'Windows', linux: 'Linux' };
  const yours = $derived(os ? DESKTOP_DOWNLOADS.filter((d) => d.os === os) : []);
  const others = $derived(os ? DESKTOP_DOWNLOADS.filter((d) => d.os !== os) : DESKTOP_DOWNLOADS);
  const address = $derived(typeof location === 'undefined' ? '' : location.origin);
  const org = $derived(instance.current?.org_name || 'this CoDNA');
</script>

<svelte:head><title>{pageTitle('Desktop app')}</title></svelte:head>

<div class="page">
  <header>
    <h1 class="page-title">Desktop app</h1>
    <p class="lead">
      {org} as an app on your computer: find any page from the keyboard, read what you opened before when you're
      offline, and see your inbox without a browser tab.
    </p>
  </header>

  {#if os}
    <section aria-labelledby="yours-h" class="card">
      <h2 id="yours-h">For {NAMES[os]}</h2>
      <div class="downloads">
        {#each yours as d, i (d.href)}
          <a class={i === 0 ? 'btn btn-primary' : 'btn'} href={d.href} download><Download /> Download for {d.label}{d.kind ? ` (${d.kind})` : ''}</a>
          <span class="muted small">{d.detail}</span>
        {/each}
      </div>
    </section>
  {/if}

  <section aria-labelledby="signin-h">
    <h2 id="signin-h">Then sign in</h2>
    <p class="muted">
      Open the app and give it this address. It opens your browser to sign in, the way you sign in here.
    </p>
    <CopyBlock value={address} label="Copy address" />
  </section>

  <section aria-labelledby="others-h">
    <h2 id="others-h">{os ? 'Other systems' : 'Download'}</h2>
    <ul class="list">
      {#each others as d (d.href)}
        <li>
          <a href={d.href} download><Download /> {d.label}{d.kind ? ` (${d.kind})` : ''}</a>
          <span class="muted small">{d.detail}</span>
        </li>
      {/each}
    </ul>
    <p class="muted small">
      The app updates itself on macOS. On Windows and Linux it says when a new version is out; download it here
      again to update.
    </p>
  </section>
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-6); }
  header { display: flex; flex-direction: column; gap: var(--space-2); }
  .lead { margin: 0; color: var(--text-muted); font-size: var(--step-1); max-width: var(--measure); }
  section { display: flex; flex-direction: column; gap: var(--space-3); }
  section > p { margin: 0; max-width: var(--measure); }
  h2 { font-size: var(--step-1); }
  .card { padding: var(--space-5); border: 1px solid var(--border); border-radius: var(--radius-lg); background: var(--bg-raised); }
  .downloads { display: grid; grid-template-columns: auto 1fr; align-items: center; gap: var(--space-2) var(--space-3); }
  .downloads .btn { text-decoration: none; justify-self: start; }
  .list { margin: 0; padding: 0; list-style: none; display: flex; flex-direction: column; gap: var(--space-2); }
  .list li { display: flex; flex-wrap: wrap; align-items: baseline; gap: var(--space-1) var(--space-3); }
  .list a { display: inline-flex; align-items: center; gap: var(--space-1); min-width: 9em; }
  .list :global(svg.lucide), .downloads :global(svg.lucide) { width: 1em; height: 1em; }
  @media (max-width: 40rem) {
    .downloads { grid-template-columns: 1fr; }
  }
</style>
