<script lang="ts">
  import '../app.css';
  import { onMount, untrack } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import { afterNavigate, goto, onNavigate } from '$app/navigation';
  import { page } from '$app/state';
  import House from '@lucide/svelte/icons/house';
  import Inbox from '@lucide/svelte/icons/inbox';
  import MessageCircle from '@lucide/svelte/icons/message-circle';
  import FilePlus from '@lucide/svelte/icons/file-plus';
  import Upload from '@lucide/svelte/icons/upload';
  import Mic from '@lucide/svelte/icons/mic';
  import Video from '@lucide/svelte/icons/video';
  import PackageOpen from '@lucide/svelte/icons/package-open';
  import Workflow from '@lucide/svelte/icons/workflow';
  import Waypoints from '@lucide/svelte/icons/waypoints';
  import Cable from '@lucide/svelte/icons/cable';
  import Sparkles from '@lucide/svelte/icons/sparkles';
  import Users from '@lucide/svelte/icons/users';
  import Settings from '@lucide/svelte/icons/settings';
  import Keyboard from '@lucide/svelte/icons/keyboard';
  import MonitorDown from '@lucide/svelte/icons/monitor-down';
  import Bot from '@lucide/svelte/icons/bot';
  import BotMessageSquare from '@lucide/svelte/icons/bot-message-square';
  import LogOut from '@lucide/svelte/icons/log-out';
  import Search from '@lucide/svelte/icons/search';
  import Plus from '@lucide/svelte/icons/plus';
  import ChevronsUpDown from '@lucide/svelte/icons/chevrons-up-down';
  import Menu from '@lucide/svelte/icons/menu';
  import PanelLeft from '@lucide/svelte/icons/panel-left';
  import X from '@lucide/svelte/icons/x';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import ChevronsDownUp from '@lucide/svelte/icons/chevrons-down-up';
  import SquarePen from '@lucide/svelte/icons/square-pen';
  import BookOpen from '@lucide/svelte/icons/book-open';
  import Archive from '@lucide/svelte/icons/archive';
  import FileOutput from '@lucide/svelte/icons/file-output';
  import Trash2 from '@lucide/svelte/icons/trash-2';
  import ChatActivity from '$lib/ChatActivity.svelte';
  import { api } from '$lib/api';
  import { arriving } from '$lib/arriving.svelte';
  import { normalizePath, parseAddress } from '$lib/address';
  import { session } from '$lib/session.svelte';
  import { instance } from '$lib/instance.svelte';
  import { invites } from '$lib/invites.svelte';
  import { startMeeting } from '$lib/meetings';
  import MeetingInvites from '$lib/MeetingInvites.svelte';
  import ScheduleMeetingDialog from '$lib/ScheduleMeetingDialog.svelte';
  import CalendarPlus from '@lucide/svelte/icons/calendar-plus';
  import ViewAsBanner from '$lib/ViewAsBanner.svelte';
  import ListenBar from '$lib/ListenBar.svelte';
  import { viewAs } from '$lib/viewAs.svelte';
  import { inbox } from '$lib/inbox.svelte';
  import { live } from '$lib/live';
  import { keyLabel, shortcuts } from '$lib/shortcuts.svelte';
  import { tree } from '$lib/tree.svelte';
  import { groupId, treeKeys } from '$lib/tree-keys';
  import { palette } from '$lib/palette-store.svelte';
  import { pagebar } from '$lib/pagebar.svelte';
  import { recent } from '$lib/recent.svelte';
  import FolderTree from '$lib/FolderTree.svelte';
  import MenuButton, { type MenuItem } from '$lib/Menu.svelte';
  import Palette from '$lib/Palette.svelte';
  import { pageTitle } from '$lib/title';
  import { signInPath } from '$lib/returnTo';
  import { SPACE_INFO, SPACE_ORDER } from '$lib/spaces';
  import { checkMono } from '$lib/mono';
  import { chat } from '$lib/chat.svelte';
  import ChatPanel from '$lib/ChatPanel.svelte';
  import ShortcutsDialog from '$lib/ShortcutsDialog.svelte';
  import SidebarEdge from '$lib/SidebarEdge.svelte';
  import ChatEdge from '$lib/ChatEdge.svelte';
  import Mark from '$lib/Mark.svelte';
  import Toasts from '$lib/Toasts.svelte';
  import ConfirmDialog from '$lib/ConfirmDialog.svelte';
  import type { Space } from '$lib/types';

  let { children } = $props();

  // Dank Mono where it is installed (lib/mono.ts); once, after first paint.
  onMount(() => void checkMono());

  let loadError = $state<string | null>(null);
  const org = $derived(session.org);
  const isLogin = $derived(page.url.pathname === '/login');

  // Three regimes: wide (sidebar, content, and room for a page's own right
  // rail), medium (sidebar and content), narrow (a top bar; the sidebar is a
  // drawer). The sidebar is one snippet rendered in whichever container the
  // width calls for.
  const narrow = new MediaQuery('(max-width: 799.98px)');
  // The chat beside the page (docs/adr/0050): a column of its own in every
  // window but a phone's, so it never covers what is being read. Where the
  // window cannot hold sidebar, page and chat, the sidebar steps aside while
  // the chat is open. Only under 720px is the chat a sheet over the page. Not
  // on the Chat page itself, which is the same conversation, and not while
  // viewing as an agent, which is read only.
  const roomForChat = new MediaQuery('(min-width: 720px)');
  const roomForThree = new MediaQuery('(min-width: 1076px)');
  const onChatPage = $derived(page.route.id === '/chat');
  const chatAvailable = $derived(Boolean(session.user) && !viewAs.agent && !onChatPage);
  const chatShown = $derived(chatAvailable && chat.open);
  const chatDocked = $derived(chatShown && roomForChat.current);
  /** The docked chat's column, which its edge measures and resizes. */
  let chatColumn = $state<HTMLElement>();

  // Hiding the sidebar is the person's choice, kept for next time (⌘\ or the
  // button in the bar). Brought back by hand while the chat has pushed it
  // aside, it stays until the chat closes.
  const HIDDEN_KEY = 'codna:sidebar-hidden';
  function readHidden(): boolean {
    try { return localStorage.getItem(HIDDEN_KEY) === '1'; } catch { return false; }
  }
  let sidebarHidden = $state(readHidden());
  let sidebarKept = $state(false);
  const sidebarCrowded = $derived(chatDocked && !roomForThree.current && !sidebarKept);
  const sidebarAway = $derived(!narrow.current && (sidebarHidden || sidebarCrowded));
  let sideToggle = $state<HTMLButtonElement>();
  function toggleSidebar() {
    if (narrow.current) return;
    const inside = document.getElementById('sidebar')?.contains(document.activeElement) ?? false;
    if (sidebarAway) {
      sidebarKept = sidebarCrowded;
      sidebarHidden = false;
    } else {
      sidebarKept = false;
      sidebarHidden = true;
      if (inside) sideToggle?.focus({ preventScroll: true });
    }
    try { localStorage.setItem(HIDDEN_KEY, sidebarHidden ? '1' : '0'); } catch { /* private window */ }
  }
  $effect(() => {
    if (!chatDocked) sidebarKept = false;
  });
  let drawer = $state<HTMLDialogElement>();
  let drawerOpen = $state(false);

  $effect(() => {
    if (session.user === null && !session.loading && !isLogin) {
      // Someone who opened a link signed out comes back to it once signed in;
      // someone who just signed out starts again from Home.
      goto(session.left ? '/login' : signInPath(page.url), { replaceState: true });
    }
  });

  // Load the session once, on boot.
  $effect(() => {
    session.load().catch((err) => {
      loadError = err instanceof Error ? err.message : String(err);
    });
  });

  // Whether meetings are held here, for the New menu: asked once someone is
  // signed in, and shared with the pages that ask too.
  $effect(() => {
    if (session.user) void instance.load();
  });

  // Recently viewed documents are kept per person.
  $effect(() => {
    recent.useOwner(session.user?.id ?? null);
  });

  // The badge on boot. After that the badge and the tree look again whenever
  // something changes for this person -- a share, news, a link proposed, by
  // anyone or any agent -- and whenever the tab comes back into view; the
  // open page does the same for its own lists (lib/live.ts). Signing out
  // stops it.
  // The agent accounts this person answers for, for the account menu's entry.
  let answering = $state(0);
  $effect(() => {
    if (!session.user) return;
    api.myAgents().then((r) => (answering = r.agents.length)).catch(() => (answering = 0));
  });
  // Whether this CoDNA asks models at all (docs/adr/0026): Agents sits beside
  // Automations once it does. Where it does not, Automations points there.
  let asking = $state(false);
  $effect(() => {
    if (!session.user) return;
    api.models().then((r) => (asking = r.models.on)).catch(() => (asking = false));
  });

  $effect(() => {
    if (!session.user) return;
    inbox.refresh();
    // Invitations to meetings ride on the same signals: one arriving is
    // news, and a meeting ending answers its invitations.
    void invites.refresh();
    const unsubscribe = live.subscribe(() => {
      void inbox.refresh();
      void invites.refresh();
      tree.refresh();
    });
    const stop = live.start();
    return () => {
      unsubscribe();
      stop();
      invites.clear();
    };
  });

  // Navigating from inside the drawer closes it; widening the window unmounts
  // it, and the flag has to follow.
  $effect(() => {
    void page.url.href;
    if (drawer?.open) drawer.close();
  });
  $effect(() => {
    if (!narrow.current) drawerOpen = false;
  });

  function openDrawer() {
    // showModal() gives the top layer, makes the rest of the page inert
    // (which is the focus trap), closes on Escape, and returns focus to the
    // menu button on close. Nothing to write for any of that.
    drawer?.showModal();
    drawerOpen = true;
  }
  const closeDrawer = () => drawer?.close();

  // One way to find something: the palette, which opens a document or hands
  // the query to the full search page. "/" and ⌘K both open it.
  $effect(() => {
    const offs = [
      shortcuts.register('/', 'Search', () => palette.show()),
      shortcuts.register('mod+k', 'Quick open', () => palette.toggle()),
      shortcuts.register('?', 'Show keyboard shortcuts', () => (shortcuts.sheetOpen = true)),
      shortcuts.register('mod+\\', 'Show or hide the sidebar', toggleSidebar),
      shortcuts.register('mod+j', 'Open or close the chat', () => {
        if (page.route.id === '/chat') chat.focusTick++;
        else if (!viewAs.agent) chat.toggle();
      }),
      shortcuts.register('mod+.', 'Activity: every conversation and where it stands', () => {
        if (!viewAs.agent) chat.activityOpen = !chat.activityOpen;
      }),
      shortcuts.register('F6', 'Move between the sidebar, the page and the chat', cycleZone),
      // Two keys in turn, G then where: the sections a person moves between.
      shortcuts.register('g h', 'Home', () => goto('/'), 'Go to'),
      shortcuts.register('g i', 'Inbox', () => goto('/inbox'), 'Go to'),
      shortcuts.register('g w', 'Wiki', () => goto('/browse?space=wiki'), 'Go to'),
      shortcuts.register('g a', 'Automations', () => goto('/automations'), 'Go to'),
      shortcuts.register('g c', 'Chat', () => { if (!viewAs.agent) goto('/chat'); }, 'Go to'),
    ];
    return () => offs.forEach((off) => off());
  });

  // F6 moves between the window's zones, as it does in a desktop app: the
  // sidebar, the page, the chat. Each takes focus where a person would act
  // in it, and shows for a moment which one it is.
  function cycleZone() {
    const zones = [
      document.getElementById('sidebar'),
      document.getElementById('main'),
      document.querySelector<HTMLElement>('.chat-side'),
    ].filter((z): z is HTMLElement => z !== null);
    if (zones.length === 0) return;
    const at = zones.findIndex((z) => z.contains(document.activeElement));
    const next = at < 0 ? (zones.find((z) => z.id === 'main') ?? zones[0]) : zones[(at + 1) % zones.length];
    const target =
      next.id === 'sidebar' ? (next.querySelector<HTMLElement>('[aria-current="page"]') ?? next.querySelector<HTMLElement>('.find'))
      : next.id === 'main' ? null
      : next.querySelector<HTMLElement>('textarea, input, button');
    (target ?? next).focus({ preventScroll: true });
    next.classList.remove('zone-on');
    void next.offsetWidth;
    next.classList.add('zone-on');
    setTimeout(() => next.classList.remove('zone-on'), 750);
  }

  // One move per navigation: the page crosses over while the bar, the
  // sidebar and the chat stay still (app.css names the parts). Not for a
  // change within a page (its query or its hash), not where less motion is
  // asked for, and never in the way: a key pressed while it runs ends it.
  let moving: { skipTransition: () => void } | null = null;
  // A page opened from a list's row: the click is remembered (the row says
  // the page's title, which the page then shows before it has loaded), and
  // where there is a move, the row's title is the part that grows into the
  // page's. Before any handler of the row's own, so nothing has moved yet.
  $effect(() => {
    const note = (e: MouseEvent) => arriving.note(e);
    document.addEventListener('click', note, true);
    return () => document.removeEventListener('click', note, true);
  });
  // A button clicked with the pointer takes focus, as Chrome and Firefox
  // have it and Safari does not. Escape then closes what it opened, and
  // closing gives focus back to it, in Safari too. Safari also moves focus,
  // on the press, to whatever focusable thing holds the button (the page's
  // main), which closes a card that closes when focus leaves it before its
  // button is clicked. So the press moves no focus, and the click gives it,
  // before the button's own handler. Never where the press was told to keep
  // focus where it is (the editor's toolbar, a picker's options, by
  // preventing its default before this runs).
  $effect(() => {
    let kept: Element | null = null;
    const press = (e: MouseEvent) => {
      if (e.button !== 0) return;
      const button = (e.target as Element | null)?.closest?.('button:not(:disabled)');
      if (!button) return;
      if (e.defaultPrevented) {
        kept = button;
        return;
      }
      kept = null;
      e.preventDefault();
    };
    const click = (e: MouseEvent) => {
      // A click made by a key (detail 0) is on a button that has focus.
      if (e.detail === 0 || e.button !== 0) return;
      const button = (e.target as Element | null)?.closest?.('button:not(:disabled)');
      if (!(button instanceof HTMLButtonElement) || document.activeElement === button || kept === button) return;
      button.focus({ preventScroll: true });
    };
    document.addEventListener('mousedown', press);
    document.addEventListener('click', click, true);
    return () => {
      document.removeEventListener('mousedown', press);
      document.removeEventListener('click', click, true);
    };
  });
  onNavigate((navigation) => {
    const from = navigation.from?.url;
    const to = navigation.to?.url;
    // The navigation that click started, a link followed from a list; any
    // other forgets the click.
    const opened = arriving.to(navigation.type === 'link' ? to?.pathname : undefined);
    if (!from || !to || from.pathname === to.pathname) return;
    if (typeof document.startViewTransition !== 'function') return;
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const fromPage = from.pathname.startsWith('/d/');
    const toPage = to.pathname.startsWith('/d/');
    const back = navigation.type === 'popstate' || (fromPage && !toPage);
    const root = document.documentElement;
    root.dataset.nav = back ? 'back' : toPage && !fromPage ? 'forward' : 'swap';
    // The row's title and the page's are named as one part for this move
    // only (app.css), so no other move leaves a title behind. Not from a
    // page that lists pages itself: its own title would be a second one.
    const title = opened && !fromPage && arriving.el?.isConnected ? arriving.el : null;
    if (title) {
      title.style.viewTransitionName = 'title';
      root.dataset.navTitle = '';
    }
    return new Promise<void>((resolve) => {
      const transition = document.startViewTransition(async () => {
        resolve();
        await navigation.complete;
      });
      moving = transition;
      // A transition that is skipped rejects `ready`: that is not an error.
      transition.ready.catch(() => {});
      transition.finished.catch(() => {}).finally(() => {
        if (moving === transition) moving = null;
        if (title) {
          title.style.viewTransitionName = '';
          delete root.dataset.navTitle;
        }
      });
    });
  });
  function onKey(e: KeyboardEvent) {
    if (moving && e.key !== 'Shift' && e.key !== 'Control' && e.key !== 'Alt' && e.key !== 'Meta') moving.skipTransition();
    shortcuts.handle(e);
  }

  // The sidebar and the chat take and give their room over a moment, so the
  // page slides to its new width instead of jumping. Only then: a window
  // being resized, or the sidebar's edge being dragged, follows the hand.
  // Marked before the DOM changes ($effect.pre), so the transition is in
  // place in the same style change that moves the columns; marked after,
  // the columns had already jumped.
  let shifting = $state(false);
  let shiftTimer: ReturnType<typeof setTimeout> | undefined;
  let shiftSeen = false;
  $effect.pre(() => {
    void chatDocked;
    void sidebarAway;
    if (!shiftSeen) {
      shiftSeen = true;
      return;
    }
    shifting = true;
    clearTimeout(shiftTimer);
    shiftTimer = setTimeout(() => (shifting = false), 300);
  });

  // After a navigation SvelteKit leaves focus on the body, above the
  // sidebar. It goes to the page instead, so the next Tab is in what was just
  // opened; going back lands on the link that was followed, where the list
  // is already there to hold it. A field a page focuses itself keeps focus.
  afterNavigate(({ from, type }) => {
    if (!from || type === 'enter') return;
    requestAnimationFrame(() => {
      const active = document.activeElement;
      if (active && active !== document.body) return;
      const main = document.getElementById('main');
      if (!main) return;
      if (type === 'popstate') {
        const came = from.url.pathname + from.url.search;
        const link = [...main.querySelectorAll<HTMLAnchorElement>('a[href]')].find((a) => a.getAttribute('href') === came);
        if (link) {
          link.focus({ preventScroll: true });
          return;
        }
      }
      main.focus({ preventScroll: true });
    });
  });

  // The tree opens to wherever the reader is: the document being read, or
  // the folder whose page is open.
  const currentAddress = $derived(page.route.id === '/d/[...address]' ? (page.params.address ?? '') : '');
  const currentFolder = $derived.by((): { space: Space; path: string } | undefined => {
    if (page.url.pathname !== '/browse') return undefined;
    const space = page.url.searchParams.get('space');
    if (space !== 'wiki' && space !== 'raw' && space !== 'output') return undefined;
    return { space, path: normalizePath(page.url.searchParams.get('path') ?? '') };
  });
  const currentFolderKey = $derived(currentFolder ? `${currentFolder.space}:${currentFolder.path}` : '');
  $effect(() => {
    // Untracked: revealing reads and writes the store, and this effect should
    // follow only where the reader is, not the tree's own state.
    const address = currentAddress;
    const folder = currentFolder;
    untrack(() => {
      if (address) tree.reveal(address);
      else if (folder) tree.revealFolder(folder.space, folder.path);
    });
  });

  // The row for where the reader is, brought into view in the sidebar once
  // the folders above it have loaded; once per place, so scrolling the tree
  // by hand afterwards is never undone. Each copy of the sidebar, the aside
  // and the phone's drawer, keeps its own record.
  const scrolledTo = new WeakMap<Element, string>();
  $effect(() => {
    const target = currentAddress || currentFolderKey;
    void tree.nodes;
    void drawerOpen;
    if (!target) return;
    requestAnimationFrame(() => {
      for (const scroller of document.querySelectorAll<HTMLElement>('.sidebar-scroll')) {
        if (scroller.clientHeight === 0 || scrolledTo.get(scroller) === target) continue;
        const row = scroller.querySelector<HTMLElement>('[aria-current="page"]');
        if (!row) continue;
        scrolledTo.set(scroller, target);
        const box = scroller.getBoundingClientRect();
        const at = row.getBoundingClientRect();
        // Into the middle when out of sight; left alone when already in it.
        if (at.top < box.top || at.bottom > box.bottom) {
          scroller.scrollTop += at.top - box.top - (box.height - at.height) / 2;
        }
      }
    });
  });

  /** Marks the tree's scrolling region once it has scrolled, so a rule can
   *  separate it from the menu above, which it then slides under. */
  /** The top bar's rule: there once the page has scrolled under it. */
  function scrolledBar(el: HTMLElement) {
    const mark = () => el.toggleAttribute('data-scrolled', window.scrollY > 0);
    mark();
    window.addEventListener('scroll', mark, { passive: true });
    return () => window.removeEventListener('scroll', mark);
  }

  function edge(el: HTMLElement) {
    const mark = () => el.toggleAttribute('data-scrolled', el.scrollTop > 0);
    el.addEventListener('scroll', mark, { passive: true });
    mark();
    return () => el.removeEventListener('scroll', mark);
  }

  /** The space being looked at, if any: a folder of it, or a document in it. */
  const currentSpace = $derived.by((): Space | undefined => {
    if (currentFolder) return currentFolder.space;
    return currentAddress ? parseAddress(currentAddress)?.space : undefined;
  });

  // Raw and Output are listed once they hold something this person can see,
  // or while they are being looked at; Wiki always, as the place to start.
  // Their top level is loaded for that even when collapsed, and loaded again
  // when an upload or a move makes the tree forget it.
  $effect(() => {
    if (!session.user) return;
    for (const s of ['raw', 'output'] as const) {
      if (!tree.node(s, '')) untrack(() => void tree.load(s, ''));
    }
  });
  const hasAnything = (s: Space) => {
    const n = tree.node(s, '');
    return Boolean(n && n.folders.length + n.documents.length > 0);
  };
  const spaces = $derived(
    SPACE_ORDER.filter((id) => id === 'wiki' || id === currentSpace || hasAnything(id)).map((id) => ({ id, ...SPACE_INFO[id] })),
  );

  // A space's own page, not one of its folders'.
  const isSpace = (id: string) => currentFolder?.space === id && currentFolder.path === '';
  const isPath = (href: string) =>
    page.url.pathname === href || page.url.pathname.startsWith(href + '/');
  const current = (active: boolean) => (active ? 'page' : undefined);

  // "New document" starts where the person is: in the folder they are
  // browsing, or beside the document they are reading. Raw is never written
  // by hand, so from there it starts in Wiki.
  const newDocumentHref = $derived.by(() => {
    let space: string | undefined;
    let path = '';
    if (page.url.pathname === '/browse') {
      space = page.url.searchParams.get('space') ?? undefined;
      path = page.url.searchParams.get('path') ?? '';
    } else if (currentAddress) {
      const a = parseAddress(currentAddress);
      space = a?.space;
      path = a?.path ?? '';
    }
    if (!space || space === 'raw') return '/new';
    return `/new?${new URLSearchParams({ space, ...(path ? { path } : {}) })}`;
  });

  // Planning a meeting for a time asks for the time first.
  let scheduling = $state(false);

  const newItems: MenuItem[] = $derived([
    { label: 'New document', icon: FilePlus, href: newDocumentHref },
    { label: 'Add source material', icon: Upload, href: '/upload' },
    // Starts at once: the call opens in a new tab, which the browser allows
    // only straight from the click.
    ...(instance.current?.meetings
      ? [
          { label: 'Start a meeting', icon: Video, onselect: () => void startMeeting() },
          { label: 'Schedule a meeting', icon: CalendarPlus, onselect: () => (scheduling = true) },
        ]
      : []),
    { label: 'Record a meeting', icon: Mic, href: '/record' },
    { label: 'Import from another tool', icon: PackageOpen, href: '/import' },
  ]);

  const accountItems: MenuItem[] = $derived([
    // Who is signed in, now that the sidebar's foot no longer says.
    ...(session.user ? [{ kind: 'heading' as const, label: session.user.name || session.user.email, detail: session.user.name ? session.user.email : undefined }, { kind: 'separator' as const }] : []),
    { label: 'Settings', icon: Settings, href: '/settings' },
    { label: 'Connect an AI agent', icon: Bot, href: '/connect' },
    { label: 'Desktop app', icon: MonitorDown, href: '/desktop' },
    { label: 'Groups', icon: Users, href: '/groups' },
    // Only for someone who answers for an agent account: what it knows is
    // theirs to see.
    ...(answering > 0 ? [{ label: 'Agent accounts you answer for', icon: BotMessageSquare, href: '/agent-accounts' }] : []),
    { label: 'Keyboard shortcuts', icon: Keyboard, hint: '?', onselect: () => (shortcuts.sheetOpen = true) },
    { kind: 'separator' },
    { label: 'Sign out', icon: LogOut, onselect: () => session.logout() },
  ]);

  // The workspace row's name: the organisation, or CoDNA where it has none.
  const wsName = $derived(org || 'CoDNA');
  const SPACE_ICON = { wiki: BookOpen, raw: Archive, output: FileOutput } as const;

</script>

<svelte:head><title>{pageTitle()}</title></svelte:head>
<svelte:window onkeydown={onKey} />

{#snippet sidebar()}
  <!-- The workspace row: whose CoDNA this is, opening the account menu, and
       the New menu beside it. Nothing is made while viewing as an agent: the
       view is read only. -->
  <div class="ws">
    {#if session.user}
      <MenuButton items={accountItems} label="Account" triggerClass="ws-btn account" ariaLabel="{wsName}, account menu">
        {#snippet trigger()}
          <Mark />
          <span class="ws-name" title={wsName}>{#if org}{org}{:else}Co<span class="dna">DNA</span>{/if}</span>
          <ChevronsUpDown class="updown" />
        {/snippet}
      </MenuButton>
    {/if}
    {#if !viewAs.agent}
      <MenuButton items={newItems} label="Create" triggerClass="icon-btn new-button" ariaLabel="New">
        {#snippet trigger()}<SquarePen />{/snippet}
      </MenuButton>
    {/if}
  </div>

  <!-- One field for finding and making: it opens the palette, which searches,
       goes to a page and offers what can be made. -->
  <button class="find" type="button" onclick={() => palette.show()} aria-keyshortcuts="Meta+K Control+K /">
    <Search /> <span class="lbl">Search and create</span> <kbd aria-hidden="true">{keyLabel('mod')}K</kbd>
  </button>

  <nav aria-label="Main" class="main-nav">
    <a class="nav-item" href="/" aria-current={current(page.url.pathname === '/')}><House /> <span class="lbl">Home</span></a>
    {#if !viewAs.agent}
      <a class="nav-item" href="/chat" aria-current={current(isPath('/chat'))}><MessageCircle /> <span class="lbl">Chat</span></a>
    {/if}
    <a class="nav-item" href="/inbox" aria-current={current(isPath('/inbox'))}>
      <Inbox /> <span class="lbl">Inbox</span>
      {#if inbox.total > 0}
        <span class="badge" aria-hidden="true">{inbox.total > 99 ? '99+' : inbox.total}</span>
        <span class="sr-only">, {inbox.total} waiting</span>
      {/if}
    </a>
    <div class="nav-label build">Build</div>
    <a class="nav-item" href="/automations" aria-current={current(isPath('/automations'))}><Workflow /> <span class="lbl">Automations</span></a>
    <a class="nav-item" href="/connections" aria-current={current(isPath('/connections'))}><Cable /> <span class="lbl">Connections</span></a>
    {#if asking}
      <a class="nav-item" href="/agents" aria-current={current(isPath('/agents'))}><Sparkles /> <span class="lbl">Agents</span></a>
    {/if}
    <a class="nav-item" href="/graph" aria-current={current(isPath('/graph'))}><Waypoints /> <span class="lbl">Graph</span></a>
  </nav>

  <div class="sidebar-scroll" {@attach edge}>
    <nav aria-label="Spaces">
      <div class="nav-label-row">
        <span class="nav-label">Spaces</span>
        {#if tree.anyFolderOpen}
          <button class="icon-btn collapse-all" type="button" aria-label="Collapse all folders" title="Collapse all folders" onclick={() => tree.collapseAll()}>
            <ChevronsDownUp />
          </button>
        {/if}
      </div>
      <!-- One Tab stop, walked with the arrow keys (lib/tree-keys.ts); a
           space's row is its first level, and FolderTree the rest. A
           space's chevron sits over its icon, as a folder's does. -->
      <ul class="spaces" role="tree" aria-label="Spaces" {@attach treeKeys}>
        {#each spaces as space (space.id)}
          {@const open = tree.isExpanded(space.id)}
          {@const Icon = SPACE_ICON[space.id]}
          <li class="space sp-{space.id}" role="none">
            <div class="space-row" class:here={isSpace(space.id)}>
              <button
                class="chev"
                class:open
                tabindex="-1"
                aria-hidden="true"
                aria-label="{open ? 'Collapse' : 'Expand'} {space.label}"
                onclick={() => tree.toggle(space.id)}
              ><ChevronRight /></button>
              <!-- svelte-ignore a11y_role_has_required_aria_props (see FolderTree) -->
              <a
                class="nav-item"
                role="treeitem"
                tabindex="-1"
                aria-level={1}
                aria-expanded={open}
                aria-owns={open ? groupId(space.id, '') : undefined}
                aria-label={space.label}
                aria-current={current(isSpace(space.id))}
                data-space={space.id}
                data-path=""
                title="{space.label}: {space.hint}"
                href="/browse?space={space.id}"
              >
                <span class="slot"><Icon /></span>
                <span class="lbl">{space.label}</span>
              </a>
              {#if space.id !== 'raw' && !viewAs.agent}
                <a class="add" href="/new?space={space.id}" tabindex="-1" aria-hidden="true" title="New page in {space.label}"><Plus /></a>
              {/if}
            </div>
            <!-- The folder tree lives inside the scrolling region, so the
                 rows above and the foot below stay put however long it gets. -->
            {#if open}
              <FolderTree
                space={space.id}
                current={currentAddress || undefined}
                currentFolder={currentFolder?.space === space.id && currentFolder.path ? currentFolder.path : undefined}
              />
            {/if}
          </li>
        {/each}
      </ul>
    </nav>
  </div>

  <div class="sidebar-foot">
    <a class="nav-item" href="/browse?deleted=1" aria-current={current(page.url.pathname === '/browse' && page.url.searchParams.get('deleted') === '1')}><Trash2 /> <span class="lbl">Trash</span></a>
    <a class="nav-item" href="/settings" aria-current={current(isPath('/settings'))}><Settings /> <span class="lbl">Settings</span></a>
  </div>
{/snippet}

{#if loadError}
  <div class="boot-error">
    <p class="notice notice-error" role="alert">Could not reach CoDNA: {loadError}</p>
  </div>
{:else if session.loading}
  <div class="boot"><span class="faint small">Loading…</span></div>
{:else if isLogin}
  {@render children()}
{:else if !session.user}
  <!-- Signed out on a private route. Render nothing while the effect above
       navigates: rendering the page would fire its data requests as an
       anonymous user, which 401s, logs errors, and flashes an error state on
       the way to the login screen. -->
  <div class="boot"><span class="faint small">Redirecting…</span></div>
{:else}
  <a class="skip-link" href="#main">Skip to content</a>
  <div class="shell" class:chatting={chatDocked} class:no-side={sidebarAway} class:shifting>
    <!-- One bar above every page, 48px: the sidebar's switch, where the page
         is, and what can be done to it on the right, both from the page
         (lib/pagebar.svelte.ts). A rule under it once the page scrolls. -->
    <header class="topbar" {@attach scrolledBar}>
      {#if narrow.current}
        <button
          class="icon-btn"
          aria-label="Menu"
          aria-expanded={drawerOpen}
          aria-controls="drawer"
          onclick={openDrawer}
        ><Menu /></button>
      {:else}
        <button
          class="icon-btn side-toggle"
          bind:this={sideToggle}
          aria-label={sidebarAway ? 'Show the sidebar' : 'Hide the sidebar'}
          aria-expanded={!sidebarAway}
          aria-controls="sidebar"
          aria-keyshortcuts="Meta+\ Control+\"
          title="{sidebarAway ? 'Show' : 'Hide'} the sidebar ({keyLabel('mod')}\)"
          onclick={toggleSidebar}
        ><PanelLeft /></button>
      {/if}
      <div class="bar-crumbs">{@render pagebar.crumbs?.()}</div>
      <div class="bar-actions">
        {@render pagebar.actions?.()}
        {#if chatAvailable}
          <button class="ask-btn" class:on={chat.open} type="button" aria-label="Ask" aria-pressed={chat.open} aria-keyshortcuts="Meta+J Control+J"
            title="Chat about this ({keyLabel('mod')}J)" onclick={() => chat.toggle()}>
            <Sparkles /> <span class="lbl">Ask</span>
          </button>
        {/if}
        {#if narrow.current}
          <button class="icon-btn" aria-label="Search" onclick={() => palette.show()}><Search /></button>
        {/if}
      </div>
    </header>
    {#if narrow.current}
      <dialog
        id="drawer"
        class="drawer"
        bind:this={drawer}
        aria-label="Navigation"
        onclose={() => { if (!drawer?.open) drawerOpen = false; }}
        onclick={(e) => { if (e.target === drawer) closeDrawer(); }}
      >
        <aside>
          <button class="icon-btn drawer-close" aria-label="Close menu" onclick={closeDrawer}><X /></button>
          {@render sidebar()}
        </aside>
      </dialog>
    {:else if !sidebarAway}
      <aside id="sidebar">{@render sidebar()}</aside>
      <SidebarEdge />
    {/if}

    <!-- Their own row above the page, so a page still fills the height below. -->
    <div class="above">
      <ViewAsBanner />
      <MeetingInvites />
    </div>
    <main id="main" tabindex="-1">{@render children()}</main>
    {#if chatShown}
      <div class="chat-side" id="chat-column" class:docked={chatDocked} bind:this={chatColumn}><ChatPanel /></div>
      {#if chatDocked}<ChatEdge column={chatColumn} />{/if}
    {/if}
  </div>
  <ShortcutsDialog />
  <!-- After G, what may follow: the sequence teaches itself. -->
  {#if shortcuts.pending === 'g'}
    <div class="go-hint" role="status">
      <span>Go to</span>
      <span><kbd>H</kbd> Home</span>
      <span><kbd>I</kbd> Inbox</span>
      <span><kbd>W</kbd> Wiki</span>
      <span><kbd>A</kbd> Automations</span>
      {#if !viewAs.agent}<span><kbd>C</kbd> Chat</span>{/if}
    </div>
  {/if}
  <ConfirmDialog />
  <!-- Only while asked for: a field it holds would be one more "Name" on every page. -->
  {#if instance.current?.meetings && scheduling}
    <ScheduleMeetingDialog bind:open={scheduling} />
  {/if}
  <Palette />
  <ChatActivity />
  <ListenBar />
  <Toasts />
{/if}

<style>
  .boot, .boot-error {
    display: grid;
    place-items: center;
    min-height: 100dvh;
    padding: var(--space-6);
  }

  .shell {
    display: grid;
    /* Three columns always, the chat's with no width until it is open, so
       its arrival is a column growing and can be shown as one. Its width
       follows the window unless its edge was dragged (--chat-chosen,
       lib/chatWidth.ts), between 320px and 720px, and never so wide that the
       page beside it is narrower than 480px. */
    --chat-most: min(720px, max(320px, 100vw - var(--sidebar-w) - 480px));
    --chat-open: clamp(320px, var(--chat-chosen, min(28vw, 440px)), var(--chat-most));
    grid-template-columns: var(--sidebar-w) minmax(0, 1fr) var(--chat-w, 0px);
    /* The top bar; a row for what is said above every page -- viewing as an
       agent, meeting invitations -- empty without any; then the page. */
    grid-template-rows: auto auto 1fr;
    min-height: 100dvh;
    --gutter: 96px;
  }
  .shell > aside { grid-row: 1 / -1; }
  /* The sidebar put away, by hand or to make room for the chat: its column
     is empty and has no width. */
  .shell.no-side { --sidebar-w: 0px; }
  /* The chat as a third column: the page narrows, its gutters with it, and
     the bar's actions drop the labels a narrow window drops. */
  .shell.chatting {
    --chat-w: var(--chat-open);
    --gutter: 48px;
  }
  /* While the sidebar or the chat comes or goes (the layout marks it). */
  .shell.shifting { transition: grid-template-columns var(--dur-3) var(--ease-out); }
  .shell.chatting :global(.roomy-only) { display: none; }
  @media (max-width: 1099.98px) {
    .shell.chatting { --gutter: 24px; }
    .shell.chatting :global(.wide-only) { display: none; }
  }
  .chat-side.docked {
    grid-column: 3; grid-row: 1 / -1;
    position: sticky; top: 0; height: 100dvh;
    border-left: 1px solid var(--border);
    /* Its panel keeps its open width while the column grows to it, so its
       words do not rewrap on the way. */
    overflow: hidden;
  }
  .chat-side.docked > :global(*) { width: calc(var(--chat-open) - 1px); }
  /* On a phone, where there is no room for both: over the page, from the right. */
  .chat-side:not(.docked) {
    position: fixed; inset: 0 0 0 auto; z-index: 30;
    width: min(420px, 100vw); height: 100dvh;
    border-left: 1px solid var(--border); box-shadow: var(--shadow-lg);
    animation: chat-in 0.18s ease-out;
  }
  @keyframes chat-in { from { transform: translateX(100%); } }
  @media (prefers-reduced-motion: reduce) { .chat-side:not(.docked) { animation: none; } }
  .ask-btn {
    display: inline-flex; align-items: center; gap: 6px; height: var(--control-h); padding: 0 11px; margin-left: 4px;
    border: 1px solid var(--border-control); border-radius: var(--radius); background: var(--bg-raised); box-shadow: var(--shadow-xs);
    color: var(--text); font: inherit; font-size: var(--step-0); font-weight: 500; cursor: pointer;
    transition: background var(--dur-1), border-color var(--dur-1);
  }
  .ask-btn :global(svg) { width: 16px; height: 16px; color: var(--strand); }
  .ask-btn:hover { background: color-mix(in srgb, var(--text) 5%, var(--bg-raised)); }
  .ask-btn.on { background: var(--strand-bg); border-color: transparent; box-shadow: none; }
  /* On a phone the bar holds an edit's six actions beside it: its controls
     keep the smaller box there, and Ask is its mark alone. */
  @media (max-width: 480px) {
    .topbar { --control-h: 28px; }
    .ask-btn { padding: 0 7px; margin-left: 0; }
    .ask-btn .lbl { display: none; }
  }
  .shell > .topbar { grid-column: 2; grid-row: 1; }
  .shell > main { grid-column: 2; grid-row: 3; }
  .shell > .above {
    grid-column: 2;
    grid-row: 2;
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    padding: var(--space-5) var(--gutter) 0;
  }

  /* The top bar: 48px, sticky, on the page's colour. */
  .topbar {
    position: sticky;
    top: 0;
    z-index: 5;
    display: flex;
    align-items: center;
    gap: var(--space-1);
    height: var(--topbar-h);
    padding: 0 10px 0 12px;
    background: var(--bg);
    box-shadow: 0 1px 0 transparent;
    transition: box-shadow 0.16s;
    /* The bar is as wide as the page's column, which a wide chat beside it
       narrows in a wide window: its labels step down by its own width, as
       they do by the window's. */
    container: topbar / inline-size;
  }
  /* .ample-only: a label shown only while the bar has room for it. */
  @container topbar (max-width: 760px) {
    .topbar :global(.edited), .topbar :global(.roomy-only), .topbar :global(.ample-only) { display: none; }
  }
  @container topbar (max-width: 520px) {
    .topbar :global(.wide-only) { display: none; }
  }
  .topbar:global([data-scrolled]) { box-shadow: 0 1px 0 var(--border); }
  .bar-crumbs { flex: 1; min-width: 0; display: flex; align-items: center; }
  /* The actions may give ground, so that what in them can shrink (an edit's
     note) does, before anything leaves the window; Ask and Search never do. */
  .bar-actions { flex: 0 1 auto; min-width: 0; display: flex; align-items: center; gap: 2px; }
  .bar-actions > .ask-btn, .bar-actions > :global(.icon-btn) { flex: none; }
  .shell > .above:not(:has(> *)) { display: none; }

  /* The sidebar: 248px unless dragged wider or narrower (SidebarEdge), on
     the sunken colour, no border; rows of 30px. */
  aside {
    display: flex;
    flex-direction: column;
    gap: 1px;
    padding: 6px 8px 8px;
    background: var(--bg-sunken);
    position: sticky;
    top: 0;
    height: 100dvh;
  }
  .sidebar-scroll {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    margin-inline: -8px;
    padding-inline: 8px;
    /* Room below the last row for its focus ring, reached by End. */
    padding-bottom: var(--space-1);
    border-top: 1px solid transparent;
    transition: border-color 0.15s;
  }
  /* Scrolled, the tree slides under the rows above it: a rule says where. */
  .sidebar-scroll:global([data-scrolled]) { border-top-color: var(--border); }

  /* The workspace row: as tall as the bar beside it, the account menu's
     button and the New menu's. */
  .ws { display: flex; align-items: center; gap: 2px; height: var(--topbar-h); flex: none; }
  /* Search and create: a field to look at, a button to use. */
  .find {
    flex: none; display: flex; align-items: center; gap: 8px;
    width: 100%; height: var(--control-h); margin-bottom: 8px; padding: 0 6px 0 9px;
    border: 1px solid var(--border-control); border-radius: var(--radius);
    background: var(--bg-raised); box-shadow: var(--shadow-xs);
    color: var(--text-faint); font: inherit; text-align: left; cursor: pointer;
    transition: color var(--dur-1), border-color var(--dur-1);
  }
  .find:hover { color: var(--text); }
  .find > :global(svg.lucide) { width: 16px; height: 16px; flex: none; }
  .find .lbl { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .find kbd { border-bottom-width: 1px; border-color: var(--border); background: transparent; color: var(--text-faint); font-size: var(--step--2); }
  .nav-label.build { padding: 14px 8px 4px; }
  .ws > :global(.ws-btn) {
    flex: 1; min-width: 0;
    display: flex; align-items: center; gap: 8px;
    height: 32px; padding: 0 6px;
    border: 0; border-radius: var(--radius); background: transparent;
    color: var(--text); font: inherit; text-align: left; cursor: pointer;
  }
  .ws > :global(.ws-btn:hover), .ws > :global(.ws-btn[aria-expanded="true"]) { background: var(--bg-hover); }
  .ws :global(.ws-btn .mark) { width: 20px; height: 20px; }
  .ws-name { flex: 1; min-width: 0; font-size: var(--step-0); font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .ws :global(.updown) { width: 14px; height: 14px; flex: none; color: var(--text-faint); }
  .ws > :global(.new-button) { flex: none; width: 32px; height: 32px; color: var(--text-muted); }
  .ws > :global(.new-button svg.lucide) { width: 18px; height: 18px; }

  nav { display: flex; flex-direction: column; gap: 1px; }
  .main-nav { flex: none; }
  .nav-label {
    font-size: var(--step--2);
    font-weight: 500;
    color: var(--text-faint);
  }
  .nav-label-row {
    display: flex; align-items: flex-end; justify-content: space-between;
    height: 26px; margin-top: 14px; padding: 0 2px 4px 8px;
  }
  .collapse-all { width: 22px; height: 22px; color: var(--text-faint); }
  .collapse-all:hover { color: var(--text); }
  .collapse-all :global(svg.lucide) { width: 14px; height: 14px; }

  /* A row: 30px, 14/500 in the muted text, its icon faint. */
  .nav-item {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    height: 30px;
    padding: 0 8px;
    border: 0;
    border-radius: var(--radius);
    background: transparent;
    color: var(--text-muted);
    font: inherit;
    font-size: var(--step-0);
    font-weight: 500;
    text-align: left;
    text-decoration: none;
    cursor: pointer;
  }
  .nav-item > :global(svg.lucide) { width: 18px; height: 18px; flex: none; color: var(--text-faint); }
  .nav-item .lbl { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .nav-item:hover { background: var(--bg-hover); color: var(--text-muted); }
  /* Where you are: a fill unlike hover's, the text bolder, and a 2px ink bar
     at the left, so the row is told apart by more than colour. */
  .nav-item[aria-current="page"] { background: var(--bg-active); color: var(--text); font-weight: 600; }
  .nav-item[aria-current="page"] > :global(svg.lucide) { color: var(--text-muted); }
  /* Inside the row, so the sidebar's edge does not cut the ring. */
  .nav-item:focus-visible { outline-offset: -2px; }
  .nav-item .hint { opacity: 0; transition: opacity 0.1s; color: var(--text-faint); border-color: var(--border); background: transparent; }
  .nav-item:is(:hover, :focus-visible) .hint { opacity: 1; }

  /* Spaces: their icons, Raw's in brown. A space's chevron sits over its
     icon on hover, as a folder's does; a + makes a page there. */
  .spaces { display: flex; flex-direction: column; gap: 1px; list-style: none; margin: 0; padding: 0; }
  .space-row { position: relative; display: flex; align-items: center; border-radius: var(--radius); }
  .space-row:hover { background: var(--bg-hover); }
  .space-row .nav-item { flex: 1; min-width: 0; scroll-margin-block: var(--space-1); background-color: transparent; }
  .space-row.here { background: var(--bg-active); }
  .space-row.here .nav-item { background: none; }
  .slot { position: relative; display: grid; place-items: center; flex: none; width: 18px; height: 18px; transition: opacity 0.1s; }
  .slot :global(svg.lucide) { width: 18px; height: 18px; }
  /* sp-, not space-: .space-wiki and the rest are the space badges in app.css. */
  .sp-wiki .slot :global(svg.lucide) { color: var(--text-muted); }
  .sp-raw .slot :global(svg.lucide) { color: var(--c-brown); }
  .sp-output .slot :global(svg.lucide) { color: var(--text-faint); }
  .space-row .chev {
    position: absolute; left: 8px; top: 6px; z-index: 1;
    display: grid; place-items: center;
    width: 18px; height: 18px; padding: 0;
    border: 0; border-radius: var(--radius-sm); background: transparent;
    color: var(--text-muted); cursor: pointer;
    opacity: 0; transition: opacity 0.1s;
  }
  .space-row .chev:hover { color: var(--text); background: var(--bg-hover); }
  .space-row .chev :global(svg.lucide) { width: 14px; height: 14px; transition: rotate 0.1s; }
  .space-row .chev.open :global(svg.lucide) { rotate: 90deg; }
  .space-row:is(:hover, :focus-within) .chev { opacity: 1; }
  .space-row:is(:hover, :focus-within) .slot { opacity: 0; }
  .space-row .add {
    display: grid; place-items: center; flex: none;
    width: 22px; height: 22px; margin-right: 4px;
    border-radius: var(--radius-sm); color: var(--text-muted);
    opacity: 0; transition: opacity 0.1s;
  }
  .space-row .add:hover { background: var(--bg-hover); color: var(--text); }
  .space-row .add :global(svg.lucide) { width: 16px; height: 16px; }
  .space-row:hover .add { opacity: 1; }
  @media (hover: none) {
    .space-row .chev { position: static; opacity: 1; width: 22px; height: 22px; margin: 0 -4px 0 4px; }
    .space-row .slot { opacity: 1; }
    .space-row .add { opacity: 1; }
  }

  .sidebar-foot {
    flex: none;
    display: flex;
    flex-direction: column;
    gap: 1px;
    margin-top: auto;
    padding-top: 8px;
    border-top: 1px solid var(--border);
  }

  /* The inbox's count: an ink pill. */
  .badge {
    flex: none;
    min-width: 18px;
    height: 18px;
    padding: 0 5px;
    border-radius: 9px;
    background: var(--accent);
    color: var(--on-accent);
    font-size: var(--step--2);
    font-weight: 600;
    line-height: 18px;
    text-align: center;
  }

  /* The reading column is centred rather than pinned to the sidebar: at
     1280px a left-aligned 720px measure leaves a third of the window empty on
     one side, which reads as a broken layout rather than a deliberate one.
     Every page is that one column; the document's outline floats at the
     window's edge rather than taking a rail beside it. */
  /* A page's title sits 56px under the bar. */
  /* What may follow G, at the foot of the window while it waits. */
  .go-hint {
    position: fixed; left: 50%; bottom: 20px; translate: -50% 0; z-index: 40;
    display: flex; align-items: center; gap: 14px; padding: 8px 14px;
    border: 1px solid transparent; border-radius: var(--radius-lg);
    background: var(--bg-raised); box-shadow: var(--shadow-md);
    font-size: var(--step--1); color: var(--text-muted); white-space: nowrap;
  }
  .go-hint span { display: inline-flex; align-items: center; gap: 6px; }
  /* The zone F6 has just moved to, shown for a moment. */
  aside:global(.zone-on), main:global(.zone-on), .chat-side:global(.zone-on) { animation: zone 0.7s var(--ease-out); }
  @keyframes zone { from { box-shadow: inset 0 0 0 2px var(--focus); } to { box-shadow: inset 0 0 0 2px transparent; } }

  main { padding: 56px var(--gutter) var(--space-7); min-width: 0; display: flex; justify-content: center; }
  main > :global(*) { width: 100%; max-width: var(--content-max); min-width: 0; }
  main:focus { outline: none; }

  /* Medium: the same shell with 48px gutters. */
  @media (max-width: 1099.98px) {
    .shell { --gutter: 48px; }
  }

  /* Narrow: a top bar, and the sidebar becomes a drawer. */
  @media (max-width: 799.98px) {
    /* minmax(0, …): a long crumb is cut, not allowed to widen the column
       past the window. */
    .shell { grid-template-columns: minmax(0, 1fr) var(--chat-w, 0px); --gutter: 16px; }
    .shell > .topbar, .shell > main, .shell > .above { grid-column: 1; }
    /* Between a phone and here the chat still has its own column, beside
       a page with no sidebar in the grid. */
    .shell.chatting { --gutter: 16px; }
    .chat-side.docked { grid-column: 2; }
    .shell > .above { padding-top: var(--space-4); }
    .topbar { padding: 0 var(--space-2); }
    main { padding-top: 40px; }
    .drawer {
      position: fixed;
      inset: 0 auto 0 0;
      margin: 0;
      height: 100dvh;
      max-height: none;
      width: min(20rem, 85vw);
      border: 0;
      border-radius: 0;
      padding: 0;
      background: var(--bg-sunken);
      box-shadow: var(--shadow-lg);
    }
    .drawer aside { height: 100%; position: static; border-right: 0; padding-top: var(--space-6); }
    .drawer-close { position: absolute; top: var(--space-2); right: var(--space-2); }
    .drawer[open] { animation: drawer-in 0.18s ease-out; }
    @keyframes drawer-in { from { transform: translateX(-100%); } }
  }
  /* The narrowest phones: Inter sets "Unsaved changes" a little wider than
     the system's letters did, and the bar's own padding gives way for it. */
  @media (max-width: 360px) {
    .topbar { padding: 0 2px; }
    .ask-btn { padding: 0 4px; }
  }
</style>
