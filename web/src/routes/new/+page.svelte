<script lang="ts">
  import { pageTitle } from '$lib/title';
  import { untrack } from 'svelte';
  import { beforeNavigate, goto } from '$app/navigation';
  import Check from '@lucide/svelte/icons/check';
  import X from '@lucide/svelte/icons/x';
  import Link from '@lucide/svelte/icons/link';
  import FileCode from '@lucide/svelte/icons/file-code';
  import { page } from '$app/state';
  import { api } from '$lib/api';
  import { tree } from '$lib/tree.svelte';
  import { docHref, formatAddress, normalizePath, parseAddress, rebaseLinks, relativeHref, slugify, type Address } from '$lib/address';
  import { ask } from '$lib/confirm.svelte';
  import { drafts } from '$lib/editor/drafts';
  import { editorAppearance } from '$lib/editor/appearance.svelte';
  import { keyLabel } from '$lib/shortcuts.svelte';
  import Editor from '$lib/Editor.svelte';
  import Field from '$lib/Field.svelte';
  import FolderPicker from '$lib/FolderPicker.svelte';
  import { SPACE_INFO, placeName } from '$lib/spaces';
  import TagInput from '$lib/TagInput.svelte';
  import { relativeTime } from '$lib/time';
  import { toast } from '$lib/toast.svelte';
  import { ApiError, type Doc, type Space } from '$lib/types';

  // A new page is its title and what it says. Where it goes starts as where
  // the person came from (the folder they were browsing, the page they were
  // reading) and is one click to change; the address it gets is derived from
  // the title, and only changed under "More options".

  const wanted = (page.url.searchParams.get('space') ?? 'wiki') as Space;
  let space = $state<Space>(wanted === 'output' ? 'output' : 'wiki');
  let path = $state(page.url.searchParams.get('path') ?? '');
  let title = $state('');
  let slug = $state('');
  let tags = $state<string[]>([]);
  let content = $state('');
  let busy = $state(false);
  let created = $state(false);
  let error = $state<string | null>(null);
  let restored = $state<string | null>(null);
  let changingPlace = $state(false);
  let editor = $state<ReturnType<typeof Editor>>();

  // A draft of an unfinished new document comes back the next time this page
  // opens, whatever closed it.
  const draft = drafts.loadNew();
  if (draft && (draft.title || draft.content)) {
    space = draft.space;
    path = draft.path;
    title = draft.title;
    slug = draft.slug;
    tags = draft.tags;
    content = draft.content;
    restored = draft.savedAt;
  }

  const folder = $derived(normalizePath(path));
  const target = $derived<Address>({ space, path: folder, slug: slugify(slug) || slugify(title) || 'untitled' });
  const address = $derived(formatAddress(target));

  // Links are written relative to where the page will live. If that changes
  // before it is created, they are rewritten to still reach the same pages:
  // nothing rewrites a document's own links once it exists.
  let lastPlace: Address = untrack(() => target);
  $effect(() => {
    const now = target;
    if (now.space === lastPlace.space && now.path === lastPlace.path) return;
    const body = untrack(() => content);
    const rebased = rebaseLinks(body, lastPlace, now);
    lastPlace = now;
    if (rebased !== body) content = rebased;
  });

  /* --- Writing a wiki page from source material --------------------------- */

  // From a raw document's "Write a wiki page from this": start with a link back
  // to it, so what is written can be traced to its source.
  const fromAddress = page.url.searchParams.get('from') ?? '';
  let source = $state<Doc | null>(null);
  $effect(() => {
    if (!fromAddress) return;
    api
      .byAddress(fromAddress)
      .then(({ document }) => {
        source = document;
        if (!untrack(() => restored)) startFromSource();
      })
      .catch(() => {
        error = 'The source material could not be opened. You can still write the page.';
      });
  });

  function startFromSource() {
    if (!source) return;
    const from = parseAddress(source.address);
    if (!from) return;
    if (!title) title = source.title;
    content = `Source: [${source.title.replace(/[[\]]/g, (c) => `\\${c}`)}](${relativeHref(target, from)})\n\n${content}`;
  }

  function useSourceInstead() {
    drafts.clearNew();
    title = slug = content = '';
    tags = [];
    restored = null;
    startFromSource();
  }

  /* --- Drafts and leaving ------------------------------------------------- */

  const dirty = $derived(Boolean(title || content || tags.length || slug) && !created);

  $effect(() => {
    const snapshot = { space, path, title, slug, tags: [...tags], content, savedAt: new Date().toISOString() };
    if (!dirty) return;
    const timer = setTimeout(() => drafts.saveNew(snapshot), 500);
    return () => clearTimeout(timer);
  });

  beforeNavigate((nav) => {
    if (dirty && !confirm('Leave this page? Your unfinished document is kept as a draft on this device.')) nav.cancel();
  });

  function discardDraft() {
    drafts.clearNew();
    title = slug = content = '';
    tags = [];
    restored = null;
  }


  /** Create, as Done saves an existing page: back to reading it. ⌘S
   *  creates and goes on writing, as it saves and stays elsewhere. */
  async function submit(event?: SubmitEvent, stay = false) {
    event?.preventDefault();
    // ⌘S, Enter and the button can all arrive for one press; one create.
    if (busy || created) return;
    if (!title.trim()) {
      error = 'A title is required.';
      return;
    }
    busy = true;
    error = null;
    const at = stay ? editor?.cursor() : null;
    try {
      const { document } = await api.create({
        space,
        title,
        content,
        path: path || undefined,
        slug: slug || undefined,
        tags: tags.length ? tags : undefined,
        // A --- block typed at the top is the page's frontmatter.
        frontmatter_in_content: true,
      });
      created = true;
      drafts.clearNew();
      toast.success(`Created “${document.title}”`);
      tree.invalidate(document.space);
      await goto(docHref(document.address) + (stay ? `?edit=${at ?? ''}` : ''));
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not create the document.';
    } finally {
      busy = false;
    }
  }

  /** Cancel, as when editing: what was written goes, once confirmed. */
  async function cancel() {
    if (dirty) {
      const ok = await ask({
        title: 'Discard this page?',
        body: 'The draft kept on this device goes too.',
        confirmLabel: 'Discard',
        danger: true,
      });
      if (!ok) return;
    }
    drafts.clearNew();
    created = true;
    if (history.length > 1) history.back();
    else await goto('/');
  }

  function onkeydown(e: KeyboardEvent) {
    // The editor answers ⌘S itself and marks the key handled; this is for
    // the title, folder and tag fields.
    if (e.defaultPrevented) return;
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
      e.preventDefault();
      submit(undefined, true);
    }
  }
  // On the form as a whole, so ⌘S works from any of its fields.
  let form = $state<HTMLFormElement>();
  $effect(() => {
    const el = form;
    if (!el) return;
    el.addEventListener('keydown', onkeydown);
    return () => el.removeEventListener('keydown', onkeydown);
  });
</script>

<svelte:head><title>{pageTitle('New document')}</title></svelte:head>
<svelte:window onbeforeunload={(e) => { if (dirty) e.preventDefault(); }} />

<!-- Laid out as a page being edited is: where it is, the title, its tags,
     then the same row of actions, and the text. Writing a new page and
     editing an old one are one thing to learn. -->
<div class="page">
<form bind:this={form} onsubmit={submit}>
  <header>
    <div class="place">
      <span class="muted small">In</span>
      <span class="space-badge space-{space}">{SPACE_INFO[space].label}</span>
      {#if folder}<span class="small">{placeName(space, folder)}</span>{/if}
      <button class="link-btn small" type="button" aria-expanded={changingPlace} aria-controls="place-fields" onclick={() => (changingPlace = !changingPlace)}>
        {changingPlace ? 'Close' : 'Change'}
      </button>
      <span class="faint small">· Only you can see it until you share it</span>
    </div>
    {#if changingPlace}
      <div class="row" id="place-fields">
        <Field label="Space">
          {#snippet children(a)}
            <select {...a} class="input" bind:value={space}>
              <option value="wiki">{SPACE_INFO.wiki.label} — {SPACE_INFO.wiki.hint.toLowerCase()}</option>
              <option value="output">{SPACE_INFO.output.label} — {SPACE_INFO.output.hint.toLowerCase()}</option>
            </select>
          {/snippet}
        </Field>
        <Field label="Folder" optional>
          {#snippet children(a)}<FolderPicker {space} bind:value={path} attrs={a} />{/snippet}
        </Field>
        <Field label="Address" optional hint="The last part of the address, from the title unless set here.">
          {#snippet children(a)}<input {...a} class="input" bind:value={slug} placeholder={slugify(title) || 'laptop-setup'} />{/snippet}
        </Field>
        <p class="small faint preview">Will be <code>{address}</code></p>
      </div>
    {/if}

    <!-- A title written as the heading it will be, as on a document's page. -->
    <input class="title-input" bind:value={title} placeholder="Title" aria-label="Title" required />

    <div class="props">
      <TagInput bind:tags label="Add a tag" inline />
    </div>

    <div class="actions">
      <button class="btn btn-primary" type="submit" disabled={busy}>
        <Check /> {busy ? 'Creating…' : 'Create'}
      </button>
      <button class="btn" type="button" onclick={cancel}><X /> Cancel</button>
      <button class="btn" type="button" onclick={() => editor?.insertLink('button')} aria-label="Link to a page" title="Link to a page ({keyLabel('mod')}K or [[ while writing)">
        <Link /> <span class="wide-only">Link</span>
      </button>
      <button class="btn" type="button" aria-pressed={editorAppearance.value === 'source'} onclick={() => editorAppearance.toggle()} aria-label="Source" title="Show the markdown as it is written">
        <FileCode /> <span class="wide-only">Source</span>
      </button>
      <span class="faint small hint wide-only">{keyLabel('mod')}S to create and keep writing</span>
    </div>
  </header>

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
  {#if restored}
    <p class="notice small" role="status">
      Draft from {relativeTime(restored)} restored.
      <button class="btn small" type="button" onclick={discardDraft}>Discard draft</button>
      {#if source}
        <button class="btn small" type="button" onclick={useSourceInstead}>Start from “{source.title}” instead</button>
      {/if}
    </p>
  {/if}

  <Editor
    bind:this={editor}
    bind:value={content}
    label="Content"
    minHeight="24rem"
    placeholder="Start writing…"
    onsave={() => submit(undefined, true)}
    oncancel={cancel}
    linkFrom={address}
    toolbar={false}
    {title}
  />
</form>
</div>

<style>
  /* The measure of a document's text, at the same left edge as a document's
     page, so the page does not move when it is created. */
  form { max-width: var(--measure); display: flex; flex-direction: column; gap: var(--space-4); }
  header { display: flex; flex-direction: column; gap: var(--space-3); margin-bottom: var(--space-2); }
  .title-input {
    font: inherit;
    font-size: var(--step-title);
    font-weight: 700;
    letter-spacing: -0.015em;
    line-height: 1.2;
    width: 100%;
    padding: 0;
    border: 0;
    background: transparent;
    color: var(--text);
  }
  .title-input:focus { outline: none; }
  .title-input:focus-visible { outline: 2px solid var(--focus); outline-offset: 4px; border-radius: 2px; }
  .title-input:lang(ka) { font-weight: 600; line-height: 1.3; letter-spacing: 0; }
  .title-input::placeholder { color: var(--text-faint); }
  .place { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; min-height: 1.4rem; }
  .props { display: flex; gap: var(--space-3); align-items: center; flex-wrap: wrap; min-height: 1.6rem; }
  .props :global(.tags) { flex: 1 1 16rem; }
  .actions { display: flex; gap: var(--space-2); align-items: center; flex-wrap: wrap; }
  .hint { white-space: nowrap; }
  .link-btn {
    border: 0; padding: 0; background: none; font: inherit; cursor: pointer;
    color: var(--accent); text-decoration: underline; text-underline-offset: 2px;
  }
  .row { display: grid; grid-template-columns: 1fr 1fr; gap: var(--space-4); }
  .preview { margin: 0; grid-column: 1 / -1; overflow-wrap: anywhere; }
  .notice .btn { margin-left: var(--space-2); }
  @media (max-width: 640px) { .row { grid-template-columns: 1fr; } }
  @media (max-width: 600px) { .wide-only { display: none; } }
</style>
