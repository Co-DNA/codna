<script lang="ts" module>
  /** Who something is shared with: the built-in Everyone, a group, or a
   *  person by email. `ref` is what the API is sent; `label` what is shown. */
  export interface Recipient {
    kind: 'everyone' | 'group' | 'person' | 'agent';
    ref: string;
    label: string;
    /** An agent's: how many people may ask it (docs/adr/0051). */
    askers?: number;
  }
</script>

<script lang="ts">
  import Users from '@lucide/svelte/icons/users';
  import Globe from '@lucide/svelte/icons/globe';
  import AtSign from '@lucide/svelte/icons/at-sign';
  import Bot from '@lucide/svelte/icons/bot';
  import { api } from '$lib/api';
  import type { Agent, Group, Person } from '$lib/types';

  /** Choosing whom to share with, as an ARIA 1.2 combobox: type a name or an
   *  email, arrow through the matches, Enter to choose. People are offered by
   *  name -- the people this person can already learn about (GET
   *  /api/me/people) -- and groups by name with how many are in them; nobody
   *  needs to know that the API calls one "group:ops". A typed email is
   *  offered as itself, for someone not in either list.
   *
   *  Nothing opens or is picked until the person types or presses Down:
   *  Everyone, offered first and highlighted as the field took focus, was one
   *  Enter away from sharing a page with the whole organization. */
  let {
    recipient = $bindable<Recipient | null>(null),
    label = 'Share with',
    placeholder = 'A name, a group, or an email',
  }: { recipient?: Recipient | null; label?: string; placeholder?: string } = $props();

  const id = $props.id();
  const listId = `recipients-${id}`;
  let input = $state<HTMLInputElement>();
  let list = $state<HTMLUListElement>();
  let text = $state('');
  let open = $state(false);
  /** The highlighted option; none until the person moves or types. */
  let active = $state(-1);
  let groups = $state<Group[]>([]);
  let people = $state<Person[]>([]);
  let agents = $state<Agent[]>([]);

  $effect(() => {
    api.groups().then((r) => (groups = r.groups)).catch(() => (groups = []));
    // An older server has no such list; names then match groups only.
    api.people().then((r) => (people = r.people)).catch(() => (people = []));
    // Only the agents this person answers for: nobody else may share with one.
    api.myAgents().then((r) => (agents = r.agents)).catch(() => (agents = []));
  });

  /** The choice as this field last made it or showed it, by value: the
   *  parent's copy of what is set here comes back as a proxy. */
  const keyOf = (r: Recipient | null) => (r ? `${r.kind}\n${r.ref}\n${r.label}` : '');
  let synced = '';

  // Keeps the box in step when the parent sets or clears the choice, and only
  // then: what this field chose, or the person typed, is in the box already.
  // It never reads the text, so a key pressed is never written over; it did,
  // and once the text looked like an email each key after it was undone.
  $effect(() => {
    const key = keyOf(recipient);
    if (key === synced) return;
    synced = key;
    text = recipient?.label ?? '';
  });

  const looksLikeEmail = (s: string) => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(s.trim());

  const options = $derived.by((): (Recipient & { hint: string })[] => {
    const q = text.trim().toLowerCase();
    const out: (Recipient & { hint: string })[] = [];
    for (const p of people) {
      if (q && !p.name.toLowerCase().includes(q) && !p.email.toLowerCase().includes(q)) continue;
      out.push({ kind: 'person', ref: p.email, label: p.name || p.email, hint: p.name ? p.email : 'a person' });
      if (out.length >= 8) break;
    }
    for (const a of agents) {
      if (q && !a.name.toLowerCase().includes(q) && !a.slug.includes(q)) continue;
      out.push({ kind: 'agent', ref: `agent:${a.slug}`, label: a.name, hint: 'an agent account you answer for', askers: a.askers_count });
    }
    const everyone = groups.find((g) => g.kind === 'everyone');
    for (const g of groups) {
      if (g === everyone) continue;
      if (q && !g.name.toLowerCase().includes(q) && !g.slug.includes(q)) continue;
      out.push({
        kind: 'group', ref: `group:${g.slug}`, label: g.name,
        hint: `${g.member_count} ${g.member_count === 1 ? 'person' : 'people'}`,
      });
    }
    // Last: the widest choice is the one least likely to be meant.
    if (!q || 'everyone'.includes(q)) {
      out.push({ kind: 'everyone', ref: 'everyone', label: 'Everyone', hint: 'everyone here, now and later' });
    }
    if (looksLikeEmail(q) && !out.some((o) => o.kind === 'person' && o.ref.toLowerCase() === q)) {
      out.unshift({ kind: 'person', ref: text.trim(), label: text.trim(), hint: 'a person' });
    }
    return out;
  });

  /** What to say when typing found nothing to offer. */
  const nothing = $derived(
    open && text.trim() && options.length === 0
      ? `Nobody you work with is called “${text.trim()}”, and no group. To share with someone else, type their email.`
      : '',
  );

  function choose(o: Recipient) {
    const chosen: Recipient = { kind: o.kind, ref: o.ref, label: o.label };
    recipient = chosen;
    synced = keyOf(chosen);
    text = o.label;
    open = false;
    active = -1;
  }

  function oninput() {
    open = true;
    // A typed name highlights its first match; Enter takes it.
    active = text.trim() ? 0 : -1;
    // Typing over a choice undoes it, until something is chosen again.
    const typed: Recipient | null = looksLikeEmail(text) ? { kind: 'person', ref: text.trim(), label: text.trim() } : null;
    recipient = typed;
    synced = keyOf(typed);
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

  export function focus() {
    input?.focus();
  }

  // The list is a popover in the top layer, placed under the field (above
  // it when there is clearly more room there), so the share popover around
  // it can scroll in a short window without cutting it off.
  function place() {
    if (!list || !input) return;
    const r = input.getBoundingClientRect();
    const below = window.innerHeight - r.bottom - 12;
    const above = r.top - 12;
    const up = below < 160 && above > below;
    const s = list.style;
    s.left = `${r.left}px`;
    s.width = `${r.width}px`;
    s.top = up ? 'auto' : `${r.bottom + 4}px`;
    s.bottom = up ? `${window.innerHeight - r.top + 4}px` : 'auto';
    s.maxHeight = `${Math.max(96, Math.min(256, up ? above : below))}px`;
  }

  $effect(() => {
    if (!list) return;
    if (!list.matches(':popover-open')) list.showPopover();
    place();
    window.addEventListener('resize', place);
    window.addEventListener('scroll', place, { capture: true, passive: true });
    return () => {
      window.removeEventListener('resize', place);
      window.removeEventListener('scroll', place, { capture: true });
    };
  });
</script>

<div class="combo">
  <input
    bind:this={input}
    bind:value={text}
    class="input"
    role="combobox"
    aria-label={label}
    aria-autocomplete="list"
    aria-expanded={open && options.length > 0}
    aria-controls={listId}
    aria-activedescendant={open && options[active] ? `${listId}-${active}` : undefined}
    {placeholder}
    autocomplete="off"
    {oninput}
    {onkeydown}
    onblur={() => (open = false)}
  />
  {#if open && options.length > 0}
    <ul bind:this={list} id={listId} role="listbox" aria-label="People, groups and agent accounts" popover="manual">
      {#each options as o, i (o.ref)}
        <!-- Pressed with the pointer before the input blurs, so the choice
             lands; the list closes on blur otherwise. -->
        <li
          id="{listId}-{i}"
          role="option"
          aria-selected={i === active}
          class:active={i === active}
          onmousedown={(e) => { e.preventDefault(); choose(o); }}
          onmouseenter={() => (active = i)}
        >
          {#if o.kind === 'everyone'}<Globe />{:else if o.kind === 'group'}<Users />{:else if o.kind === 'agent'}<Bot />{:else}<AtSign />{/if}
          <span class="text" title={o.hint ? `${o.label} · ${o.hint}` : o.label}>
            <span class="name">{o.label}</span>
            <span class="hint faint small">{o.hint}</span>
          </span>
        </li>
      {/each}
    </ul>
  {:else if nothing}
    <p class="nothing small muted">{nothing}</p>
  {/if}
  <!-- Said aloud as the list changes: a sighted person sees it. -->
  <span class="sr-only" aria-live="polite">
    {#if open && text.trim()}{options.length ? `${options.length} suggestion${options.length === 1 ? '' : 's'}` : nothing}{/if}
  </span>
</div>

<style>
  .combo { position: relative; flex: 1 1 14rem; min-width: 0; }
  ul {
    position: fixed;
    inset: auto;
    max-height: 16rem;
    overflow-y: auto;
    overflow-x: hidden;
    margin: 0;
    color: var(--text);
    padding: var(--space-1);
    list-style: none;
    border: 1px solid transparent;
    border-radius: var(--radius-lg);
    background: var(--bg-raised);
    box-shadow: var(--shadow-lg);
  }
  li {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
    border-radius: var(--radius);
    cursor: pointer;
  }
  li.active { background: var(--bg-hover); }
  li :global(svg.lucide) { color: var(--text-muted); flex: none; }
  /* The name over what it is (an address, a count), each on one line and
     cut short rather than wrapped or run past the list's edge. */
  .text { display: flex; flex-direction: column; min-width: 0; }
  .name, .hint { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .name { font-weight: 500; }
  .nothing { margin: var(--space-2) 0 0; }
</style>
