<script lang="ts">
  import type { Heading } from '$lib/markdown';

  /** The page's outline, at the window's right edge from 1100px wide: each
   *  heading a short line, 16px for the top level and 10px below it, the
   *  current one in ink. The lines are a pointer's preview and hidden from
   *  screen readers; hovering or focusing them opens the headings as links,
   *  which are what keyboards and screen readers use. Narrower, the page's
   *  … menu has them under "On this page" instead. */
  let { headings }: { headings: Heading[] } = $props();

  let active = $state<string | null>(null);
  const shallowest = $derived(headings.length ? Math.min(...headings.map((h) => h.level)) : 1);

  // Worked out from where the headings are, on every scroll, rather than
  // from an IntersectionObserver: that only reports headings crossing a line,
  // so a jump (End, a link, find in page) that carries several past it at once
  // left the outline on a section the reader was no longer in. The current
  // section is the last one whose heading is above the upper third of the
  // window; at the very bottom it is the last, whose heading may never get
  // that high.
  $effect(() => {
    const targets = headings
      .map((h) => document.getElementById(h.id))
      .filter((el): el is HTMLElement => el !== null);
    if (targets.length === 0) return;
    let frame = 0;
    const update = () => {
      frame = 0;
      const doc = document.documentElement;
      if (window.scrollY > 0 && window.scrollY + window.innerHeight >= doc.scrollHeight - 2) {
        active = targets[targets.length - 1].id;
        return;
      }
      const line = window.innerHeight * 0.3;
      let current: string | null = null;
      for (const el of targets) {
        if (el.getBoundingClientRect().top <= line) current = el.id;
        else break;
      }
      active = current;
    };
    const schedule = () => {
      if (!frame) frame = requestAnimationFrame(update);
    };
    update();
    window.addEventListener('scroll', schedule, { passive: true });
    window.addEventListener('resize', schedule);
    return () => {
      if (frame) cancelAnimationFrame(frame);
      window.removeEventListener('scroll', schedule);
      window.removeEventListener('resize', schedule);
    };
  });
</script>

{#if headings.length >= 2}
  <nav class="outline" aria-label="On this page">
    <ol class="rungs" aria-hidden="true">
      {#each headings as h (h.id)}
        <li><span class:sub={h.level > shallowest} class:current={active === h.id}></span></li>
      {/each}
    </ol>
    <div class="pop">
      {#each headings as h (h.id)}
        <a
          href="#{h.id}"
          title={h.text}
          style:padding-left="{8 + (h.level - shallowest) * 12}px"
          aria-current={active === h.id ? 'location' : undefined}>{h.text}</a
        >
      {/each}
    </div>
  </nav>
{/if}

<style>
  .outline { display: none; }
  @media (min-width: 1100px) {
    .outline {
      display: block;
      position: fixed;
      /* At the page's right edge, which is the window's until the chat is
         docked beside the page (--chat-w, from the shell). */
      right: calc(var(--chat-w, 0px) + 14px);
      top: calc(var(--topbar-h) + 88px);
      z-index: 4;
      transition: right var(--dur-3) var(--ease-out);
    }
  }
  .rungs {
    list-style: none;
    margin: 0;
    padding: 6px 4px;
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 9px;
  }
  .rungs li { display: block; }
  .rungs span { display: block; width: 16px; height: 2px; border-radius: 1px; background: var(--border-strong); }
  .rungs span.sub { width: 10px; }
  .rungs span.current { background: var(--text); }

  /* Over the lines, from where they start: a floating surface like the
     menus. Shown while the pointer is on the outline or focus is in it. */
  .pop {
    position: absolute;
    top: -6px;
    right: 0;
    width: 15rem;
    max-height: calc(100dvh - var(--topbar-h) - 100px);
    overflow-y: auto;
    padding: 6px;
    border: 1px solid transparent;
    border-radius: var(--radius-lg);
    background: var(--bg-raised);
    box-shadow: var(--shadow-lg);
    opacity: 0;
    translate: 0 4px;
    pointer-events: none;
    transition: opacity 0.16s cubic-bezier(0.2, 0, 0, 1), translate 0.16s cubic-bezier(0.2, 0, 0, 1);
  }
  .outline:is(:hover, :focus-within) .pop { opacity: 1; translate: 0 0; pointer-events: auto; }
  @media (prefers-reduced-motion: reduce) { .pop { transition: none; } }
  .pop a {
    display: block;
    min-height: 28px;
    padding: 4px 8px;
    border-radius: var(--radius);
    color: var(--text-muted);
    font-size: var(--step-0);
    line-height: 20px;
    text-decoration: none;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .pop a:hover { background: var(--bg-hover); color: var(--text); }
  .pop a[aria-current] { color: var(--text); font-weight: 500; }
  .pop a:focus-visible { outline: 2px solid var(--focus); outline-offset: -2px; background: var(--bg-hover); color: var(--text); }
</style>
