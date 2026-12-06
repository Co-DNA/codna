<script lang="ts">
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import Folder from '@lucide/svelte/icons/folder';
  import FolderPlus from '@lucide/svelte/icons/folder-plus';
  import { normalizePath } from '$lib/address';
  import { nearest } from '$lib/folders';
  import { api } from '$lib/api';
  import type { FieldAttrs } from '$lib/Field.svelte';
  import { placeName, spaceLabel } from '$lib/spaces';
  import type { FolderEntry, Space } from '$lib/types';

  /** Where in a space something goes: a folder that exists, chosen from a
   *  list, or a new one, said to be new. The field is still the path as an
   *  address spells it ("engineering/onboarding") and still takes typing;
   *  what changed is that a typo no longer quietly makes a folder -- the line
   *  under it says "new folder" and offers the one that was probably meant.
   *
   *  An ARIA 1.2 combobox: the list opens on typing, Down or the button, not
   *  on focus, so tabbing through a form does not throw a list over it. */
  let {
    space,
    value = $bindable(''),
    attrs,
    placeholder = 'engineering/onboarding',
  }: { space: Space; value?: string; attrs: FieldAttrs; placeholder?: string } = $props();

  const listId = $derived(`${attrs.id}-folders`);
  const statusId = $derived(`${attrs.id}-status`);
  let folders = $state<FolderEntry[]>([]);
  let loaded = $state(false);
  let open = $state(false);
  let active = $state(-1);

  $effect(() => {
    const s = space;
    loaded = false;
    api
      .folders(s)
      .then((r) => {
        if (s === space) folders = r.folders;
      })
      // An older server has no such list: the field is free text, as before.
      .catch(() => (folders = []))
      .finally(() => {
        if (s === space) loaded = true;
      });
  });

  const path = $derived(normalizePath(value));
  const known = $derived(folders.find((f) => f.path === path) ?? null);
  const paths = $derived(folders.map((f) => f.path));

  /** The folder a path that does not exist probably meant, if one is close. */
  const meant = $derived(path && !known && loaded ? nearest(path, paths) : null);

  type Option = { kind: 'top' | 'folder' | 'new'; path: string; label: string; hint: string };

  const options = $derived.by((): Option[] => {
    const q = value.trim().toLowerCase();
    const out: Option[] = [];
    if (!q) out.push({ kind: 'top', path: '', label: `Top of ${spaceLabel(space)}`, hint: '' });
    const matches = folders
      .map((f) => ({ f, words: placeName(space, f.path) }))
      .filter(({ f, words }) => !q || f.path.includes(normalizePath(q) || q) || words.toLowerCase().includes(q))
      // Where the typing starts a path, that path first; then the rest in
      // the order the tree has them.
      .sort((a, b) => Number(!a.f.path.startsWith(path || q)) - Number(!b.f.path.startsWith(path || q)))
      .slice(0, 12);
    for (const { f, words } of matches) {
      out.push({ kind: 'folder', path: f.path, label: words, hint: f.path });
    }
    // A slip of a letter matches nothing as typed; the folder it probably
    // meant goes first, so Enter takes that rather than making a new one.
    if (meant && !matches.some(({ f }) => f.path === meant)) {
      out.unshift({ kind: 'folder', path: meant, label: placeName(space, meant), hint: meant });
    }
    if (path && !known) out.push({ kind: 'new', path, label: `New folder “${path}”`, hint: '' });
    return out;
  });

  function choose(o: Option) {
    value = o.path;
    open = false;
    active = -1;
  }

  function onkeydown(e: KeyboardEvent) {
    if (e.isComposing) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (!open) {
        open = true;
        active = 0;
        return;
      }
      const n = options.length;
      if (n) active = active < 0 ? (e.key === 'ArrowDown' ? 0 : n - 1) : (active + (e.key === 'ArrowDown' ? 1 : -1) + n) % n;
    } else if (e.key === 'Enter') {
      // With an option highlighted, Enter takes it rather than submitting.
      if (open && options[active]) {
        e.preventDefault();
        choose(options[active]);
      }
    } else if (e.key === 'Escape') {
      if (open) {
        // Closes the list, not the dialog around it.
        e.preventDefault();
        e.stopPropagation();
        open = false;
      }
    }
  }
</script>

<div class="picker">
  <div class="combo">
    <div class="row">
      <input
        {...attrs}
        class="input"
        role="combobox"
        aria-autocomplete="list"
        aria-expanded={open && options.length > 0}
        aria-controls={listId}
        aria-activedescendant={open && options[active] ? `${listId}-${active}` : undefined}
        aria-describedby={[attrs['aria-describedby'], statusId].filter(Boolean).join(' ')}
        bind:value
        {placeholder}
        autocomplete="off"
        spellcheck="false"
        oninput={() => {
          open = true;
          active = value.trim() ? 0 : -1;
        }}
        {onkeydown}
        onblur={() => (open = false)}
      />
      <button
        type="button"
        class="btn toggle"
        aria-label="Show the list"
        title="Show the folders there are"
        aria-expanded={open}
        aria-controls={listId}
        tabindex="-1"
        onmousedown={(e) => e.preventDefault()}
        onclick={() => {
          open = !open;
          active = -1;
        }}
      ><ChevronDown /></button>
    </div>

    {#if open && options.length > 0}
      <!-- Named without "folder", so the field stays the one thing labelled
           Folder. -->
      <ul id={listId} role="listbox" aria-label="Places in {spaceLabel(space)}">
        {#each options as o, i (o.kind + o.path)}
          <!-- Pressed with the pointer before the input blurs, so the choice
               lands; the list closes on blur otherwise. -->
          <li
            id="{listId}-{i}"
            role="option"
            aria-selected={i === active}
            class:active={i === active}
            class:new={o.kind === 'new'}
            onmousedown={(e) => { e.preventDefault(); choose(o); }}
            onmouseenter={() => (active = i)}
          >
            {#if o.kind === 'new'}<FolderPlus />{:else}<Folder />{/if}
            <span class="name">{o.label}</span>
            {#if o.hint}<span class="hint faint small">{o.hint}</span>{/if}
          </li>
        {/each}
      </ul>
    {/if}
  </div>

  <p id={statusId} class="status small" aria-live="polite">
    {#if !path}
      <span class="muted">At the top of {spaceLabel(space)}.</span>
    {:else if known}
      <span class="muted">{spaceLabel(space)} › {placeName(space, path)} · {known.documents} {known.documents === 1 ? 'page' : 'pages'} you can see</span>
    {:else if loaded}
      <span class="new-note">New folder: it will be made when this is saved.</span>
      {#if meant}
        Did you mean <button type="button" class="link-btn" onclick={() => (value = meant!)}>{placeName(space, meant)}</button>
        <span class="faint">({meant})</span>?
      {/if}
    {/if}
  </p>
</div>

<style>
  .picker { display: flex; flex-direction: column; gap: var(--space-1); }
  .row { display: flex; gap: var(--space-1); }
  .row .input { flex: 1; min-width: 0; }
  .toggle { flex: none; padding-inline: var(--space-2); }
  .toggle :global(svg.lucide) { width: 1rem; height: 1rem; }
  /* Floating over what follows, as a list of choices does. In the flow it
     closed on blur -- the first half of a click on Move or Create -- and the
     button moved up out from under the pointer before the click landed. */
  .combo { position: relative; }
  ul {
    position: absolute;
    z-index: 5;
    top: calc(100% + 4px);
    left: 0;
    right: 0;
    box-shadow: var(--shadow-lg);
    max-height: 13rem;
    overflow-y: auto;
    margin: 0;
    padding: var(--space-1);
    list-style: none;
    border: 1px solid transparent;
    border-radius: var(--radius-lg);
    background: var(--bg-raised);
  }
  li {
    display: flex; align-items: center; gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    border-radius: var(--radius);
    cursor: pointer;
  }
  li.active { background: var(--bg-hover); }
  li :global(svg.lucide) { color: var(--text-muted); flex: none; width: 1rem; height: 1rem; }
  li.new .name { color: var(--accent); }
  .name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .hint { margin-left: auto; font-family: var(--font-mono); font-weight: 450; font-synthesis: none; font-variant-ligatures: none; white-space: nowrap; }
  .status { margin: 0; overflow-wrap: anywhere; }
  .new-note { color: var(--warn); font-weight: 500; }
  .link-btn {
    border: 0; padding: 0; background: none; font: inherit; cursor: pointer;
    color: var(--accent); text-decoration: underline; text-underline-offset: 2px;
  }
</style>
