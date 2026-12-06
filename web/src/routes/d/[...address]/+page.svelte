<script lang="ts">
  import { tagColor } from '$lib/tagColor';
  import { pageLang } from '$lib/lang';
  import { usePagebar } from '$lib/pagebar.svelte';
  import { pageTitle } from '$lib/title';
  import { tick, untrack } from 'svelte';
  import Sparkles from '@lucide/svelte/icons/sparkles';
  import { chat } from '$lib/chat.svelte';
  import { page } from '$app/state';
  import { beforeNavigate, goto, replaceState } from '$app/navigation';
  import Pencil from '@lucide/svelte/icons/pencil';
  import Share2 from '@lucide/svelte/icons/share-2';
  import Clock from '@lucide/svelte/icons/clock';
  import Trash from '@lucide/svelte/icons/trash';
  import Check from '@lucide/svelte/icons/check';
  import X from '@lucide/svelte/icons/x';
  import FolderInput from '@lucide/svelte/icons/folder-input';
  import Link from '@lucide/svelte/icons/link';
  import Waypoints from '@lucide/svelte/icons/waypoints';
  import RotateCcw from '@lucide/svelte/icons/rotate-ccw';
  import Ellipsis from '@lucide/svelte/icons/ellipsis';
  import FilePen from '@lucide/svelte/icons/file-pen';
  import Copy from '@lucide/svelte/icons/copy';
  import FileCode from '@lucide/svelte/icons/file-code';
  import MessageSquarePlus from '@lucide/svelte/icons/message-square-plus';
  import MessageSquare from '@lucide/svelte/icons/message-square';
  import CommentsPanel from '$lib/CommentsPanel.svelte';
  import { locate as locateQuote, markThreads, selectionInSource } from '$lib/comments';
  import Bot from '@lucide/svelte/icons/bot';
  import ClipboardCopy from '@lucide/svelte/icons/clipboard-copy';
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import Lock from '@lucide/svelte/icons/lock';
  import Info from '@lucide/svelte/icons/info';
  import ScanText from '@lucide/svelte/icons/scan-text';
  import Headphones from '@lucide/svelte/icons/headphones';
  import Pause from '@lucide/svelte/icons/pause';
  import { listen } from '$lib/listen.svelte';
  import { instance } from '$lib/instance.svelte';
  import { viewAs } from '$lib/viewAs.svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import Fingerprint from '@lucide/svelte/icons/fingerprint';
  import AiPill from '$lib/AiPill.svelte';
  import StrandCard from '$lib/StrandCard.svelte';
  import StrandBands from '$lib/StrandBands.svelte';
  import { proseBlocks, strandRuns } from '$lib/aiWritten';
  import { session as signedIn } from '$lib/session.svelte';
  import type { AiWritten } from '$lib/types';
  import MenuButton, { type MenuItem } from '$lib/Menu.svelte';
  import { api } from '$lib/api';
  import { docHref, folderHref, parseAddress, rebaseLinks } from '$lib/address';
  import { arriving } from '$lib/arriving.svelte';
  import { upKey } from '$lib/listKeys';
  import { ANSWER_BASE } from '$lib/chat';
  import { graphHref } from '$lib/graph';
  import { ask, choose } from '$lib/confirm.svelte';
  import { drafts, type DocDraft } from '$lib/editor/drafts';
  import type { EditFields } from '$lib/editor/merge';
  import { EditSession, editText } from '$lib/editor/session.svelte';
  import { anchorAtPoint, locate, topVisibleAnchor, type TextAnchor } from '$lib/editor/anchor';
  import { editorAppearance } from '$lib/editor/appearance.svelte';
  import { loadEditor, preloadEditor } from '$lib/editor/load';
  import { mountDashboards, tellDashboards, type PageState, type Refresher, type UnnamedSource } from '$lib/dashboard';
  import { drawDiagrams, onSchemeChange } from '$lib/diagram';
  import { mountSheets } from '$lib/sheet';
  import { highlightCodeBlocks } from '$lib/highlight';
  import { renderMarkdown } from '$lib/markdown';
  import { theme } from '$lib/theme.svelte';
  import { live, type Watched } from '$lib/live';
  import { keyLabel, shortcuts } from '$lib/shortcuts.svelte';
  import { relativeTime, shortDate } from '$lib/time';
  import { toast } from '$lib/toast.svelte';
  import ConflictPanel from '$lib/ConflictPanel.svelte';
  import Crumbs from '$lib/Crumbs.svelte';
  import Editor from '$lib/Editor.svelte';
  import HistoryPanel from '$lib/HistoryPanel.svelte';
  import KeptState from '$lib/KeptState.svelte';
  import Loading from '$lib/Loading.svelte';
  import MoveDialog from '$lib/MoveDialog.svelte';
  import CheckDialog from '$lib/CheckDialog.svelte';
  import CheckLine from '$lib/CheckLine.svelte';
  import { checkPowers } from '$lib/checks';
  import BadgeCheck from '@lucide/svelte/icons/badge-check';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import RelatedPanel from '$lib/RelatedPanel.svelte';
  import RecordingPanel from '$lib/RecordingPanel.svelte';
  import { markSpeakers, speakersOf } from '$lib/recordings';
  import Properties from '$lib/Properties.svelte';
  import { showValue } from '$lib/properties';
  import ShareDialog from '$lib/ShareDialog.svelte';
  import SuggestedChangesPanel from '$lib/SuggestedChangesPanel.svelte';
  import TagInput from '$lib/TagInput.svelte';
  import Toc from '$lib/Toc.svelte';
  import UnfoldHorizontal from '@lucide/svelte/icons/unfold-horizontal';
  import FoldHorizontal from '@lucide/svelte/icons/fold-horizontal';
  import { recent } from '$lib/recent.svelte';
  import { sharingWords } from '$lib/sharing';
  import { tree } from '$lib/tree.svelte';
  import { ApiError, type Backlink, type CommentThread, type Doc, type EditSuggestion, type Revision } from '$lib/types';

  let doc = $state<Doc | null>(null);
  let backlinks = $state<Backlink[]>([]);
  let backlinksError = $state<string | null>(null);
  let loading = $state(true);
  let missing = $state(false);
  /** The document at this address, if it was deleted and this person could
   *  bring it back. Anyone else sees the same Not found as for nothing. */
  let tombstone = $state<Doc | null>(null);
  let error = $state<string | null>(null);

  let mode = $state<'read' | 'edit'>('read');
  let panel = $state<'none' | 'history' | 'related' | 'suggestions'>('none');
  /** Changes suggested to this page and waiting, for those who can decide
   *  them (adr/0024). */
  let waiting = $state<EditSuggestion[]>([]);
  /** The page's comments (adr/0048): open threads, and resolved ones when
   *  asked for. */
  let threads = $state<CommentThread[]>([]);
  /** How many are resolved, loaded or not: what "Show resolved" offers. */
  let resolvedCount = $state(0);
  let canComment = $state(false);
  let commentsOpen = $state(false);
  let showResolved = $state(false);
  /** The thread in hand: its mark in the page is brought out. */
  let activeThread = $state<string | null>(null);
  /** A passage picked to comment on, or the whole page. */
  let commentDraft = $state<{ quote: string | null; start?: number; version?: number; save?: () => Promise<{ start?: number; version?: number } | null> } | null>(null);
  /** Threads whose passage is not in the text being edited now. */
  let detachedHere = $state(new Set<string>());
  /** Where to offer Comment over a selection while reading. */
  let selectionOffer = $state<{ x: number; y: number; range: Range } | null>(null);
  let moveOpen = $state(false);
  // A wiki page's check (adr/0056): the dialog that marks it checked or
  // outdated, and what the person signed in may do.
  let checkOpen = $state(false);
  let checkMode = $state<'check' | 'outdated'>('check');
  const powers = $derived(doc ? checkPowers(doc, signedIn.user?.id, Boolean(viewAs.agent)) : { check: false, outdate: false, clear: false });
  function openCheck(mode: 'check' | 'outdated') {
    checkMode = mode;
    checkOpen = true;
  }
  function onmarked(check: NonNullable<Doc['check']>) {
    if (!doc) return;
    doc = { ...doc, check };
    toast.success(check.state === 'outdated' ? 'Marked outdated; its owner is told' : check.state === 'checked' ? 'Marked checked' : 'Mark taken off');
  }
  async function clearCheck() {
    if (!doc) return;
    try {
      const { check } = await api.markCheck(doc.id, { state: 'unchecked' });
      onmarked(check);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not take the mark off');
    }
  }
  let shareOpen = $state(false);
  let shareButton = $state<HTMLButtonElement>();

  // The edit: what is being written, and what it differs from.
  const session = new EditSession();
  /** Where the reader clicked to start editing, for the editor to open at. */
  let entry = $state<TextAnchor | null>(null);
  let entering = false;
  /** The note saved with a version ("What changed?"), offered, not shown. */
  let noteOpen = $state(false);
  let justSaved = $state(false);
  let saving = $state(false);
  let saveError = $state<string | null>(null);
  let conflict = $state<{ latest: Doc } | null>(null);
  let stash = $state<DocDraft | null>(null);
  /** A draft written against an older version, offered from read mode. */
  let staleDraft = $state<DocDraft | null>(null);
  /** A newer version saved while this person was writing: merged into their
   *  text ("merged"), simply taken because they had changed nothing
   *  ("taken"), their old draft merged with what came since ("draft"), held
   *  for them to compare because both changed the same lines ("clash"), or
   *  the page gone from under them ("gone"). */
  let incoming = $state<{
    kind: 'merged' | 'taken' | 'draft' | 'clash' | 'gone';
    who: string;
    version: number;
    latest?: Doc;
  } | null>(null);

  // Focus follows the action: into the editor on Edit, back to whatever opened
  // a panel when it closes (the Share button, the More menu's button, the
  // "updated" line), so a keyboard user is never dropped at the top of the
  // page.
  let editor = $state<ReturnType<typeof Editor>>();
  let editButton = $state<HTMLButtonElement>();
  let moreButton = $state<HTMLButtonElement>();
  let panelOpener: HTMLElement | null = null;
  let proseEl = $state<HTMLElement>();
  /** The Activity panel opens at this version's change ("See the change"). */
  let activityAt = $state<number | undefined>();

  /** What AI tools wrote into the page by suggestions someone accepted, and
   *  where that text still stands -- each run of such blocks, measured from
   *  the top of the text. The header's icon (StrandCard) says who; while
   *  its card is open the runs are tinted (StrandBands). Fetched for each
   *  version read; nothing to show when it cannot be had. */
  let aiWritten = $state<AiWritten[]>([]);
  let strands = $state<{ key: string; written: AiWritten; changed: boolean; top: number; height: number }[]>([]);
  let strandsOpen = $state(false);
  /** The versions behind the runs, newest first, one each. */
  const aiWriters = $derived.by(() => {
    const by = new Map<number, { written: AiWritten; changed: boolean }>();
    for (const s of strands) {
      const w = by.get(s.written.version);
      if (w) w.changed ||= s.changed;
      else by.set(s.written.version, { written: s.written, changed: s.changed });
    }
    return [...by.values()].sort((a, b) => b.written.version - a.written.version);
  });
  let articleEl = $state<HTMLElement>();

  const address = $derived(page.params.address ?? '');
  // Opened from a list's row, the page's title is known before the page is:
  // the row said it.
  const arrivingTitle = $derived(arriving.titleFor(page.url.pathname));

  // A sequence number guards against a slow response for the previous
  // address landing after a fast one for the current.
  let seq = 0;
  $effect(() => {
    if (!address) return;
    load(address);
  });

  /** The title field, as tall as its lines: refitted as it is typed in, set
   *  from elsewhere (a merge, a draft), when its width changes, and once the
   *  page's fonts are in, so it takes the heading's lines exactly. */
  function fitTitle(el: HTMLTextAreaElement) {
    const fit = () => {
      el.style.height = 'auto';
      el.style.height = `${el.scrollHeight}px`;
    };
    fit();
    void document.fonts?.ready.then(fit);
    let width = el.clientWidth;
    const ro = new ResizeObserver(() => {
      if (el.clientWidth === width) return;
      width = el.clientWidth;
      fit();
    });
    ro.observe(el);
    el.addEventListener('input', fit);
    const stop = $effect.root(() => {
      $effect(() => {
        void session.title;
        queueMicrotask(fit);
      });
    });
    return {
      destroy() {
        ro.disconnect();
        el.removeEventListener('input', fit);
        stop();
      },
    };
  }

  function load(at: string) {
    const mine = ++seq;
    loading = true;
    missing = false;
    tombstone = null;
    error = null;
    backlinks = [];
    backlinksError = null;
    waiting = [];
    // Following a link from an open panel, or from the editor, lands on the
    // next document in read mode with nothing open.
    mode = 'read';
    panel = 'none';
    noteOpen = false;
    justSaved = false;
    entry = null;
    conflict = null;
    stash = null;
    staleDraft = null;
    saveError = null;
    incoming = null;
    seen = 0;
    removing = false;

    api
      .byAddress(at)
      .then(({ document }) => {
        if (mine !== seq) return;
        doc = document;
        recent.visit({ id: document.id, address: document.address, title: document.title, space: document.space });
        session.begin(document);
        offerDraft(document);
        // Created with ⌘S on the new page: the writer goes on writing, with
        // the cursor where it was. The parameter goes, so a reload reads.
        const at = page.url.searchParams.get('edit');
        if (at !== null && document.access.can_write && mode !== 'edit') {
          replaceState(page.url.pathname, page.state);
          void editAt(null).then(() => {
            if (at && Number.isFinite(Number(at))) editor?.placeCursor(Number(at));
          });
        }
        // On its own promise: what links here is a footnote, and a failure
        // to fetch it must not hide the document.
        api
          .backlinks(document.id)
          .then(({ backlinks: links }) => {
            if (mine === seq) backlinks = links;
          })
          .catch((err) => {
            if (mine === seq) backlinksError = err instanceof Error ? err.message : String(err);
          });
        if (document.access.can_write) loadWaiting(document.id);
      })
      .catch(async (err) => {
        if (mine !== seq) return;
        if (err instanceof ApiError && err.isMissing) {
          missing = true;
          recent.forgetAddress(at);
          const found = await findTombstone(at);
          if (mine === seq) tombstone = found;
        } else {
          error = err instanceof Error ? err.message : String(err);
        }
      })
      .finally(() => {
        if (mine === seq) loading = false;
      });
  }

  /** Fetches this document again after something else changed it -- a link
   *  added from the Related panel -- without closing what is open. */
  async function refresh() {
    if (!doc || mode !== 'read') return;
    try {
      const { document } = await api.get(doc.id);
      doc = document;
      session.begin(document);
      // A newer version can leave a waiting change no longer applying.
      if (document.access.can_write) loadWaiting(document.id);
    } catch {
      // The edit is made; the page catches up on the next visit.
    }
  }

  /** Asks again for the page's comments. Beside the page, like what links
   *  here: failing to fetch them must not hide it. */
  function loadComments(id: string) {
    if (removing) return;
    const mine = seq;
    api
      .comments(id, showResolved)
      .then((r) => {
        if (mine !== seq || doc?.id !== id) return;
        threads = r.threads;
        resolvedCount = r.resolved_count ?? 0;
        canComment = r.can_comment;
        // Opened from the inbox at a thread: its panel open, the thread in hand.
        const asked = page.url.searchParams.get('comment');
        if (asked && asked !== shownFromLink && r.threads.some((t) => t.id === asked)) {
          shownFromLink = asked;
          showThread(asked);
        }
      })
      .catch(() => {});
  }
  $effect(() => {
    const id = watchedId;
    void showResolved;
    // A new version moves where passages are: asked again.
    void doc?.version;
    if (!id) return;
    loadComments(id);
    return live.comments(() => loadComments(id));
  });
  /** The thread a link opened, once. */
  let shownFromLink: string | null = null;
  function commentsChanged(t?: CommentThread | null) {
    if (t) {
      const at = threads.findIndex((x) => x.id === t.id);
      threads = at >= 0 ? threads.map((x) => (x.id === t.id ? t : x)) : [...threads, t];
    }
    if (doc) loadComments(doc.id);
  }
  function toggleComments() {
    commentsOpen = !commentsOpen;
    // One panel on the right at a time: comments take the chat's place.
    if (commentsOpen) chat.hide();
    if (!commentsOpen) {
      commentDraft = null;
      activeThread = null;
    }
  }
  /** Shows a thread's passage: in the page, or in the text being edited. */
  function showThread(id: string) {
    activeThread = id;
    commentsOpen = true;
    if (mode === 'edit') {
      editor?.revealComment(id);
      return;
    }
    tick().then(() => proseEl?.querySelector(`mark.comment-mark[data-thread="${CSS.escape(id)}"]`)?.scrollIntoView({ block: 'center', behavior: 'smooth' }));
  }
  /** Comment on the whole page. */
  function commentOnPage() {
    commentDraft = { quote: null };
    commentsOpen = true;
  }
  /** Comment on what is selected while reading. */
  /** Ask the chat about what is selected: the panel opens on it. */
  function askOnSelection() {
    const offer = selectionOffer;
    selectionOffer = null;
    const text = offer?.range.toString().trim();
    if (!text) return;
    chat.askAbout(text);
    getSelection()?.removeAllRanges();
  }

  // The chat beside the page knows it is this page (docs/adr/0050), and the
  // panel takes the right side from comments and Activity when it opens.
  const hereKey = $derived(doc ? `${doc.id}|${doc.title}|${doc.address}` : '');
  $effect(() => {
    if (!hereKey) return;
    const d = untrack(() => doc!);
    const source = typeof d.frontmatter?.source === 'string' ? d.frontmatter.source : undefined;
    untrack(() => chat.setHere({ document: { id: d.id, title: d.title, address: d.address, space: d.space, source } }));
  });
  $effect(() => () => chat.setHere({}));
  // While the page is edited, an answer from the chat can go in where the
  // cursor is, its links rebased to reach the same pages from here.
  $effect(() => {
    if (mode !== 'edit' || !editor || !doc) return;
    const at = parseAddress(doc.address);
    const into = editor;
    const mine = {
      title: untrack(() => session.title || doc!.title),
      insert: (markdown: string) => into.insertBlock(at ? rebaseLinks(markdown, ANSWER_BASE, at) : markdown),
    };
    chat.inserter = mine;
    return () => {
      if (chat.inserter === mine) chat.inserter = null;
    };
  });
  $effect(() => {
    if (!chat.open) return;
    untrack(() => {
      if (commentsOpen) toggleComments();
      if (panel !== 'none') panel = 'none';
    });
  });

  function commentOnSelection() {
    const offer = selectionOffer;
    selectionOffer = null;
    if (!offer || !proseEl || !doc) return;
    const at = selectionInSource(proseEl, doc.content ?? '', offer.range);
    if (!at) {
      toast.info('That selection could not be found in the page: select text within the page’s own words.');
      return;
    }
    commentDraft = { quote: at.quote, start: at.start, version: doc.version };
    commentsOpen = true;
    getSelection()?.removeAllRanges();
  }
  /** Comment on what is selected in the editor: the page is saved first
   *  when it has changes, so the comment quotes saved text (adr/0048). */
  function commentInEditor(sel: { from: number; to: number; text: string; prefix: string; suffix: string }) {
    if (!sel.text.trim()) return;
    // Spaces at either end are not what the comment is about.
    const lead = sel.text.length - sel.text.trimStart().length;
    const trail = sel.text.length - sel.text.trimEnd().length;
    sel = {
      from: sel.from + lead, to: sel.to - trail, text: sel.text.trim(),
      prefix: sel.prefix + sel.text.slice(0, lead), suffix: sel.text.slice(sel.text.length - trail) + sel.suffix,
    };
    commentDraft = {
      quote: sel.text,
      save: async () => {
        if (session.dirty) await save('stay');
        if (!doc || session.dirty) return null;
        // The editor's text has the frontmatter block above the page's.
        const text = doc.content ?? '';
        const from = sel.from - (doc.frontmatter_text ?? '').length;
        const at = text.slice(from, from + sel.text.length) === sel.text ? from : locateQuote(text, sel.text, sel.prefix, sel.suffix, from);
        return at < 0 ? null : { start: at, version: doc.version };
      },
    };
    commentsOpen = true;
  }
  const openThreads = $derived(threads.filter((t) => t.status === 'open'));
  const editorComments = $derived(
    openThreads
      .filter((t) => t.quote !== null && !t.detached)
      .map((t) => ({ id: t.id, quote: t.quote!, prefix: t.prefix, suffix: t.suffix, hint: t.start + (doc?.frontmatter_text ?? '').length })),
  );

  /** Asks again which suggested changes wait on this page. Beside the page,
   *  like what links here: failing to fetch them must not hide it. */
  function loadWaiting(id: string) {
    // Being deleted by this person: deleting it is itself news to every
    // list (live.ts), and asking about a page that has just gone is a 404
    // in the console for nothing.
    if (removing) return;
    const mine = seq;
    api
      .pageEditSuggestions(id)
      .then(({ suggestions }) => {
        if (mine === seq && doc?.id === id) waiting = suggestions.filter((x) => x.status === 'pending');
      })
      .catch(() => {});
  }

  // A change suggested to this page, or decided by another of its editors,
  // reaches them as inbox news (live.ts).
  $effect(() => {
    const id = watchedId;
    if (!id || !canWrite) return;
    return live.subscribe(() => loadWaiting(id));
  });

  async function changeDecided(c: EditSuggestion) {
    waiting = waiting.filter((x) => x.id !== c.id);
    if (c.status === 'accepted') await refresh();
    else if (doc) loadWaiting(doc.id);
    if (waiting.length === 0 && panel === 'suggestions') {
      // What opened the panel was the note, which has gone with the last of them.
      panelOpener = null;
      await closePanel();
    }
  }

  // The page in view is watched (live.ts): a version saved by anyone else
  // reaches it while it is open. Read, it is shown; written, it is merged
  // into the text, or the writer is told it clashes before they press Save
  // rather than when Save is refused.
  const watchedId = $derived(doc?.id ?? null);
  $effect(() => {
    const id = watchedId;
    if (!id) return;
    return live.watch(id, hear, () => void loadKept(id, true), (what) => {
      // A data page the dashboard draws from: new numbers load its drawing
      // again; what it keeps is passed on to the drawing as it is.
      if (what === 'document') sourceVersions++;
      else void loadKept(id, true);
    });
  });
  /** How many new versions of this page's data pages were heard of. */
  let sourceVersions = $state(0);
  function hear(w: Watched) {
    hearing = hearing.then(() => onWatched(w)).catch((err) => console.warn('a newer version could not be brought in', err));
  }
  /** One version at a time: two saves in quick succession are taken in
   *  order, not merged twice over each other. */
  let hearing = Promise.resolve();
  /** The newest version already brought into the edit, or held for it, so
   *  the stream saying it again -- as it does whenever it reconnects -- is
   *  not news. */
  let seen = 0;
  /** What was heard while this person's own save was on its way: that save
   *  is likely the version heard, and is known only once it returns. */
  let heardWhileSaving: Watched | null = null;
  /** This person is deleting the page, and leaving it: that it is gone is
   *  not news to them. */
  let removing = false;

  async function onWatched(w: Watched) {
    const current = doc;
    if (!current || w.id !== current.id || removing) return;
    if (saving) {
      heardWhileSaving = w;
      return;
    }
    if (w.gone) {
      // Nothing to lose: show what the address holds now. Otherwise the
      // text stays, and so does its draft on this device.
      if (mode !== 'edit' || !session.dirty) load(address);
      else incoming = { kind: 'gone', who: '', version: current.version };
      return;
    }
    if (mode === 'read') {
      if (w.version > current.version) await refresh();
      return;
    }
    if (w.version <= Math.max(session.baseVersion, seen)) return;
    let latest: Doc;
    try {
      ({ document: latest } = await api.get(current.id));
    } catch {
      return; // the stream says so again when it reconnects
    }
    seen = latest.version;
    if (conflict) {
      // Already comparing: compare with the newest.
      conflict = { latest };
      return;
    }
    await bringIn(latest);
  }

  /** Who saved a version, to say so. */
  async function authorOf(d: Doc): Promise<string> {
    try {
      const { revision } = await api.revision(d.id, d.version);
      return revision.author?.name ?? 'Someone';
    } catch {
      return 'Someone';
    }
  }

  const fieldsOf = (d: Doc): EditFields => ({ title: d.title, content: editText(d), tags: [...d.tags], status: d.status });

  /** Carries the edit onto `latest`, a newer version someone else saved:
   *  merged where their changes and this person's do not touch, and put in
   *  the editor where they belong; otherwise held, for this person to
   *  compare. True when merged. */
  async function bringIn(latest: Doc): Promise<boolean> {
    const [{ mergeEdit }, who] = await Promise.all([import('$lib/editor/merge'), authorOf(latest)]);
    // Whatever was typed while that loaded is merged too: nothing is awaited
    // from here until the editor holds the result.
    if (mode !== 'edit' || doc?.id !== latest.id || latest.version <= session.baseVersion) return false;
    const basis = session.basis();
    const merged = basis ? mergeEdit(basis, session.fields(), fieldsOf(latest)) : null;
    if (!merged?.ok) {
      incoming = { kind: 'clash', who, version: latest.version, latest };
      return false;
    }
    const kind = session.dirty ? 'merged' : 'taken';
    if (!editor?.applyMerged(merged.changes)) session.content = merged.fields.content;
    session.rebase(latest, merged.fields);
    doc = latest;
    incoming = { kind, who, version: latest.version };
    return true;
  }

  function compareIncoming() {
    if (!incoming?.latest) return;
    conflict = { latest: incoming.latest };
    incoming = null;
  }

  // The deleted listing is bounded by the same rule as restoring, so what it
  // returns is exactly what may be offered. A stranger gets nothing, and the
  // page stays as ambiguous for them as it is for a document that never was.
  async function findTombstone(at: string): Promise<Doc | null> {
    const a = parseAddress(at);
    if (!a) return null;
    try {
      const { documents } = await api.list({ deleted: true, space: a.space, path: a.path || undefined, limit: 200 });
      return documents.find((d) => d.address === at) ?? null;
    } catch {
      return null;
    }
  }

  async function restoreHere() {
    if (!tombstone) return;
    try {
      await api.restore(tombstone.id);
      tree.invalidate(tombstone.space);
      toast.success(`Restored “${tombstone.title}”`);
      load(address);
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    }
  }

  // A draft left on this device. Against the same version it goes straight
  // back into the editor; against an older one it is offered, and opening it
  // goes through the conflict panel, because that is what it is.
  function offerDraft(document: Doc) {
    const d = drafts.load(document.id);
    if (!d) return;
    const unchanged =
      d.content === editText(document) && d.title === document.title &&
      d.tags.join(',') === document.tags.join(',') && d.status === document.status;
    if (unchanged) {
      drafts.clear(document.id);
      return;
    }
    if (d.version === document.version) {
      session.applyDraft(d);
      mode = 'edit';
    } else {
      staleDraft = d;
    }
    stash = drafts.loadStash(document.id);
  }

  const rendered = $derived(doc ? renderMarkdown(doc.content ?? '', doc.address, { title: doc.title }) : null);
  // Georgian pages say so, for their leading and for screen readers; the
  // buttons and crumbs around them stay in the app's language.
  const lang = $derived(doc ? pageLang(`${doc.title}\n${doc.content ?? ''}`) : undefined);
  // Where the page is and what can be done to it, in the layout's top bar.
  usePagebar({ crumbs: barCrumbs, actions: barActions });
  /** "As AI reads it": in place of the page, what an AI tool reading it for
   *  this person receives (get_document's text, from the server), or, viewing
   *  as an agent, what that agent does. Off again on another page or on
   *  editing. */
  let asAi = $state(false);
  let asAiText = $state<string | null>(null);
  let asAiError = $state<string | null>(null);
  let asAiButton = $state<HTMLButtonElement>();
  let asAiFor = '';
  $effect(() => {
    const id = doc?.id ?? '';
    if (id !== asAiFor || mode === 'edit') {
      asAiFor = id;
      asAi = false;
      asAiText = null;
    }
  });
  // Fetched when it is turned on, and again for a new version.
  $effect(() => {
    if (!asAi || !doc) return;
    const id = doc.id;
    void doc.version;
    let gone = false;
    asAiError = null;
    api
      .asAgent(id)
      .then((r) => { if (!gone) asAiText = r.text; })
      .catch((err) => { if (!gone) asAiError = err instanceof Error ? err.message : String(err); });
    return () => { gone = true; };
  });
  // The header's lines, each a key and its value, then the markdown as stored.
  const asAiParts = $derived.by(() => {
    if (asAiText === null) return null;
    const at = asAiText.indexOf('\n\n');
    const head = at < 0 ? asAiText : asAiText.slice(0, at);
    const lines = head.split('\n').map((line) => {
      const i = line.indexOf(': ');
      return i < 0 ? { key: '', value: line } : { key: line.slice(0, i + 1), value: line.slice(i + 1) };
    });
    return { lines, body: at < 0 ? '' : asAiText.slice(at + 2) };
  });
  async function leaveAsAi() {
    asAi = false;
    await tick();
    (wide.current ? asAiButton : moreButton)?.focus();
  }

  const showToc = $derived(mode === 'read' && !asAi && (rendered?.headings.length ?? 0) >= 2);
  // Where the outline has no room at the window's edge, its headings are in
  // the page's … menu, and so is "As AI reads it".
  const wide = new MediaQuery('(min-width: 1100px)');
  /** Room for the page to be wider than its measure, beside the sidebar. */
  const roomy = new MediaQuery('(min-width: 900px)');

  /** Goes to a heading as its link in the outline would: the address says
   *  where, and focus moves there, so a screen reader reads on from it. */
  function goToHeading(id: string) {
    const el = document.getElementById(id);
    if (!el) return;
    if (location.hash === `#${id}`) el.scrollIntoView({ block: 'start' });
    else location.hash = id;
    if (!el.hasAttribute('tabindex')) el.setAttribute('tabindex', '-1');
    el.focus({ preventScroll: true });
  }

  // Colour the code once the prose is in the DOM. Reading rendered.html makes
  // this re-run for each new body.
  $effect(() => {
    if (mode !== 'read' || !proseEl || !rendered?.codeLanguages.length) return;
    void rendered.html;
    highlightCodeBlocks(proseEl);
  });

  // Draw the diagrams, and again in the other colours when the theme changes.
  $effect(() => {
    const el = proseEl;
    if (mode !== 'read' || !el || !rendered?.diagrams) return;
    void rendered.html;
    void drawDiagrams(el);
    return onSchemeChange(() => void drawDiagrams(el));
  });

  // A transcript's speakers (adr/0067): whoever added the recording presses
  // a name where it opens a paragraph, and says who that is.
  let namingSpeaker = $state<string | null>(null);
  $effect(() => {
    const el = proseEl;
    if (mode !== 'read' || !el || !rendered || !doc?.recording?.can_name_speakers) return;
    void rendered.html;
    return markSpeakers(el, speakersOf(doc.frontmatter), (speaker) => (namingSpeaker = speaker));
  });

  // Sheets (adr/0044): each dataset of rows as a grid, built again with
  // each new version of the page.
  $effect(() => {
    const el = proseEl;
    if (mode !== 'read' || !el || !rendered?.sheets) return;
    void rendered.html;
    mountSheets(el);
  });

  // Dashboards (adr/0036): each drawing in its sandboxed frame, in the
  // page's colours, loaded again with each new version of the page, and
  // what keeps its numbers current under it.
  const systemDark = new MediaQuery('(prefers-color-scheme: dark)');
  const scheme = $derived<'light' | 'dark'>(
    theme.current === 'dark' || (theme.current === 'system' && systemDark.current) ? 'dark' : 'light',
  );
  let refresher = $state<Refresher | null>(null);
  let refreshing = $state(false);
  let refreshError = $state('');
  const dashboardsShown = $derived(rendered?.dashboards ?? 0);

  // The page's width: the reading measure, or the window's whole width,
  // which dashboards and sheets read better at, so those open at it. What a
  // reader chose for a page is kept for that page, in this browser only.
  const widthKey = (id: string) => `codna.page-width.${id}`;
  let widthChosen = $state<{ id: string; full: boolean } | null>(null);
  const fullWidth = $derived.by(() => {
    if (!doc) return false;
    if (widthChosen?.id === doc.id) return widthChosen.full;
    try {
      const kept = localStorage.getItem(widthKey(doc.id));
      if (kept) return kept === 'full';
    } catch { /* storage blocked: the default */ }
    return (rendered?.dashboards ?? 0) > 0 || (rendered?.sheets ?? 0) > 0;
  });
  function toggleWidth() {
    if (!doc) return;
    const full = !fullWidth;
    widthChosen = { id: doc.id, full };
    try { localStorage.setItem(widthKey(doc.id), full ? 'full' : 'measure'); } catch { /* kept for this visit only */ }
  }
  $effect(() => {
    const id = doc?.id;
    void doc?.version;
    if (!id || dashboardsShown === 0 || viewAs.agent) {
      refresher = null;
      return;
    }
    let stale = false;
    api.refresher(id).then(
      (r) => { if (!stale) refresher = r.refresher; },
      () => { if (!stale) refresher = null; },
    );
    return () => { stale = true; };
  });
  // What the page keeps of what people change in its dashboard (adr/0042).
  // A drawing asks the page to change it, and the page asks the API, as
  // this person; a change made anywhere reaches the drawings that are open.
  let kept = $state<PageState | null>(null);
  /** Whether the page can keep anything: it shows a dashboard, or holds a
   *  dataset, as a data page other dashboards draw from does. Asked of no
   *  other page, which would be a request more at every page opened. */
  const keeps = $derived(dashboardsShown > 0 || /^(`{3,}|~{3,})json[ \t]+[A-Za-z0-9]/m.test(doc?.content ?? ''));
  /** The page `kept` was loaded for, and which load is the newest: what one
   *  page keeps is never shown under another, and an answer that comes back
   *  after a later one is dropped. Plain variables: nothing is drawn from
   *  them. */
  let keptFor: string | null = null;
  let keptLoad = 0;
  $effect(() => {
    const id = doc?.id;
    if ((id ?? null) !== keptFor) {
      kept = null;
      keptFor = id ?? null;
      keptLoad++;
    }
    if (!id || !keeps) {
      kept = null;
      return;
    }
    void loadKept(id, false);
  });
  /** Loads what the page keeps; `tell` passes it on to the open drawings,
   *  which were given it as it was when they loaded. */
  async function loadKept(id: string, tell: boolean) {
    if (!keeps || removing) return;
    const load = ++keptLoad;
    try {
      const got = await api.documentState(id);
      if (doc?.id !== id || load !== keptLoad) return;
      kept = got;
      if (tell && proseEl) void tellDashboards(proseEl, got, (drawing) => api.documentState(id, drawing));
    } catch {
      // Still what it was: the next change says so again.
    }
  }
  /** Which drawings are not run, as text, so that a change to what the
   *  page keeps is not by itself a reason to mount its drawings again. */
  const heldKey = $derived(JSON.stringify(kept?.held ?? {}));
  const heldNow = $derived(JSON.parse(heldKey) as Record<string, string>);
  /** The same for the links a drawing of theirs was not published to draw. */
  const unnamedKey = $derived(JSON.stringify(kept?.unnamed ?? {}));
  const unnamedNow = $derived(JSON.parse(unnamedKey) as Record<string, UnnamedSource[]>);
  /** Names a data page for a drawing this person published, once they have
   *  been shown where the link leads and said yes: from then on the
   *  drawing's code is handed that page, for everyone who can read both. */
  let naming = $state(false);
  async function nameSource(drawing: string, source: UnnamedSource) {
    const id = doc?.id;
    if (!id || naming || !source.id) return;
    const ok = await ask({
      title: `Let this drawing draw ${source.name}?`,
      // The address on a line of its own, before the title: the title is
      // whatever the page's owner called it.
      body: (source.was_named ? `You named ${source.name} for ${source.was || 'another page'} before. This link leads to a different page.\n\n` : '')
        + `The link leads to:\n${source.address ?? ''}\ntitled “${source.title ?? ''}”.\n\n`
        + 'Your drawing’s code will be handed that page’s data, and what it keeps, for everyone who can read both. If you did not put the link there, check where it leads first.',
      confirmLabel: 'Draw it',
    });
    if (!ok) return;
    naming = true;
    try {
      await api.nameDrawingSource(id, drawing, source.name, source.id);
      toast.success(`The drawing now draws ${source.name}`);
      // Loaded again, with the data page it was just given.
      sourceVersions++;
      await loadKept(id, false);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not name the data page.');
      await loadKept(id, false);
    } finally {
      naming = false;
    }
  }
  /** Publishes the drawing again as this person's own, when whoever
   *  published it can no longer read the page. The new version arrives on
   *  the live stream, as any does. */
  let adopting = $state(false);
  async function adoptDrawing(drawing: string) {
    const id = doc?.id;
    if (!id || adopting) return;
    adopting = true;
    try {
      const got = await api.adoptDrawing(id, drawing);
      // The links the drawing's publisher had not named are not named by
      // taking it: said, since the drawing will draw nothing of them.
      // What came with it is said too: it is their code now, and it draws
      // those pages, and can change what they keep, with their rights.
      const parts = ['The drawing is published as yours.'];
      if (got.carried?.length) parts.push(`It still draws ${got.carried.join(', ')}, and can change what they keep where you can.`);
      if (got.unnamed?.length) parts.push(`It was not published to draw ${got.unnamed.join(', ')}: name them with sources if it should.`);
      toast.success(parts.join(' '));
      // The page as it is now, without waiting on the live stream for it.
      await refresh();
      await loadKept(id, false);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not publish the drawing as yours.');
    } finally {
      adopting = false;
    }
  }
  async function forgetKept(key?: string) {
    const id = doc?.id;
    if (!id) return;
    await api.clearDocumentState(id, key);
    await loadKept(id, true);
  }
  $effect(() => {
    const el = proseEl;
    const current = doc;
    if (mode !== 'read' || !el || !current || !rendered?.dashboards) return;
    void rendered.html;
    const r = refresher;
    const id = current.id;
    return mountDashboards(el, {
      theme: scheme, version: current.version, sources: sourceVersions, refresher: r, refreshing, refreshError,
      onRefresh: r?.yours && r.id && r.kind === 'schedule' ? refreshNow : undefined,
      // Looking as an agent is looking, never doing.
      change: viewAs.agent ? undefined : async (drawing, changes, on) => (await api.changeDocumentState(id, changes, drawing, on)).kept,
      held: heldNow,
      unnamed: unnamedNow,
      onName: current.access.can_write && !viewAs.agent ? nameSource : undefined,
      naming,
      onAdopt: Object.keys(heldNow).length > 0 && current.access.can_write && !viewAs.agent ? adoptDrawing : undefined,
      adopting,
      say: (message) => toast.info(message),
      confirm: (what) => ask(what === 'copy'
        ? {
          title: 'Let this dashboard copy to your clipboard?',
          body: 'It asked without a click your browser could tie to it. If you allow it, it can copy again while this tab is open. It never reads your clipboard.',
          confirmLabel: 'Allow',
        }
        : what === 'link'
        ? {
          title: 'Let this dashboard open web pages?',
          body: 'It asked to open a page in a new tab without a click your browser could tie to it. If you allow it, it can open pages again while this tab is open. Check the address of any page that asks you to sign in.',
          confirmLabel: 'Allow',
        }
        : {
          title: 'Let this dashboard open your mail app?',
          body: 'It asked without a click your browser could tie to it. If you allow it, it can open a message again while this tab is open. Nothing is sent until you send it.',
          confirmLabel: 'Allow',
        }),
    });
  });
  /** Runs the automation that keeps the page's numbers current, as a tick.
   *  The version it writes arrives on the live stream, as any does. */
  async function refreshNow() {
    const id = refresher?.id;
    const current = doc;
    if (!id || !current || refreshing) return;
    refreshing = true;
    refreshError = '';
    try {
      const result = await api.runAutomation(id, {});
      const run = result.runs[0];
      if (run && run.status !== 'ok') refreshError = run.error || `the run ended ${run.status}`;
      refresher = (await api.refresher(current.id)).refresher;
    } catch (err) {
      refreshError = err instanceof Error ? err.message : String(err);
    } finally {
      refreshing = false;
    }
  }

  // Autosave: half a second after the last change, the draft is on disk. A
  // clean session removes its draft, so cancelling leaves nothing behind.
  $effect(() => {
    if (mode !== 'edit' || !doc) return;
    const id = doc.id;
    const snapshot = session.snapshot();
    if (!session.dirty) {
      drafts.clear(id);
      return;
    }
    const timer = setTimeout(() => drafts.save(id, snapshot), 500);
    return () => clearTimeout(timer);
  });

  // Leaving with unsaved changes is asked about; the draft survives either
  // way. Native confirm here: beforeNavigate must answer synchronously.
  beforeNavigate((nav) => {
    if (mode === 'edit' && session.dirty && !confirm('Leave this page? Your unsaved changes are kept as a draft on this device.')) {
      nav.cancel();
    }
  });

  // Shortcuts: e to edit while reading; save and cancel while editing. The
  // editor itself handles ⌘S and Escape inside its own field; the page-level
  // handler covers the title, tags and summary fields.
  $effect(() => {
    if (mode !== 'read' || !doc?.access.can_write) return;
    return shortcuts.register('e', 'Edit this document', startEdit, 'Document');
  });
  $effect(() => {
    if (mode !== 'edit') return;
    const offs = [
      shortcuts.register('mod+s', 'Save and keep editing', () => save('stay'), 'Editing'),
      shortcuts.register('Escape', 'Stop editing', () => leaveEdit(), 'Editing'),
    ];
    return () => offs.forEach((off) => off());
  });
  function onEditKeydown(e: KeyboardEvent) {
    if (mode !== 'edit' || e.defaultPrevented) return;
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 's') {
      e.preventDefault();
      save('stay');
    } else if (e.key === 'Escape') {
      e.preventDefault();
      leaveEdit();
    }
  }
  // On the article as a whole, so the title, tags and summary fields answer
  // ⌘S and Escape as the editor does.
  $effect(() => {
    const el = articleEl;
    if (!el) return;
    el.addEventListener('keydown', onEditKeydown);
    return () => el.removeEventListener('keydown', onEditKeydown);
  });

  const details = $derived(doc ? Object.entries(doc.frontmatter ?? {}) : []);
  // Page info: who made it and when, its version, its id and its front
  // matter, from More.
  let infoDialog = $state<HTMLDialogElement>();
  /** "Linked from N pages" goes to the list of them, below the page. */
  function showBacklinks() {
    const list = document.getElementById('backlinks');
    list?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    list?.focus({ preventScroll: true });
  }

  // The editor arrives ahead of need for whoever can write here: once the
  // browser is idle after the page has rendered, or as soon as the pointer
  // comes over the article or Edit takes focus. Readers never load it.
  const canWrite = $derived(Boolean(doc?.access.can_write));
  $effect(() => {
    if (mode !== 'read' || !canWrite) return;
    if ('requestIdleCallback' in window) {
      const id = requestIdleCallback(() => preloadEditor(), { timeout: 4000 });
      return () => cancelIdleCallback(id);
    }
    const id = setTimeout(preloadEditor, 2000);
    return () => clearTimeout(id);
  });
  const preloadForWriter = () => {
    if (canWrite) preloadEditor();
  };

  /** Opens the editor where the reader is: at `anchor` when they clicked
   *  into the text, else keeping the block at the top of the screen where it
   *  is. The text looks the same either way; only the cursor appears. */
  async function editAt(anchor: TextAnchor | null) {
    if (entering || !doc || mode === 'edit') return;
    entering = true;
    // A restored draft is not what is shown, so its offsets are not the
    // page's: the click is found by its words alone. Otherwise they are the
    // page's, and the frontmatter block above its text moves them along.
    const lead = (doc.frontmatter_text ?? '').length;
    entry = !anchor?.block ? anchor
      : session.content !== editText(doc) ? { ...anchor, block: null }
      : { ...anchor, block: { from: anchor.block.from + lead, to: anchor.block.to + lead } };
    await loadEditor().catch(() => {});
    mode = 'edit';
    await tick();
    editor?.focus();
    entering = false;
  }
  function startEdit() {
    return editAt(window.scrollY > 0 && proseEl ? topVisibleAnchor(proseEl) : null);
  }
  /** Back to reading, with the line the cursor was on where it was on
   *  screen. The editor's text is what reading now shows: saved, or put
   *  back. */
  async function endEdit() {
    await tick();
    const back = editor?.exitAnchor() ?? null;
    mode = 'read';
    noteOpen = false;
    justSaved = false;
    entry = null;
    incoming = null;
    // A newer version held back from the edit is what reading shows.
    if (doc && seen > doc.version) void refresh();
    await tick();
    const rect = back && proseEl ? locate(proseEl, back) : null;
    if (back && rect) window.scrollBy(0, rect.top - back.top);
    editButton?.focus({ preventScroll: true });
  }

  // Ticking a checkbox while reading: that one character, saved as a
  // version with a note naming the item. Not while a draft of the page waits
  // on this device, which the tick would leave further behind.
  const canTick = $derived(mode === 'read' && canWrite && !staleDraft);
  $effect(() => {
    const el = proseEl;
    void rendered?.html;
    if (!el) return;
    for (const box of Array.from(el.querySelectorAll<HTMLInputElement>('input[data-md-task]'))) box.disabled = !canTick;
    if (!canTick) return;
    const change = (e: Event) => {
      const box = e.target as HTMLInputElement;
      if (box.matches('input[data-md-task]')) void tickTask(box);
    };
    el.addEventListener('change', change);
    return () => el.removeEventListener('change', change);
  });

  /** The index in `text` of the `offset`th character as the reading view
   *  counts them, where a Windows line ending is one. */
  function indexIn(text: string, offset: number): number {
    if (!text.includes('\r')) return offset;
    let seen = 0;
    for (let i = 0; i < text.length; i++) {
      if (seen === offset) return i;
      if (text[i] === '\r' && text[i + 1] === '\n') i++;
      seen++;
    }
    return text.length;
  }

  let ticking = false;
  async function tickTask(box: HTMLInputElement) {
    const current = doc;
    if (!current || ticking) {
      box.checked = !box.checked;
      return;
    }
    const content = current.content ?? '';
    const at = indexIn(content, Number(box.dataset.mdTask));
    const mark = content.slice(at, at + 3);
    if (!/^\[[ xX]\]$/.test(mark)) {
      box.checked = !box.checked;
      return;
    }
    const done = mark[1] === ' ';
    // The item's own words, not those of a list nested in it.
    const li = box.closest('li')?.cloneNode(true) as HTMLElement | undefined;
    li?.querySelectorAll('ul, ol').forEach((nested) => nested.remove());
    const item = (li?.textContent ?? '').replace(/\s+/g, ' ').trim().slice(0, 60);
    ticking = true;
    try {
      const { document } = await api.update(current.id, {
        content: content.slice(0, at + 1) + (done ? 'x' : ' ') + content.slice(at + 2),
        expected_version: current.version,
        change_summary: `${done ? 'Ticked' : 'Unticked'} “${item}”`,
      });
      doc = document;
      session.begin(document);
    } catch (err) {
      box.checked = !box.checked;
      if (err instanceof ApiError && err.code === 'version_conflict') {
        toast.info('This page changed meanwhile; it is shown as it is now.');
        load(address);
      } else {
        toast.error(err instanceof Error ? err.message : String(err));
      }
    } finally {
      ticking = false;
    }
  }

  // Each open thread's passage marked in the page (adr/0048), again when
  // the page, its comments or the thread in hand change.
  $effect(() => {
    const el = proseEl;
    const content = doc?.content ?? '';
    const list = threads;
    const active = activeThread;
    void rendered?.html;
    if (!el || mode !== 'read' || asAi) return;
    tick().then(() => markThreads(el, content, list, active));
  });
  // A mark opens its thread; a selection is offered Comment.
  $effect(() => {
    const el = proseEl;
    if (!el || mode !== 'read' || asAi) return;
    const click = (e: MouseEvent) => {
      const mark = (e.target as Element).closest<HTMLElement>('mark.comment-mark');
      if (mark?.dataset.thread && (getSelection()?.isCollapsed ?? true)) showThread(mark.dataset.thread);
    };
    const offer = () => {
      const sel = getSelection();
      if (!canComment || !sel || sel.isCollapsed || sel.rangeCount === 0) {
        selectionOffer = null;
        return;
      }
      const range = sel.getRangeAt(0);
      if (!el.contains(range.commonAncestorContainer) || !range.toString().trim()) {
        selectionOffer = null;
        return;
      }
      const box = range.getBoundingClientRect();
      selectionOffer = { x: box.left + box.width / 2, y: box.top, range: range.cloneRange() };
    };
    const later = () => setTimeout(offer, 0);
    const clear = () => {
      if (getSelection()?.isCollapsed ?? true) selectionOffer = null;
    };
    el.addEventListener('click', click);
    el.addEventListener('mouseup', later);
    el.addEventListener('keyup', later);
    document.addEventListener('selectionchange', clear);
    window.addEventListener('scroll', clear, { passive: true });
    return () => {
      el.removeEventListener('click', click);
      el.removeEventListener('mouseup', later);
      el.removeEventListener('keyup', later);
      document.removeEventListener('selectionchange', clear);
      window.removeEventListener('scroll', clear);
      selectionOffer = null;
    };
  });

  // Clicking into the text of a page one can write starts editing right
  // there. Not a click that ends a selection, follows a link or works a
  // control, nor a tap on a touch screen, where taps are for scrolling and
  // links; Edit is there for those.
  const finePointer = typeof matchMedia === 'function' ? matchMedia('(pointer: fine)') : null;
  const clickToEdit = $derived(mode === 'read' && canWrite && !staleDraft && Boolean(finePointer?.matches));
  $effect(() => {
    const el = proseEl;
    if (!el || !clickToEdit) return;
    let hadSelection = false;
    const down = () => (hadSelection = !(getSelection()?.isCollapsed ?? true));
    const click = (e: MouseEvent) => {
      if (e.button !== 0 || e.detail > 1 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || hadSelection) return;
      if (!(getSelection()?.isCollapsed ?? true)) return;
      if ((e.target as Element).closest('a, button, input, select, textarea, summary, label, img, video, audio, iframe, .diagram-canvas, .code-bar, .callout-label, .dashboard, .sheets, .sheet, mark.comment-mark')) return;
      void editAt(anchorAtPoint(el, e.clientX, e.clientY));
    };
    el.addEventListener('pointerdown', down);
    el.addEventListener('click', click);
    return () => {
      el.removeEventListener('pointerdown', down);
      el.removeEventListener('click', click);
    };
  });
  // A code block's Copy, from the bar markdown.ts puts over it.
  $effect(() => {
    const el = proseEl;
    if (!el) return;
    const copyCode = (e: MouseEvent) => {
      const button = (e.target as Element).closest<HTMLButtonElement>('.code-copy');
      const code = button?.closest('.code')?.querySelector('pre');
      if (!button || !code) return;
      void navigator.clipboard.writeText(code.textContent ?? '').then(() => {
        button.textContent = 'Copied';
        setTimeout(() => (button.textContent = 'Copy'), 1500);
      });
    };
    el.addEventListener('click', copyCode);
    return () => el.removeEventListener('click', copyCode);
  });

  // What AI tools wrote, for the version being read.
  $effect(() => {
    if (!doc || mode !== 'read') return;
    const id = doc.id;
    void doc.version;
    let gone = false;
    api
      .aiWritten(id)
      .then((r) => { if (!gone) aiWritten = r.accepted; })
      .catch(() => { if (!gone) aiWritten = []; });
    return () => { gone = true; };
  });

  // Where its text still stands: the rendered blocks whose markdown matches,
  // measured again whenever the text's box changes size (images, diagrams,
  // a narrower window).
  $effect(() => {
    const el = proseEl;
    const content = doc?.content ?? '';
    void rendered?.html;
    if (!el || aiWritten.length === 0) {
      strands = [];
      return;
    }
    const measure = () => {
      // Every block, so one no AI wrote ends a run rather than vanish from
      // between two that are one; a code block or a table with its frame.
      const blocks = proseBlocks(el);
      const runs = strandRuns(content, blocks.map((b) => b.at), aiWritten);
      // From the top of the box the margin's layer fills.
      const base = (el.parentElement ?? el).getBoundingClientRect().top;
      strands = runs.map((r) => {
        const first = blocks[r.first].el.getBoundingClientRect();
        const last = blocks[r.last].el.getBoundingClientRect();
        return { key: `${r.written.version}-${r.first}`, written: r.written, changed: r.changed, top: first.top - base, height: last.bottom - first.top };
      });
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  });

  function seeChange(version: number) {
    panelOpener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    activityAt = version;
    panel = 'history';
  }

  function togglePanel(which: 'history' | 'related' | 'suggestions') {
    activityAt = undefined;
    // Whatever has focus opened it; a menu item hands focus back to its
    // button before it runs, so that is the More button.
    panelOpener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    panel = panel === which ? 'none' : which;
    if (panel !== 'none') chat.hide();
  }
  async function closePanel() {
    panel = 'none';
    await tick();
    (panelOpener ?? moreButton)?.focus();
  }

  /** The prompt a chat opened from here starts with: read this page
   *  through the person's own CoDNA connector, which signs in as them. */
  function aiPrompt(address: string): string {
    const org = instance.current?.org_name;
    return (
      `Use ${org ? `${org}'s CoDNA` : 'my CoDNA'} to read the page ${address} with get_document, then help me with it. ` +
      `If CoDNA isn't connected here, tell me, and that it's added from ${location.origin}/connect.`
    );
  }

  function openIn(where: 'claude' | 'chatgpt') {
    if (!doc) return;
    const q = encodeURIComponent(aiPrompt(doc.address));
    const url = where === 'claude' ? `https://claude.ai/new?q=${q}` : `https://chatgpt.com/?q=${q}`;
    window.open(url, '_blank', 'noopener,noreferrer');
  }

  /** The page as get_document gives it. The clipboard is handed a promise
   *  where it can take one, so the copy keeps the click's permission while
   *  the text is fetched (Safari refuses a write that comes after an await). */
  async function copyMarkdown() {
    if (!doc) return;
    const text = api.asAgent(doc.id).then((r) => r.text);
    try {
      if (typeof ClipboardItem !== 'undefined' && navigator.clipboard?.write) {
        const blob = text.then((t) => new Blob([t], { type: 'text/plain' }));
        await navigator.clipboard.write([new ClipboardItem({ 'text/plain': blob })]);
      } else {
        await navigator.clipboard.writeText(await text);
      }
      toast.success('Copied as markdown, as AI tools read it');
    } catch (err) {
      toast.error(err instanceof Error ? `Could not copy the page: ${err.message}` : 'Could not copy the page');
    }
  }

  async function copyText(text: string, done: string) {
    try {
      await navigator.clipboard.writeText(text);
      toast.success(done);
    } catch {
      toast.error('The clipboard is not available here');
    }
  }

  // The rest of what can be done to a document, in one menu: used less than
  // Edit and Share, and Delete kept away from both.
  const moreItems = $derived.by((): MenuItem[] => {
    if (!doc) return [];
    const items: MenuItem[] = [
      { label: 'Activity', icon: Clock, onselect: () => togglePanel('history') },
      { label: 'Related pages', icon: Link, onselect: () => togglePanel('related') },
      // The pages a few links from this one, drawn (docs/adr/0046).
      { label: 'Graph around this page', icon: Waypoints, href: graphHref(doc.address) },
    ];
    if (doc.access.can_move) items.push({ label: 'Move…', icon: FolderInput, onselect: () => (moveOpen = true) });
    // A wiki page's check (adr/0056): its editors check it, and anyone who
    // reads it may mark it outdated.
    if (mode === 'read') {
      if (powers.check) items.push({ label: doc.check?.state === 'checked' ? 'Check again…' : 'Mark checked…', icon: BadgeCheck, onselect: () => openCheck('check') });
      if (powers.outdate) items.push({ label: 'Mark outdated…', icon: TriangleAlert, onselect: () => openCheck('outdated') });
      if (powers.clear && (doc.check?.state === 'checked' || doc.check?.state === 'expired')) {
        items.push({ label: 'Take the check off', icon: BadgeCheck, onselect: clearCheck });
      }
    }
    items.push(
      { label: 'Copy link', icon: Copy, onselect: () => copyText(location.href, 'Link copied') },
      // The address is how an agent names a document: paste it into a chat
      // and the agent can open this very page.
      { label: 'Copy address for an agent', icon: Bot, onselect: () => copyText(doc!.address, `Copied ${doc!.address}`) },
      // The page as an AI tool reads it (get_document's text), for a chat
      // with no CoDNA connector; and a chat opened in Claude or ChatGPT
      // that reads it through one. Only the address goes in that link,
      // never the page's text.
      { label: 'Copy as markdown', icon: ClipboardCopy, onselect: copyMarkdown },
      { label: 'Open in Claude', icon: ExternalLink, onselect: () => openIn('claude') },
      { label: 'Open in ChatGPT', icon: ExternalLink, onselect: () => openIn('chatgpt') },
      // The id names this document without saying what it is called, which
      // is how someone reports it to their managers.
      { label: 'Copy document ID', icon: Fingerprint, onselect: () => copyText(doc!.id, 'Document ID copied') },
      { label: 'Page info', icon: Info, onselect: () => infoDialog?.showModal() },
    );
    if (!wide.current && mode === 'read') {
      items.push({ label: asAi ? 'Back to the page' : 'As AI reads it', icon: ScanText, onselect: () => (asAi ? leaveAsAi() : (asAi = true)) });
    }
    if (showToc && rendered && !wide.current) {
      const top = Math.min(...rendered.headings.map((h) => h.level));
      items.push({ kind: 'separator' }, {
        kind: 'group',
        label: 'On this page',
        items: rendered.headings.map((h) => ({ label: h.text, indent: h.level - top, onselect: () => goToHeading(h.id) })),
      });
    }
    if (doc.access.can_delete) {
      items.push({ kind: 'separator' }, { label: 'Delete…', icon: Trash, danger: true, onselect: remove });
    }
    return items;
  });

  /** ⌘S saves and keeps editing; Done saves and goes back to reading. A
   *  conflict interrupts either, and resolving it finishes what was asked. */
  type AfterSave = 'stay' | 'leave';
  let afterSave: AfterSave = 'leave';

  async function save(intent: AfterSave = 'leave', mergedFrom: { who: string; version: number } | null = null) {
    if (!doc || saving) return;
    afterSave = intent;
    if (!session.dirty) {
      if (intent === 'leave') await endEdit();
      return;
    }
    saving = true;
    saveError = null;
    let again = false;
    try {
      const { document } = await api.update(doc.id, session.patch());
      drafts.clear(doc.id);
      drafts.clearStash(doc.id);
      stash = null;
      incoming = null;
      // The tree shows titles; a rename must reach it.
      if (document.title !== doc.title) tree.invalidate(doc.space);
      doc = document;
      session.begin(document);
      noteOpen = false;
      toast.success(mergedFrom ? `Saved, with ${mergedFrom.who}’s changes from v${mergedFrom.version} kept` : 'Saved');
      if (afterSave === 'leave') await endEdit();
      else justSaved = true;
    } catch (err) {
      if (err instanceof ApiError && err.code === 'version_conflict') {
        try {
          const { document: latest } = await api.get(doc.id);
          // Saved meanwhile, and not where this person wrote: both are kept,
          // once -- a second refusal goes to the panel.
          if (!mergedFrom && (await bringIn(latest)) && incoming) {
            mergedFrom = { who: incoming.who, version: incoming.version };
            again = true;
          } else {
            conflict = { latest };
            incoming = null;
          }
        } catch {
          saveError = 'Someone else edited this while you were writing, and their version could not be loaded. Your text is still here.';
        }
      } else {
        saveError = err instanceof Error ? err.message : String(err);
      }
    } finally {
      saving = false;
    }
    if (again) return save(afterSave, mergedFrom);
    const heard = heardWhileSaving;
    heardWhileSaving = null;
    if (heard) hear(heard);
  }

  // The three ways out of a conflict.
  function overwrite() {
    if (!conflict) return;
    session.baseVersion = conflict.latest.version;
    conflict = null;
    save(afterSave);
  }
  function reloadTheirs() {
    if (!doc || !conflict) return;
    const mine = session.snapshot();
    drafts.stash(doc.id, mine);
    stash = mine;
    doc = conflict.latest;
    session.begin(doc);
    drafts.clear(doc.id);
    conflict = null;
    incoming = null;
  }
  /** A draft from an older version is merged with what was saved since, as
   *  a save would be; only what clashes goes to the conflict panel. */
  async function openStaleDraft() {
    if (!doc || !staleDraft) return;
    const current = doc;
    const draft = staleDraft;
    let merged: Awaited<ReturnType<typeof import('$lib/editor/merge').mergeEdit>> | null = null;
    try {
      const [{ mergeEdit }, { revision }] = await Promise.all([import('$lib/editor/merge'), api.revision(current.id, draft.version)]);
      // A revision does not keep the status, so the draft's stands.
      const from: EditFields = { title: revision.title, content: editText(revision), tags: revision.tags, status: current.status };
      merged = mergeEdit(from, { title: draft.title, content: draft.content, tags: draft.tags, status: draft.status }, fieldsOf(current));
    } catch {
      // Without the version it was written from, it is compared instead.
    }
    if (doc !== current || staleDraft !== draft) return;
    session.applyDraft(draft);
    staleDraft = null;
    if (merged?.ok) {
      session.rebase(current, merged.fields);
      incoming = { kind: 'draft', who: '', version: draft.version };
    } else {
      conflict = { latest: current };
    }
    await editAt(null);
  }
  function discardDraft() {
    if (!doc) return;
    drafts.clear(doc.id);
    staleDraft = null;
    session.begin(doc);
  }
  function forgetStash() {
    if (!doc) return;
    drafts.clearStash(doc.id);
    stash = null;
  }

  /** Escape: back to reading, asking first when there is something to
   *  save. Keep editing is the safe answer, and the first in the dialog. */
  async function leaveEdit() {
    if (saving) return;
    if (!session.dirty) return endEdit();
    const answer = await choose({
      title: 'Save your changes?',
      body: 'Discarding them also removes the draft kept on this device.',
      confirmLabel: 'Save',
      alternativeLabel: 'Discard',
      cancelLabel: 'Keep editing',
    });
    if (answer === 'confirm') return save('leave');
    if (answer === 'alternative') return discardEdit();
    editor?.focus();
  }

  /** Cancel: the changes go, once confirmed. */
  async function cancelEdit() {
    if (session.dirty) {
      const ok = await ask({
        title: 'Discard your changes?',
        body: 'The draft kept on this device goes too.',
        confirmLabel: 'Discard',
        danger: true,
      });
      if (!ok) {
        editor?.focus();
        return;
      }
    }
    await discardEdit();
  }

  async function discardEdit() {
    if (doc) {
      drafts.clear(doc.id);
      session.begin(doc);
    }
    conflict = null;
    incoming = null;
    await endEdit();
  }

  async function remove() {
    if (!doc) return;
    const ok = await ask({
      title: `Delete “${doc.title}”?`,
      body: 'It goes to the trash, with its history, and can be restored from there.',
      confirmLabel: 'Delete',
      danger: true,
    });
    if (!ok) return;
    removing = true;
    try {
      await api.remove(doc.id);
      drafts.clear(doc.id);
      tree.invalidate(doc.space);
      toast.info(`Deleted “${doc.title}”. It can be restored from the trash.`);
      await goto('/');
    } catch (err) {
      removing = false;
      error = err instanceof Error ? err.message : String(err);
    }
  }

  async function onmoved(moved: Doc) {
    if (!doc) return;
    tree.invalidate(doc.space);
    if (moved.space !== doc.space) tree.invalidate(moved.space);
    toast.success(`Moved to ${moved.address}`);
    await goto(docHref(moved.address));
  }

  // Bringing back an old version is an ordinary edit with that version's
  // text, so it lands in history like any other and nothing since is lost.
  // A version without its text (a history row's) is refused rather than
  // saved as an empty page.
  async function revert(rev: Revision) {
    if (!doc) return;
    if (rev.content === undefined) {
      toast.error(`Could not restore v${rev.version}: its text did not come with it.`);
      return;
    }
    try {
      // With its frontmatter, which the block at the top of its text is.
      const { document } = await api.update(doc.id, {
        title: rev.title, content: editText(rev), tags: rev.tags, frontmatter_in_content: true,
        change_summary: `Reverted to v${rev.version}`, expected_version: doc.version,
      });
      if (document.title !== doc.title) tree.invalidate(doc.space);
      doc = document;
      session.begin(document);
      toast.success(`Restored v${rev.version} as v${document.version}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  const stateLabel: Record<string, string> = {
    stale_text: 'link text out of date',
    broken: 'target deleted',
    pending: 'target does not exist',
  };

</script>

{#snippet barCrumbs()}
  {#if doc && !missing}<Crumbs space={doc.space} path={doc.path} />{/if}
{/snippet}

{#snippet barActions()}
  {#if doc && !missing}
    <div class="actions">
      {#if mode === 'read'}
        <!-- Reading: what waits for an answer, when the page was last changed
             (it opens the Activity panel; "Updated", since "Edited" would answer to
             a search for the Edit button), then Share, Edit and the rest in More, as
             quiet buttons. Share has a lock while only its owner can see it. -->
        {#if canWrite && waiting.length > 0}
          <AiPill count={waiting.length} expanded={panel === 'suggestions'} controls="suggestions-panel" onclick={() => togglePanel('suggestions')} />
        {/if}
        {#if canComment || openThreads.length > 0}
          <button
            class="btn bar-btn"
            class:icon-only={openThreads.length === 0}
            aria-expanded={commentsOpen}
            aria-controls="comments-panel"
            aria-label={openThreads.length > 0 ? `Comments, ${openThreads.length} open` : 'Comments'}
            title="Comments"
            onclick={toggleComments}
          ><MessageSquare />{#if openThreads.length > 0} <span aria-hidden="true">{openThreads.length}</span>{/if}</button>
        {/if}
        <button
          class="link-btn edited"
          aria-expanded={panel === 'history'}
          aria-controls="history-panel"
          title="Show the activity"
          onclick={() => togglePanel('history')}
        >Updated {relativeTime(doc.updated_at)}</button>
        {#if instance.current?.speech && !viewAs.agent}
          <!-- Listen: the page read aloud in the player along the bottom
               (docs/speech.md); pressed again, it pauses and plays on. -->
          {@const listening = listen.isPlaying('page', doc.id)}
          <button
            class="btn bar-btn"
            aria-label={listening ? 'Pause reading aloud' : 'Listen'}
            aria-pressed={listen.is('page', doc.id)}
            title={listening ? 'Pause reading aloud' : 'Read this page aloud'}
            onclick={() => doc && listen.toggle({ kind: 'page', id: doc.id, title: doc.title, version: doc.version })}
          >{#if listening}<Pause />{:else}<Headphones />{/if} <span class="ample-only" aria-hidden="true">Listen</span></button>
        {/if}
        {#if wide.current}
          <button class="btn bar-btn" bind:this={asAiButton} aria-label="As AI reads it" title="As AI reads it" aria-pressed={asAi} onclick={() => (asAi ? leaveAsAi() : (asAi = true))}>
            <ScanText /> <span class="ample-only" aria-hidden="true">As AI reads it</span>
          </button>
        {/if}
        {#if roomy.current}
          <button class="btn bar-btn icon-only" aria-pressed={fullWidth} aria-label="Full width" title={fullWidth ? 'Back to the reading width' : 'Full width'} onclick={toggleWidth}>
            {#if fullWidth}<FoldHorizontal />{:else}<UnfoldHorizontal />{/if}
          </button>
        {/if}
        {#if doc.access.can_share}
          {@const shared = sharingWords(doc)}
          <button
            class="btn"
            bind:this={shareButton}
            aria-haspopup="dialog"
            aria-expanded={shareOpen}
            aria-label="Share"
            title={shared?.detail}
            onclick={() => (shareOpen = !shareOpen)}
          >
            {#if shared?.kind === 'private'}<Lock />{:else}<Share2 />{/if} <span class="wide-only" aria-hidden="true">Share</span>
          </button>
        {/if}
        {#if doc.access.can_write}
          <button class="btn" bind:this={editButton} aria-label="Edit" onclick={startEdit} onfocus={preloadForWriter}><Pencil /> <span class="wide-only" aria-hidden="true">Edit</span></button>
        {/if}
        <MenuButton items={moreItems} label="Document actions" ariaLabel="More" triggerClass="btn bar-btn icon-only" bind:button={moreButton}>
          {#snippet trigger()}<Ellipsis />{/snippet}
        </MenuButton>
      {:else}
        <!-- Editing: one status, then Add a note, Cancel, Link, Source and
             Done, the one ink button. Done saves what changed and goes back
             to reading; ⌘S saves and keeps editing. Cancel, Link and Source
             say their names, and Done its key, only where the bar has room;
             on a phone Add a note is its icon, and the note a row of its own
             under the bar. -->
        <span class="faint small hint wide-only">
          {#if saving}Saving…{:else if session.dirty}Unsaved changes{:else if justSaved}Saved{:else}No changes yet{/if}
        </span>
        {#if noteOpen}
          <span class="note">
            <!-- svelte-ignore a11y_autofocus -->
            <input class="input summary" bind:value={session.summary} placeholder="What changed? (optional)" aria-label="What changed?" autofocus />
          </span>
        {:else}
          <button class="btn bar-btn" aria-label="Add a note" title="Add a note: what changed, kept with the version" onclick={() => (noteOpen = true)}>
            <MessageSquarePlus /> <span class="wide-only" aria-hidden="true">Add a note</span>
          </button>
        {/if}
        <!-- The bar's room runs out on a phone: there, comments are reached
             from the selection toolbar while editing, and from reading. -->
        {#if (canComment || openThreads.length > 0) && roomy.current}
          <button
            class="btn bar-btn"
            aria-expanded={commentsOpen}
            aria-controls="comments-panel"
            aria-label={openThreads.length > 0 ? `Comments, ${openThreads.length} open` : 'Comments'}
            title="Comments"
            onclick={toggleComments}
          ><MessageSquare />{#if openThreads.length > 0} <span class="roomy-only" aria-hidden="true">{openThreads.length}</span>{/if}</button>
        {/if}
        <button class="btn bar-btn" aria-label="Cancel" title="Cancel" onclick={cancelEdit}><X /> <span class="roomy-only" aria-hidden="true">Cancel</span></button>
        <button class="btn bar-btn" onclick={() => editor?.insertLink('button')} aria-label="Link to a page" title="Link to a page ({keyLabel('mod')}K or [[ while writing)">
          <Link /> <span class="roomy-only">Link</span>
        </button>
        <button class="btn bar-btn" aria-pressed={editorAppearance.value === 'source'} onclick={() => editorAppearance.toggle()} aria-label="Source" title="Show the markdown as it is written">
          <FileCode /> <span class="roomy-only">Source</span>
        </button>
        <button class="btn btn-primary" onclick={() => save('leave')} disabled={saving}>
          <Check /> {saving ? 'Saving…' : 'Done'} <kbd class="roomy-only" aria-hidden="true">{keyLabel('mod')}S</kbd>
        </button>
      {/if}
    </div>
  {/if}
{/snippet}

<svelte:head><title>{pageTitle(doc?.title ?? 'Document')}</title></svelte:head>
<!-- Alt+↑ (⌘↑ on a Mac) goes up one level, as on a folder's screen: from a
     page to the folder it is in. Never while writing, where the keys are the
     editor's. -->
<svelte:window
  onbeforeunload={(e) => { if (mode === 'edit' && session.dirty) e.preventDefault(); }}
  onkeydown={(e) => upKey(e, doc && !missing && mode !== 'edit' ? folderHref(doc.space, doc.path) : undefined)}
/>

{#if loading}
  {#if arrivingTitle}
    <!-- Opened from a list's row, which said the title: it stands where the
         page's title will, at once, with the text on its way under it. -->
    <div class="doc">
      <article>
        <header><h1 class="page-title">{arrivingTitle}</h1></header>
        <Loading />
      </article>
    </div>
  {:else}
    <Loading />
  {/if}
{:else if missing && tombstone}
  <div class="empty">
    <h1 class="page-title">{tombstone.title}</h1>
    <p class="muted">
      This document was deleted {relativeTime(tombstone.deleted_at ?? tombstone.updated_at)}. Its history is kept, and you can bring it back as it was.
    </p>
    {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}
    <div class="empty-actions">
      {#if tombstone.access.can_restore}
        <button class="btn btn-primary" onclick={restoreHere}><RotateCcw /> Restore</button>
      {/if}
      <a class="btn" href="/">Back</a>
    </div>
  </div>
{:else if missing}
  <div class="empty">
    <h1 class="page-title">Not found</h1>
    <!-- Deliberately ambiguous: the API cannot distinguish "absent" from
         "private to someone else", and neither should this page. -->
    <p class="muted">
      There is no document at <code>{address}</code> that you can see. It may not exist, or it may
      be private to someone else.
    </p>
    <a class="btn" href="/">Back</a>
  </div>
{:else if error}
  <p class="notice notice-error" role="alert">{error}</p>
{:else if doc}
  <!-- The article at its reading measure, the same width as every other
       page, so nothing shifts from one page to the next -- nor when editing
       starts, since the text is written where it is read. The outline
       floats at the window's edge. -->
  <div class="doc" class:full={fullWidth && roomy.current} class:outlined={showToc && wide.current && !commentsOpen} class:commenting={commentsOpen && wide.current} class:editing={mode === 'edit'} class:noting={mode === 'edit' && noteOpen}>
    <article bind:this={articleEl} onpointerenter={preloadForWriter}>
      <header>

        {#if mode === 'edit'}
          <!-- The title is edited where it stands, as the heading it is: a
               field that wraps as the heading does and grows a line at a
               time, so a long title keeps its lines and nothing under it
               moves when editing starts. It stays one paragraph: Enter adds
               no line, and a pasted break becomes a space. -->
          <textarea
            class="title-input"
            {lang}
            rows="1"
            bind:value={session.title}
            use:fitTitle
            aria-label="Title"
            placeholder="Title"
            onkeydown={(e) => { if (e.key === 'Enter' && !e.isComposing) e.preventDefault(); }}
            oninput={(e) => {
              const el = e.currentTarget;
              if (/[\r\n]/.test(el.value)) session.title = el.value.replace(/\s*[\r\n]+\s*/g, ' ');
            }}
          ></textarea>
        {:else}
          <h1 class="page-title" {lang}>{doc.title}</h1>
        {/if}

        {#if mode === 'edit'}
          <!-- Where the tags are when reading, and as tall: editing moves
               nothing on the page. -->
          <div class="props">
            <TagInput bind:tags={session.tags} inline />
            <select class="status-select" aria-label="Status" bind:value={session.status} title="Drafts and archived documents are left out of search unless asked for.">
              <option value="active">Active</option>
              <option value="draft">Draft</option>
              <option value="archived">Archived</option>
            </select>
          </div>
        {:else}
          <!-- One row of what the page is: its address, which an agent names it
               by (a click copies it), its status if not active, its tags, and
               how many pages link here. -->
          <div class="meta">
            <button class="addr-copy" type="button" aria-label="Copy the address {doc.address}" title="Copy the address, to give an agent" onclick={() => copyText(doc!.address, `Copied ${doc!.address}`)}>
              <Copy class="addr-icon" aria-hidden="true" />
              <span class="addr">{doc.address}</span>
            </button>
            {#if !asAi && aiWriters.length > 0}
              <StrandCard writers={aiWriters} me={signedIn.user?.id} bind:open={strandsOpen} onsee={seeChange} />
            {/if}
            {#if doc.status !== 'active'}
              <span class="tag status" title="Drafts and archived documents are left out of search unless asked for.">{doc.status}</span>
            {/if}
            {#each doc.tags as tag (tag)}
              <a class="tag" style:--tag-bg={tagColor(tag)} href="/browse?space={doc.space}&tags={encodeURIComponent(tag)}">{tag}</a>
            {/each}
            {#if backlinks.length > 0}
              <button class="link-btn linked small" type="button" onclick={showBacklinks}>Linked from {backlinks.length} {backlinks.length === 1 ? 'page' : 'pages'}</button>
            {/if}
          </div>
          {#if doc.space === 'wiki' && !asAi}
            <CheckLine document={doc} {powers} oncheck={() => openCheck('check')} onclear={clearCheck} />
          {/if}
        {/if}


        {#if doc.quarantine}
          <p class="notice notice-error small" role="status">
            Your organization's managers quarantined this document {relativeTime(doc.quarantine.at)}: {doc.quarantine.reason}.
            Only you can see it, and it can't be shared until they release it.
          </p>
        {/if}


        {#if doc.space === 'raw' && mode === 'read'}
          <div class="raw-note" role="note">
            <Info aria-hidden="true" />
            <p>
              Source material is kept exactly as it arrived and is never edited. Write what you conclude from it
              in Wiki, linked back to it; to correct it, add a new version.
            </p>
            <a class="btn bar-btn small" href="/new?{new URLSearchParams({ from: doc.address })}"><FilePen /> Write a wiki page from this</a>
          </div>
          {#if doc.recording}
            <RecordingPanel recording={doc.recording} title={doc.title} frontmatter={doc.frontmatter}
              canShare={doc.access.can_share} bind:naming={namingSpeaker} onchange={refresh} />
          {/if}
        {/if}
      </header>

      {#if staleDraft && mode === 'read'}
        <p class="notice small" role="status">
          You have an unsaved draft from {relativeTime(staleDraft.savedAt)}, written against v{staleDraft.version}; this is now v{doc.version}.
          <button class="btn small" onclick={openStaleDraft}>Open in editor</button>
          <button class="btn small" onclick={discardDraft}>Discard</button>
        </p>
      {/if}
      {#if session.restored && mode === 'edit' && !conflict}
        <p class="notice small" role="status">
          Draft from {relativeTime(session.restored)} restored{#if incoming?.kind === 'draft'}, and merged with what was saved since v{incoming.version}{/if}.
          <button class="btn small" onclick={discardDraft}>Discard draft</button>
        </p>
      {/if}
      {#if incoming && mode === 'edit' && !conflict}
        {#if incoming.kind === 'clash'}
          <p class="notice notice-warn small" role="status">
            {incoming.who} saved v{incoming.version} while you were writing, and changed some of the same lines you did.
            <button class="btn small" onclick={compareIncoming}>Compare</button>
          </p>
        {:else if incoming.kind === 'gone'}
          <p class="notice notice-error small" role="alert">
            This page was deleted, or is no longer shared with you, so it can’t be saved. Your text is still here, and kept as a draft on this device.
          </p>
        {:else if incoming.kind !== 'draft'}
          <p class="notice small" role="status">
            {incoming.who} saved v{incoming.version} while you were editing{#if incoming.kind === 'merged'}. Their changes are in your text now, beside yours{:else}, and that is what you are editing now{/if}.
            <button class="btn small" onclick={() => (incoming = null)}>OK</button>
          </p>
        {/if}
      {/if}

      {#if saveError}
        <p class="notice notice-error" role="alert">{saveError}</p>
      {/if}
      {#if conflict && mode === 'edit'}
        {#key conflict.latest.version}
          <ConflictPanel
            latest={conflict.latest}
            mine={{ title: session.title, content: session.content }}
            busy={saving}
            onoverwrite={overwrite}
            onreload={reloadTheirs}
            oncancel={() => (conflict = null)}
          />
        {/key}
      {/if}

      {#if panel === 'history' && doc}
        <HistoryPanel document={doc} canRevert={mode === 'read' && doc.access.can_write} show={activityAt} onclose={closePanel} onrevert={revert} />
      {:else if panel === 'related' && doc}
        <RelatedPanel document={doc} onclose={closePanel} onlinked={refresh} />
      {:else if panel === 'suggestions' && mode === 'read' && waiting.length > 0}
        <SuggestedChangesPanel suggestions={waiting} onclose={closePanel} ondecided={changeDecided} />
      {/if}

      <div {lang} class="text">
      {#if mode === 'read' && !asAi && strandsOpen && strands.length > 0}
        <div class="strands"><StrandBands runs={strands} /></div>
      {/if}
      {#if mode === 'edit'}
        <Editor
          bind:this={editor}
          bind:value={session.content}
          label="Document content"
          onsave={() => save('stay')}
          oncancel={leaveEdit}
          onfollow={(href) => goto(href)}
          linkFrom={doc.address}
          anchor={entry}
          toolbar={false}
          title={session.title}
          uploadTo={doc.id}
          comments={editorComments}
          activeComment={activeThread}
          oncomment={canComment ? commentInEditor : undefined}
          onask={(text) => chat.askAbout(text)}
          oncommentclick={showThread}
          oncommentsplaced={(ids) => (detachedHere = new Set(ids))}
        />
        {#if stash}
          <details class="stash">
            <summary class="small muted">Your unsaved text from {relativeTime(stash.savedAt)}</summary>
            <pre>{stash.content}</pre>
            <div class="stash-actions">
              <button class="btn small" onclick={() => navigator.clipboard.writeText(stash!.content).then(() => toast.success('Copied'))}>Copy</button>
              <button class="btn small" onclick={forgetStash}>Forget</button>
            </div>
          </details>
        {/if}
      {:else if asAi}
        <div class="ai-banner as-ai" role="status">
          <span class="ai-dot" aria-hidden="true"></span>
          <p>
            {#if viewAs.agent}
              This is what {viewAs.agent.name} receives when it reads this page.
            {:else}
              This is what Claude, ChatGPT and your other AI tools receive when they read this page for you.
            {/if}
          </p>
          <button class="btn btn-outline" onclick={leaveAsAi}>Back to the page</button>
        </div>
        {#if asAiError}
          <p class="notice notice-error" role="alert">{asAiError}</p>
        {:else if asAiParts}
          <pre class="asai"><span class="hd">{#each asAiParts.lines as line, i (i)}{#if i > 0}{'\n'}{/if}{#if line.key}<span class="k">{line.key}</span>{/if}{line.value}{/each}</span>{'\n\n'}{asAiParts.body}</pre>
        {:else}
          <Loading />
        {/if}
      {:else if rendered}
        <!-- The page's frontmatter, a row a key (adr/0049), where the editor
             draws it too: at the top of the text, so editing moves nothing. -->
        <Properties frontmatter={doc.frontmatter} space={doc.space} address={doc.address} />
        <div class="prose" class:editable={clickToEdit} bind:this={proseEl}>{@html rendered.html}</div>
        {#if mode === 'read' && kept && Object.keys(kept.state).length > 0}
          <KeptState {kept} onForget={kept.editable && !viewAs.agent ? forgetKept : undefined} />
        {/if}
      {/if}
      </div>

      {#if mode === 'read'}
        {#if backlinks.length > 0}
          <footer id="backlinks" tabindex="-1">
            <h2>Linked from</h2>
            <ul>
              {#each backlinks as link (link.document.id)}
                <li>
                  <a href={docHref(link.document.address)}>{link.document.title}</a>
                  {#if stateLabel[link.state]}
                    <span class="faint small">— {stateLabel[link.state]}</span>
                  {/if}
                </li>
              {/each}
            </ul>
            <p class="faint small">Only documents you can read are listed.</p>
          </footer>
        {:else if backlinksError}
          <p class="faint small backlinks-error">Could not load what links here: {backlinksError}</p>
        {/if}
      {/if}
    </article>

    {#if showToc && rendered && !(commentsOpen && wide.current)}<Toc headings={rendered.headings} />{/if}
    {#if commentsOpen && doc}
      <aside class="comments-side" class:docked={wide.current}>
        <CommentsPanel
          docId={doc.id}
          {threads}
          {canComment}
          draft={commentDraft}
          active={activeThread}
          {showResolved}
          {resolvedCount}
          detachedHere={mode === 'edit' ? detachedHere : new Set<string>()}
          onclose={toggleComments}
          onselect={showThread}
          onchanged={commentsChanged}
          ondraftdone={() => (commentDraft = null)}
          onwholepage={commentOnPage}
          ontoggleresolved={() => (showResolved = !showResolved)}
        />
      </aside>
    {/if}
    {#if selectionOffer && mode === 'read'}
      <div class="comment-offer" style="left: {selectionOffer.x}px; top: {selectionOffer.y}px">
        <button class="btn small" onmousedown={(e) => e.preventDefault()} onclick={commentOnSelection}><MessageSquarePlus /> Comment</button>
        <button class="btn small ask" onmousedown={(e) => e.preventDefault()} onclick={askOnSelection}><Sparkles /> Ask about this</button>
      </div>
    {/if}
  </div>
  <dialog class="info" bind:this={infoDialog} aria-labelledby="info-title" onclick={(e) => { if (e.target === infoDialog) infoDialog?.close(); }}>
    <div class="info-body">
      <h2 id="info-title">Page info</h2>
      <dl>
        {#if doc.creator}<dt>Created</dt><dd>{shortDate(doc.created_at)} by {doc.creator.name}</dd>{/if}
        <dt>Edited</dt><dd>{relativeTime(doc.updated_at)}, version {doc.version}</dd>
        <dt>Address</dt><dd class="addr">{doc.address}</dd>
        <dt>Document ID</dt><dd><code>{doc.id}</code></dd>
        {#each details as [key, value] (key)}
          {@const shown = showValue(value, doc.address)}
          <dt>{key}</dt>{#if 'html' in shown}<dd class="linked">{@html shown.html}</dd>{:else}<dd>{shown.text}</dd>{/if}
        {/each}
      </dl>
      <div class="info-actions">
        <button class="btn" onclick={() => copyText(doc!.id, 'Document ID copied')}><Copy /> Copy document ID</button>
        <button class="btn btn-primary" onclick={() => infoDialog?.close()}>Close</button>
      </div>
    </div>
  </dialog>
  {#if doc.access.can_move}
    <MoveDialog document={doc} bind:open={moveOpen} {onmoved} />
  {/if}
  {#if doc.space === 'wiki'}
    <CheckDialog document={doc} mode={checkMode} bind:open={checkOpen} onmarked={(c) => onmarked(c)} />
  {/if}
  {#if doc.access.can_share}
    <ShareDialog document={doc} bind:open={shareOpen} anchor={shareButton} onchanged={refresh} />
  {/if}
{/if}

<style>
  /* A flex item of the layout's main: without min-width 0, a long address
     (in mono, unbroken) would widen the page past a phone's window. */
  .doc { max-width: var(--measure); min-width: 0; }
  /* Full width: the measure is the column's, for the text and all in it;
     clear of the outline at the window's edge. */
  .doc.full { --measure: 100%; max-width: none; }
  .doc.full.outlined { padding-right: 40px; }
  /* Comments beside the text (adr/0048): docked at the window's right edge
     on a wide window, the text kept clear of them; below the text on a
     narrow one. */
  .doc.commenting { max-width: calc(var(--measure) + 360px); padding-right: 360px; }
  .doc.commenting.full { max-width: none; }
  .comments-side.docked {
    position: fixed; right: 0; top: var(--topbar-h); bottom: 0; width: 340px; z-index: 5;
    overflow-y: auto; border-left: 1px solid var(--border); background: var(--bg);
  }
  .comments-side:not(.docked) { margin-top: var(--space-6); border-top: 1px solid var(--border); }
  .comment-offer {
    position: fixed; z-index: 20; transform: translate(-50%, calc(-100% - 8px));
    display: flex; gap: 2px; padding: 2px; border-radius: var(--radius);
    background: var(--bg-raised); box-shadow: var(--shadow-md);
  }
  .comment-offer .ask :global(svg) { color: var(--strand); }
  article { min-width: 0; }

  .empty { max-width: var(--measure); display: flex; flex-direction: column; gap: var(--space-4); align-items: flex-start; }
  .empty-actions { display: flex; gap: var(--space-2); }

  header { display: flex; flex-direction: column; gap: var(--space-3); margin-bottom: var(--space-6); }
  /* The title while editing: the heading, with a cursor in it. */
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
  /* As tall as its lines, never a scrollbar or a handle; it wraps where the
     heading does. */
  textarea.title-input { display: block; resize: none; overflow: hidden; white-space: pre-wrap; overflow-wrap: break-word; }
  header .page-title { overflow-wrap: break-word; }
  .title-input:focus-visible { outline: 2px solid var(--focus); outline-offset: 4px; border-radius: 2px; }
  .title-input:lang(ka) { font-weight: 600; line-height: 1.3; letter-spacing: 0; }
  .title-input::placeholder { color: var(--text-faint); }
  .props { display: flex; gap: var(--space-3); align-items: center; flex-wrap: wrap; min-height: 1.6rem; }
  /* One row at any width, as the row it stands for while reading is: on a
     phone the tags field narrows rather than push Status onto a second line. */
  .props :global(.tags) { flex: 1 1 0; min-width: 0; }
  .status-select {
    font-size: var(--step--1);
    padding: 0.05rem 0.3rem;
    border: 1px solid var(--border);
    border-radius: var(--radius);
    background: var(--bg-raised);
    color: var(--text-muted);
  }
  /* As tall as the row that takes its place while editing (.props). */
  .meta { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; min-height: 1.6rem; }
  /* The address: 13px mono, faint; a click copies it. Its copy icon takes no
     room at rest: on hover it hangs to the left, as a heading's anchor does,
     and the fill runs from it to the address's end. */
  .addr-copy {
    position: relative; display: inline-flex; align-items: center;
    padding: 2px 4px; margin-left: -4px; border: 0; border-radius: var(--radius-sm);
    background: transparent; color: var(--text-faint); font: inherit; cursor: pointer;
  }
  .addr-copy .addr { font-size: var(--step--1); }
  .addr-copy :global(.addr-icon) { position: absolute; left: -19px; top: 50%; translate: 0 -50%; width: 14px; height: 14px; opacity: 0; transition: opacity 0.1s; }
  .addr-copy::before { content: ''; position: absolute; inset: 0 0 0 -22px; border-radius: var(--radius-sm); background: var(--bg-hover); opacity: 0; transition: opacity 0.1s; z-index: -1; }
  .addr-copy:is(:hover, :focus-visible) { color: var(--text-muted); }
  .addr-copy:is(:hover, :focus-visible) :global(.addr-icon), .addr-copy:is(:hover, :focus-visible)::before { opacity: 1; }
  @media (max-width: 599.98px) { .addr-copy :global(.addr-icon), .addr-copy::before { display: none; } }
  .linked { color: var(--text-muted); }
  /* "Updated …" in the bar: faint, and only where there is room. */
  .actions .edited { color: var(--text-faint); font-size: var(--step--1); text-decoration: none; margin: 0 var(--space-2); white-space: nowrap; }
  .actions .edited:hover { color: var(--text); }
  @media (max-width: 1099.98px) { .actions .edited { display: none; } }
  footer:focus { outline: none; }
  /* Page info, from More. */
  dialog.info { width: min(30rem, calc(100vw - 2rem)); }
  .info-body { display: flex; flex-direction: column; gap: var(--space-4); padding: var(--space-5); }
  .info-body h2 { font-size: var(--step-1); }
  .info-body dl { display: grid; grid-template-columns: max-content 1fr; gap: var(--space-2) var(--space-4); margin: 0; font-size: var(--step-0); }
  .info-body dt { color: var(--text-muted); }
  .info-body dd { margin: 0; overflow-wrap: anywhere; }
  .info-body dd.linked :global(a) { color: var(--accent); }
  .info-actions { display: flex; justify-content: flex-end; gap: var(--space-2); }
  .status { text-transform: capitalize; }
  /* In the top bar: quiet buttons, one row whatever the width. */
  .actions { display: flex; gap: 2px; align-items: center; flex-wrap: nowrap; min-width: 0; }
  .actions > :global(.btn), .actions > :global(.icon-btn) { flex: none; }
  /* The bar's own buttons are quiet; Share and Edit, the two a page is
     opened for, keep a button's edge. */
  .actions :global(.bar-btn) { border-color: transparent; background: transparent; box-shadow: none; padding: 0 7px; }
  .actions :global(.bar-btn:hover:not(:disabled)) { background: var(--bg-hover); }
  .actions :global(.bar-btn[aria-pressed="true"]) { background: var(--bg-active); }
  .actions .btn-primary { margin-left: var(--space-1); }
  .actions .btn-primary kbd { margin-left: 2px; border-color: color-mix(in srgb, var(--on-accent) 35%, transparent); background: transparent; color: inherit; font-size: var(--step--2); }
  .actions .hint { margin-right: var(--space-2); }
  .link-btn {
    border: 0; padding: 0; background: none; font: inherit; color: inherit; cursor: pointer;
    text-decoration: underline; text-decoration-color: var(--border-strong); text-underline-offset: 2px;
  }
  .link-btn:hover { color: var(--text); text-decoration-color: currentColor; }
  .note { display: contents; }
  /* The note is what gives when the bar is short of room: 18rem where there
     is room, never under 9rem. */
  .summary { max-width: 18rem; min-width: 9rem; }
  .hint { white-space: nowrap; }
  /* The editing bar keeps to one row in the window at every width. Below
     1100px -- where "Updated" and "As AI reads it" go too, and the bar
     beside the sidebar is under 860px -- Cancel, Link and Source are their
     icons (each named, with a tooltip) and Done has no ⌘S. On a phone the
     status goes as well, and Add a note is its icon, as reading's labels
     are. */
  @media (max-width: 1099.98px) {
    .roomy-only { display: none; }
  }
  @media (max-width: 600px) {
    .wide-only { display: none; }
    /* The note, open, is a row of its own under the bar, as tall as the
       bar and going with it as the page scrolls; the page moves down to
       make room for it. The same field as on a wider screen, so turning the
       phone keeps what is typed and where the cursor is. */
    .note {
      display: flex; align-items: center;
      position: absolute; top: 100%; left: 0; right: 0;
      height: var(--topbar-h); padding: 0 var(--space-2);
      background: var(--bg); box-shadow: 0 1px 0 var(--border);
    }
    .note .summary { max-width: none; }
    .doc.noting { padding-top: var(--topbar-h); }
  }
  .notice .btn { margin-left: var(--space-2); }
  /* Raw's note: a gray callout, the button in it quiet. */
  .raw-note {
    display: grid; grid-template-columns: 22px 1fr; gap: 4px var(--space-2); align-items: start;
    padding: 12px 16px 12px 12px; border: 1px solid transparent; border-radius: var(--radius-lg);
    background: var(--c-gray-bg); font-size: var(--step-0);
  }
  .raw-note > :global(svg.lucide) { width: 18px; height: 18px; margin-top: 1px; color: var(--text-muted); }
  .raw-note p { margin: 0; }
  .raw-note .btn { grid-column: 2; justify-self: start; margin: 2px 0 0 -8px; }
  .raw-note :global(.bar-btn) { border-color: transparent; background: transparent; box-shadow: none; }
  .raw-note :global(.bar-btn:hover) { background: var(--bg-hover); }

  /* The text, and behind it the AI's runs while tinted, placed from its top. */
  .text { position: relative; isolation: isolate; }
  .strands { position: absolute; inset: 0; pointer-events: none; }

  /* As AI reads it: the header and the markdown as an AI tool receives
     them, in mono on the code fill; the header's keys faint. */
  .as-ai { margin-bottom: 20px; }
  .asai {
    margin: 0;
    padding: 16px;
    border-radius: var(--radius-lg);
    background: var(--bg-code);
    color: var(--text);
    font-size: var(--step-0);
    line-height: 1.6;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .asai .hd { color: var(--text-muted); }
  .asai .k { color: var(--text-faint); }

  /* Pages one can edit say so under the pointer: the text takes a click. */
  .prose.editable { cursor: text; }
  /* A transcript's speaker, to whoever may say who it is (adr/0067). */
  .prose :global(strong.speaker-name) {
    cursor: pointer; border-radius: var(--radius-sm);
    text-decoration: underline dotted var(--border-strong); text-underline-offset: 0.2em;
  }
  .prose :global(strong.speaker-name:hover) { text-decoration-color: currentColor; background: var(--bg-code); }
  .prose :global(strong.speaker-name:focus-visible) { outline: 2px solid var(--accent); outline-offset: 2px; }
  .prose.editable :global(a), .prose.editable :global(summary), .prose.editable :global(input) { cursor: pointer; }

  .stash { margin-top: var(--space-4); }
  .stash summary { cursor: pointer; }
  .stash pre { margin: var(--space-2) 0; padding: var(--space-3); background: var(--bg-code); border: 1px solid var(--border); border-radius: var(--radius); white-space: pre-wrap; font-size: var(--step--1); max-height: 20rem; overflow: auto; }
  .stash-actions { display: flex; gap: var(--space-2); }


  footer { margin-top: var(--space-7); padding-top: var(--space-4); border-top: 1px solid var(--border); }
  footer h2 { font-size: var(--step--2); font-weight: 500; color: var(--text-faint); margin-bottom: var(--space-3); }
  footer ul { list-style: none; margin: 0 0 var(--space-3); padding: 0; display: flex; flex-direction: column; gap: var(--space-2); }
  .backlinks-error { margin-top: var(--space-7); }
</style>
