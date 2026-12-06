import type { Snippet } from 'svelte';

/** What the top bar shows for the page on screen: where it is (crumbs, on
 *  the left) and what can be done to it (actions, on the right). There is
 *  one bar, the layout's; a page fills it with usePagebar while it is
 *  mounted, and it is empty again when the page goes. */
class Pagebar {
  crumbs = $state<Snippet | undefined>();
  actions = $state<Snippet | undefined>();
}

export const pagebar = new Pagebar();

/** Fills the top bar for as long as the calling component is mounted. Call
 *  it while the component initialises, with the snippets it should render;
 *  they keep reading the component's state, so the bar follows it. */
export function usePagebar(parts: { crumbs?: Snippet; actions?: Snippet }): void {
  $effect(() => {
    const { crumbs, actions } = parts;
    pagebar.crumbs = crumbs;
    pagebar.actions = actions;
    return () => {
      // Only what this page put there: the next page may already have set
      // its own by the time this one is torn down.
      if (pagebar.crumbs === crumbs) pagebar.crumbs = undefined;
      if (pagebar.actions === actions) pagebar.actions = undefined;
    };
  });
}
