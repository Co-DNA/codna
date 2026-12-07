<script lang="ts">
  import { pageTitle } from '$lib/title';
  import { docHref, parseAddress } from '$lib/address';
  import type { Component } from 'svelte';
  import Bell from '@lucide/svelte/icons/bell';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import ClockAlert from '@lucide/svelte/icons/clock-alert';
  import CircleQuestionMark from '@lucide/svelte/icons/circle-question-mark';
  import Link2 from '@lucide/svelte/icons/link-2';
  import Link2Off from '@lucide/svelte/icons/link-2-off';
  import Plug from '@lucide/svelte/icons/plug';
  import Shield from '@lucide/svelte/icons/shield';
  import Workflow from '@lucide/svelte/icons/workflow';
  import X from '@lucide/svelte/icons/x';
  import { api } from '$lib/api';
  import EditSuggestionCard from '$lib/EditSuggestionCard.svelte';
  import KeeperProposalCard from '$lib/KeeperProposalCard.svelte';
  import QuestionRow from '$lib/QuestionRow.svelte';
  import EmptyState from '$lib/EmptyState.svelte';
  import { inbox } from '$lib/inbox.svelte';
  import { listKeys } from '$lib/listKeys';
  import { live } from '$lib/live';
  import Loading from '$lib/Loading.svelte';
  import PageHeader from '$lib/PageHeader.svelte';
  import Segmented from '$lib/Segmented.svelte';
  import { usePagebar } from '$lib/pagebar.svelte';
  import { initialsOf } from '$lib/sharing';
  import { relativeTime } from '$lib/time';
  import { plannedFor } from '$lib/recordings';
  import { toast } from '$lib/toast.svelte';
  import { tree } from '$lib/tree.svelte';
  import type { AiWeekTool, EditSuggestion, KeeperProposal, KeeperState, LinkDecision, LinkSuggestion, Notification, Question } from '$lib/types';

  // What is waiting on this person, and only what is: a section with nothing
  // in it is not shown, and when there is nothing at all, the page says so
  // once. What waits for an answer comes first -- questions put to them,
  // changes an AI suggested, links proposed, links to check -- then the
  // questions they asked that still wait, then the news. Each is a row: whose
  // doing it is, one sentence, the time, and its actions on hover; a row
  // with more to it opens.

  let decisions = $state<LinkDecision[]>([]);
  let suggestions = $state<LinkSuggestion[]>([]);
  let changes = $state<EditSuggestion[]>([]);
  // Questions put to this person that wait for their answer, and the ones
  // they asked that wait for someone's (adr/0045).
  let questions = $state<Question[]>([]);
  let askedQuestions = $state<Question[]>([]);
  // Changes the keeper proposed from this person's own raw pages, which only
  // they see until they decide (adr/0063).
  let proposals = $state<KeeperProposal[]>([]);
  let notifications = $state<Notification[]>([]);
  let loading = $state(true);
  let error = $state<string | null>(null);
  let busy = $state<string | null>(null);

  // Only the latest fetch is shown, and none that was out while the page
  // changed its lists itself: what was just answered or dismissed would come
  // back until the next look.
  let asked = 0;
  let edits = 0;

  async function load(counts = true) {
    const mine = ++asked;
    const since = edits;
    const [d, s, c, n, q, a, k] = await Promise.all([
      api.decisions(), api.linkSuggestions(), api.editSuggestions(), api.notifications(),
      // An older server has no questions: the inbox stands without them.
      api.questions('for_me', 'waiting').catch(() => ({ questions: [] as Question[] })),
      api.questions('asked', 'waiting').catch(() => ({ questions: [] as Question[] })),
      // Nor a keeper, where the chat is not set up.
      api.keeper().catch(() => ({ proposals: [] as KeeperProposal[] })),
    ]);
    if (mine !== asked || since !== edits) return;
    proposals = k.proposals;
    decisions = d.decisions;
    suggestions = s.suggestions;
    changes = c.suggestions;
    questions = q.questions;
    askedQuestions = a.questions;
    // Decisions are shown as questions, with their answers; their
    // notifications would only say the same thing again.
    notifications = n.notifications.filter((x) => !x.requires_decision && x.status !== 'resolved');
    if (counts) void inbox.refresh();
  }

  $effect(() => {
    load()
      .catch((err) => (error = err instanceof Error ? err.message : String(err)))
      .finally(() => (loading = false));
  });

  // Your AI tools this week (docs/adr/0033): what each read and edited for
  // you. Asked for beside the rest; a failure leaves it out, never the inbox.
  let aiWeek = $state<AiWeekTool[]>([]);
  $effect(() => {
    api.aiWeek().then((r) => (aiWeek = r.tools)).catch(() => (aiWeek = []));
  });
  const pages = (n: number) => (n === 1 ? '1 page' : `${n} pages`);
  /** "Your Claude read 14 pages and edited 2." */
  function weekWords(t: AiWeekTool): string {
    const tool = t.tool === 'an AI tool' ? 'AI tool' : t.tool;
    const did = [t.read.length ? `read ${pages(t.read.length)}` : '', t.edited.length ? `edited ${pages(t.edited.length)}` : ''].filter(Boolean);
    return `Your ${tool} ${did.join(' and ')}.`;
  }

  // Something new for this person while the inbox is open (lib/live.ts):
  // fetched again in place, without the loading state. Not while an answer
  // is on its way, which brings the lists back itself; and the badge is the
  // layout's to refresh.
  $effect(() =>
    live.subscribe(() => {
      if (!busy) void load(false).catch(() => {});
    }),
  );

  const unread = $derived(notifications.filter((n) => n.status === 'unread'));
  const nothing = $derived(
    decisions.length + suggestions.length + changes.length + questions.length + askedQuestions.length + notifications.length + proposals.length === 0,
  );

  /** What the page shows: everything, the edits an AI suggested, or what was
   *  shared with this person. */
  type Filter = 'all' | 'questions' | 'edits' | 'shared';
  let filter = $state<Filter>('all');
  const FILTERS: { value: Filter; label: string }[] = [
    { value: 'all', label: 'All' },
    { value: 'questions', label: 'Questions' },
    { value: 'edits', label: 'Suggested edits' },
    { value: 'shared', label: 'Shared with you' },
  ];
  const SHARED = new Set(['access.granted', 'access.reshared', 'connection.shared', 'agent.askable']);
  const shownQuestions = $derived(filter === 'all' || filter === 'questions' ? questions : []);
  const shownAsked = $derived(filter === 'all' || filter === 'questions' ? askedQuestions : []);
  const shownChanges = $derived(filter === 'all' || filter === 'edits' ? changes : []);
  const shownProposals = $derived(filter === 'all' || filter === 'edits' ? proposals : []);
  const shownSuggestions = $derived(filter === 'all' ? suggestions : []);
  const shownDecisions = $derived(filter === 'all' ? decisions : []);
  const shownNews = $derived(
    filter === 'edits'
      ? []
      : filter === 'questions'
        ? notifications.filter((n) => n.type.startsWith('question.'))
        : filter === 'shared'
          ? notifications.filter((n) => SHARED.has(n.type))
          : notifications,
  );
  const waiting = $derived(shownQuestions.length + shownChanges.length + shownSuggestions.length + shownDecisions.length);

  /** The rows opened by their toggle, by id. The first change waiting is
   *  open when the page comes, so the first thing read is a change. */
  let opened = $state<Record<string, boolean>>({});

  usePagebar({ actions: barActions });

  async function answer(d: LinkDecision, how: 'update' | 'keep' | 'drop') {
    busy = d.link_id;
    error = null;
    try {
      if (how === 'update') await api.updateLink(d.link_id);
      else if (how === 'keep') await api.keepLink(d.link_id);
      else await api.dropLink(d.link_id);
      toast.success({ update: 'Link updated', keep: 'Link kept as written', drop: 'Link removed, words kept' }[how]);
      await load();
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      busy = null;
    }
  }

  // Anyone who is asked about a link to a deleted page could read that page,
  // which is who may restore it -- so the answer can be given right here. The
  // links to it turn back into ordinary links a moment later, in the
  // background; the cards for it go now rather than linger until then.
  async function restore(d: LinkDecision) {
    busy = d.link_id;
    error = null;
    try {
      await api.restore(d.target.id);
      const gone = decisions.filter((x) => x.target.id === d.target.id).length;
      decisions = decisions.filter((x) => x.target.id !== d.target.id);
      edits++;
      inbox.decisions = Math.max(0, inbox.decisions - gone);
      const space = parseAddress(d.target.address)?.space;
      if (space) tree.invalidate(space);
      toast.success(`Restored “${d.target.title}”`);
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      busy = null;
    }
  }

  async function decide(s: LinkSuggestion, accept: boolean) {
    busy = s.id;
    error = null;
    try {
      if (accept) await api.acceptSuggestion(s.id);
      else await api.rejectSuggestion(s.id);
      toast.success(accept ? 'Link added' : 'Suggestion dismissed');
      await load();
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      busy = null;
    }
  }

  // A proposal settled leaves at once; what is still held comes back with
  // the answer. One sent on to a page this person edits waits for them next.
  async function proposalDecided(state: KeeperState) {
    proposals = state.proposals;
    edits++;
    await load().catch(() => {});
  }

  // A decided change leaves at once; the lists are then asked again, since
  // accepting one can make another on the same page stop applying.
  async function decided(c: EditSuggestion) {
    changes = changes.filter((x) => x.id !== c.id);
    edits++;
    inbox.changes = Math.max(0, inbox.changes - 1);
    await load().catch(() => {});
  }

  function describe(n: Notification): string {
    const count = n.payload?.count;
    const by = n.payload?.shared_by ? `${n.payload.shared_by} gave you` : 'You were given';
    switch (n.type) {
      case 'access.granted':
        return count ? `${by} access to ${count} document${count === 1 ? '' : 's'}` : `${by} access to a document`;
      // Somebody who can edit your page shared it. You are told because who
      // can see what you wrote changed without you (adr/0020).
      case 'access.reshared': {
        const who = n.payload?.shared_by_name || n.payload?.shared_by || 'Someone';
        const what = count && count > 1 ? `${count} of your pages` : 'your page';
        const to =
          n.payload?.shared_with === 'group:everyone'
            ? 'everyone here'
            : n.payload?.shared_with_name || n.payload?.shared_with || 'someone';
        return `${who} shared ${what} with ${to}, to ${n.payload?.permission === 'write' ? 'edit' : 'read'}`;
      }
      // An automation's message is the whole point of the notification; the
      // type name alone ("automation message") told the reader nothing.
      case 'automation.message':
        return `${n.payload?.automation ?? 'An automation'}: ${n.payload?.message ?? ''}`;
      case 'automation.disabled':
        return n.payload?.message ?? 'An automation was switched off after repeated failures';
      // What the organization's managers did that concerns you. You are told
      // because each of these changes what you can read or how you sign in.
      case 'group.added':
        return `You were added to ${n.payload?.group?.name ?? 'a group'}: you can now read what is shared with it`;
      case 'group.removed':
        return `You were taken out of ${n.payload?.group?.name ?? 'a group'}`;
      // An agent answers whoever talks to it from what its responsible people
      // gave it: being one of them is a responsibility, so it is announced.
      case 'agent.responsible_added':
        return `You now answer for ${n.payload?.agent?.name ?? 'an agent account'}: you decide what it knows, by sharing pages with it`;
      case 'agent.responsible_removed':
        return `You no longer answer for ${n.payload?.agent?.name ?? 'an agent account'}`;
      case 'account.password_reset':
        return "Your password was set by your organization's managers, and you were signed out everywhere. If you did not ask for this, tell them";
      case 'documents.transferred': {
        const docs = n.payload?.documents ?? 0;
        const autos = n.payload?.automations ?? 0;
        const from = n.payload?.from?.name ?? 'someone who left';
        const conns = n.payload?.connections ?? 0;
        const parts = [
          docs ? `${docs} document${docs === 1 ? '' : 's'}` : '',
          autos ? `${autos} automation${autos === 1 ? '' : 's'}, switched off until you switch them on` : '',
          conns ? `${conns} connection${conns === 1 ? '' : 's'}, switched off too` : '',
        ].filter(Boolean);
        return `You now own ${parts.join(' and ') || 'what'} ${from} had`;
      }
      case 'document.quarantined':
        return `Your organization's managers quarantined ${n.payload?.document?.title ?? 'a document'}: ${n.payload?.reason ?? ''}. Only you can see it until they release it`;
      case 'document.released':
        return n.payload?.restore_sharing
          ? `${n.payload?.document?.title ?? 'A document'} is out of quarantine, and shared again as it was`
          : `${n.payload?.document?.title ?? 'A document'} is out of quarantine; it is shared with nobody until you share it`;
      case 'meeting.invite': {
        const invited = `${n.payload?.invited_by?.name ?? 'Someone'} invited you to the meeting ${n.payload?.document?.title ?? ''}`.trim();
        // A planned meeting's invitation says when, in the reader's own time.
        // Moved since: the new time, said as news.
        if (n.payload?.starts_at && n.payload?.moved) return `${invited}, moved to ${plannedFor(new Date(n.payload.starts_at))}`;
        return n.payload?.starts_at ? `${invited}, ${plannedFor(new Date(n.payload.starts_at))}` : invited;
      }
      case 'document.access_revoked':
        return `Your organization's managers took away ${n.payload?.removed === 1 ? 'a share' : `${n.payload?.removed ?? ''} shares`} of ${n.payload?.document?.title ?? 'a document'}`;
      // Someone let you, or a group of yours, use a connection of theirs in
      // your scripts, or stopped (adr/0025).
      case 'connection.shared': {
        const who = n.payload?.by?.name || n.payload?.by?.email || 'Someone';
        const via = n.payload?.with?.type === 'group' ? ` (through ${n.payload?.with?.name ?? 'a group'})` : '';
        // To see its data only (adr/0038): the pages holding it open for them.
        if (n.payload?.permission === 'see') {
          return `${who} let you see the data of the connection ${n.payload?.connection?.name ?? ''}${via}: the pages it is written into, such as dashboards, open for you`;
        }
        return `${who} let you use the connection ${n.payload?.connection?.name ?? ''}${via}: your scripts name it ${n.payload?.ref ?? ''}`;
      }
      // A Teams recording of yours was shared with the people invited to
      // the meeting (adr/0066). You are told because who can read your page
      // changed without you.
      case 'teams.recording_shared': {
        const people: { name?: string; email?: string }[] = n.payload?.people ?? [];
        const names = people.map((p) => p.name || p.email || 'someone');
        const shown = names.slice(0, 5);
        if (names.length > shown.length) shown.push(`${names.length - shown.length} more`);
        const who = shown.length > 1 ? `${shown.slice(0, -1).join(', ')} and ${shown[shown.length - 1]}` : (shown[0] ?? 'the people invited');
        return `Your Teams recording was filed and shared, to read, with ${who}, who ${names.length === 1 ? 'was' : 'were'} invited to the meeting. Take a share back from the page's Share menu.`;
      }
      // Someone a recording of yours is shared with named speakers in its
      // transcript (adr/0067). You are told because your page gained a
      // version you did not make.
      case 'recording.speakers_named': {
        const who = n.payload?.by_name || n.payload?.by_email || 'Someone';
        return `${who} named speakers in the transcript of your recording ${n.payload?.document?.title ?? ''}. Its history shows each name; press a name on the page to change it.`;
      }
      // Someone let you, or a group of yours, ask an agent (adr/0051).
      // An improvement someone started finished (adr/0053).
      case 'improvement.done': {
        const what = n.payload?.kind === 'automation' ? `the page ${n.payload?.name ?? 'an automation'} gives its model` : `${n.payload?.name ?? 'an agent'}'s instructions`;
        if (n.payload?.status === 'failed') return `Improving ${what} stopped: ${n.payload?.error ?? 'something went wrong'}`;
        return n.payload?.suggested
          ? `Improving ${what} found a change, suggested on ${n.payload?.page?.title ?? 'the page'}: read the review before you accept it`
          : `Improving ${what} found nothing to suggest: the review says why`;
      }
      case 'agent.askable': {
        const who = n.payload?.by?.name || n.payload?.by?.email || 'Someone';
        const via = n.payload?.with?.type === 'group' ? ` (through ${n.payload?.with?.name ?? 'a group'})` : '';
        return `${who} let you ask ${n.payload?.agent?.name ?? 'an agent'}${via}: your chat asks it when a question is one for it`;
      }
      case 'connection.unshared': {
        const who = n.payload?.by?.name || n.payload?.by?.email || 'Someone';
        if (n.payload?.permission === 'see') {
          return `${who} stopped sharing the connection ${n.payload?.connection?.name ?? ''}; the pages holding its data are hidden from you`;
        }
        return `${who} stopped sharing the connection ${n.payload?.connection?.name ?? ''}; the pages holding its data are hidden from you, and scripts naming it are refused from their next run`;
      }
      // A connection of yours stopped signing in (adr/0032).
      case 'connection.signin_needed':
        return `Your connection ${n.payload?.connection?.name ?? ''} needs signing in again: ${n.payload?.reason ?? ''}. Its automations' reads and calls fail until you do.`;
      // A change you suggested was decided by someone who can edit the page
      // (adr/0024).
      case 'suggestion.decided': {
        const who = n.payload?.decided_by_name || 'Someone';
        const page = n.payload?.document?.title ?? 'a page';
        return n.payload?.status === 'accepted'
          ? `${who} accepted the change you suggested to ${page}`
          : `${who} rejected the change you suggested to ${page}${n.payload?.decision_reason ? `: ${n.payload.decision_reason}` : ''}`;
      }
      // A comment beside a page (adr/0048): one that mentions you, a reply
      // to a thread you opened, or your thread resolved.
      case 'comment.mention':
      case 'comment.reply':
      case 'comment.resolved': {
        const who = n.payload?.by_name || 'Someone';
        const page = n.payload?.document?.title ?? 'a page';
        const said = n.payload?.excerpt ? `: “${n.payload.excerpt}”` : '';
        if (n.type === 'comment.mention') return `${who} mentioned you in a comment on ${page}${said}`;
        if (n.type === 'comment.reply') return `${who} replied to your comment on ${page}${said}`;
        return `${who} resolved your comment on ${page}`;
      }
      // A wiki page you own or checked was marked outdated, or its check ran
      // out (adr/0056).
      case 'check.outdated': {
        const page = n.payload?.document?.title ?? 'a page';
        return `${n.payload?.by_name || 'Someone'} marked ${page} outdated${n.payload?.reason ? `: “${n.payload.reason}”` : ''}`;
      }
      case 'check.expired': {
        const page = n.payload?.document?.title ?? 'a page';
        const by = n.payload?.checked_by_name ? `, checked by ${n.payload.checked_by_name}` : '';
        return `The check on ${page}${by}, ran out: check it again if it is still true, or mark it outdated`;
      }
      // A question you asked was answered, or expired unanswered (adr/0045).
      case 'question.ended': {
        const about = n.payload?.text ? `: “${n.payload.text}”` : '';
        if (n.payload?.status === 'answered') {
          const said = n.payload?.comment ? `, saying “${n.payload.comment}”` : '';
          return `${n.payload?.answered_by_name || 'Someone'} answered “${n.payload?.answer ?? ''}”${said} to your question${about}`;
        }
        return `Your question expired unanswered${about}`;
      }
      // A question put to you is coming due, and still waits.
      case 'question.reminder': {
        const from = n.payload?.asked_by_name ? ` from ${n.payload.asked_by_name}` : '';
        const due = n.payload?.due_at ? `, due ${relativeTime(n.payload.due_at)}` : '';
        return `A question${from} still waits for your answer${due}${n.payload?.text ? `: “${n.payload.text}”` : ''}`;
      }
      default:
        return n.type.replace(/[._]/g, ' ');
    }
  }

  /** Where a notification points: the documents it is about, or the
   *  automation that sent it. */
  /** The automation a notice is about: its own page, where it is read and
   *  tried and its runs are. */
  function automationLink(n: Notification): { href: string; label: string } {
    return n.payload?.automation_id
      ? { href: `/automations/${n.payload.automation_id}`, label: n.payload?.automation ?? 'The automation' }
      : { href: '/automations', label: 'Automations' };
  }

  function linksOf(n: Notification): { href: string; label: string }[] {
    switch (n.type) {
      case 'access.granted':
      case 'access.reshared': {
        const docs: { address: string; title: string }[] = n.payload?.documents ?? [];
        return docs.slice(0, 5).map((d) => ({ href: docHref(d.address), label: d.title }));
      }
      case 'automation.message':
        return n.payload?.subject_address
          ? [{ href: docHref(n.payload.subject_address), label: n.payload.subject_title ?? n.payload.subject_address }]
          : [automationLink(n)];
      case 'automation.disabled':
        return [automationLink(n)];
      case 'group.added':
      case 'group.removed':
        return [{ href: '/groups', label: 'Groups' }];
      case 'account.password_reset':
        return [{ href: '/settings', label: 'Settings' }];
      case 'documents.transferred':
        return [
          ...(n.payload?.automations ? [{ href: '/automations', label: 'Automations' }] : []),
          ...(n.payload?.connections ? [{ href: '/connections', label: 'Connections' }] : []),
        ];
      case 'connection.shared':
      case 'connection.unshared':
        // A share to see its data lets no script name it: nothing on
        // Connections to show them.
        return n.payload?.permission === 'see' ? [] : [{ href: '/connections', label: 'Connections' }];
      case 'connection.signin_needed':
        return [{ href: '/connections', label: 'Connections' }];
      case 'agent.askable':
        return [{ href: '/chat', label: 'Chat' }];
      case 'improvement.done': {
        const links: { href: string; label: string }[] = [];
        if (n.payload?.review?.address) links.push({ href: docHref(n.payload.review.address), label: 'The review' });
        if (n.payload?.suggested && n.payload?.page?.address) links.push({ href: docHref(n.payload.page.address), label: n.payload.page.title ?? 'The page' });
        return links;
      }
      case 'question.ended':
      case 'question.reminder':
        return n.payload?.question_id ? [{ href: `/questions/${n.payload.question_id}`, label: 'The question' }] : [];
      // The page, opened at the thread.
      case 'comment.mention':
      case 'comment.reply':
      case 'comment.resolved':
        return n.payload?.document?.address
          ? [{ href: `${docHref(n.payload.document.address)}?comment=${encodeURIComponent(n.payload.thread_id ?? '')}`, label: n.payload.document.title ?? 'Open' }]
          : [];
      default:
        return n.payload?.document?.address
          ? [{ href: docHref(n.payload.document.address), label: n.payload.document.title ?? 'Open' }]
          : [];
    }
  }

  /** Whose doing a notification is, for its avatar: a person by their
   *  initials, or what did it (an automation, the organization's managers, a
   *  connection) by an icon. */
  function actorOf(n: Notification): { name?: string; icon?: Component } {
    const p = n.payload ?? {};
    switch (n.type) {
      case 'access.granted':
        return { name: p.shared_by_name || p.shared_by };
      case 'access.reshared':
        return { name: p.shared_by_name || p.shared_by };
      case 'suggestion.decided':
        return { name: p.decided_by_name };
      case 'comment.mention':
      case 'comment.reply':
      case 'comment.resolved':
        return { name: p.by_name };
      case 'check.outdated':
      case 'recording.speakers_named':
        return { name: p.by_name };
      case 'check.expired':
        return { icon: ClockAlert };
      case 'question.ended':
        return p.answered_by_name ? { name: p.answered_by_name } : { icon: CircleQuestionMark };
      case 'question.reminder':
        return { icon: CircleQuestionMark };
      case 'meeting.invite':
        return { name: p.invited_by?.name };
      case 'connection.shared':
      case 'connection.unshared':
      case 'agent.askable':
        return { name: p.by?.name || p.by?.email };
      case 'connection.signin_needed':
        return { icon: Plug };
      case 'automation.message':
      case 'automation.disabled':
      case 'improvement.done':
        return { icon: Workflow };
      case 'group.added':
      case 'group.removed':
      case 'agent.responsible_added':
      case 'agent.responsible_removed':
      case 'account.password_reset':
      case 'documents.transferred':
      case 'document.quarantined':
      case 'document.released':
      case 'document.access_revoked':
        return { icon: Shield };
      default:
        return { icon: Bell };
    }
  }

  async function markRead(n: Notification) {
    if (n.status !== 'unread') return;
    try {
      await api.markRead(n.id);
      notifications = notifications.map((x) => (x.id === n.id ? { ...x, status: 'read' } : x));
      edits++;
      inbox.unread = Math.max(0, inbox.unread - 1);
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    }
  }

  async function markAllRead() {
    busy = 'all';
    error = null;
    try {
      await api.markAllRead();
      notifications = notifications.map((x) => (x.status === 'unread' ? { ...x, status: 'read' } : x));
      edits++;
      inbox.unread = 0;
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    } finally {
      busy = null;
    }
  }

  async function dismiss(n: Notification) {
    try {
      await api.dismiss(n.id);
      notifications = notifications.filter((x) => x.id !== n.id);
      edits++;
      if (n.status === 'unread') inbox.unread = Math.max(0, inbox.unread - 1);
    } catch (err) {
      error = err instanceof Error ? err.message : String(err);
    }
  }
</script>

<svelte:head><title>{pageTitle('Inbox')}</title></svelte:head>

{#snippet barActions()}
  {#if unread.length > 0}
    <button class="btn btn-quiet" onclick={markAllRead} disabled={busy === 'all'}>Mark all as read</button>
  {/if}
{/snippet}

{#snippet avatar(who: { name?: string; icon?: Component })}
  <span class="ava" aria-hidden="true">{#if who.name}{initialsOf(who.name)}{:else if who.icon}<who.icon />{/if}</span>
{/snippet}

<div class="inbox wide-page" {@attach listKeys}>
  <PageHeader title="Inbox" description="What waits for your answer, then what happened." />

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  {#if loading}
    <Loading />
  {:else if nothing}
    <EmptyState title="Nothing waits for you" hint="When someone asks you a question, or an AI tool suggests a change to a page you can edit, it shows here.">
      <a class="btn btn-outline" href="/connect">Connect an AI tool</a>
    </EmptyState>
  {:else}
    <div class="filters">
      <Segmented label="Show" options={FILTERS} value={filter} onchange={(f) => (filter = f)} />
    </div>

    {#if waiting + shownAsked.length + shownNews.length + shownProposals.length === 0}
      <p class="muted none">
        {filter === 'questions' ? 'No questions wait for you.' : filter === 'edits' ? 'No suggested edits wait for you.' : 'Nothing shared with you is in your inbox.'}
      </p>
    {/if}

    {#if shownProposals.length > 0}
      <section class="isec" aria-labelledby="keeper-h">
        <h2 id="keeper-h">From your own material <span class="n">{shownProposals.length}</span></h2>
        <p class="muted small keeper-lead">
          Your keeper read the raw pages you brought in and proposes these changes. Only you see them until you decide.
        </p>
        <ul class="rows list-rows">
          {#each shownProposals as p, i (p.id)}
            <KeeperProposalCard proposal={p} open={i === 0 && waiting === 0} ondecided={proposalDecided} />
          {/each}
        </ul>
      </section>
    {/if}

    {#if waiting > 0}
      <section class="isec" aria-labelledby="waits-h">
        <h2 id="waits-h">Waits for you <span class="n">{waiting}</span></h2>
        <ul class="rows list-rows">
          {#each shownQuestions as q (q.id)}
            <QuestionRow question={q} />
          {/each}

          {#each shownChanges as c, i (c.id)}
            <EditSuggestionCard suggestion={c} open={i === 0} ondecided={decided} />
          {/each}

          {#each shownSuggestions as s (s.id)}
            <li class="proposal">
              <div class="irow">
                <span class="spacer" aria-hidden="true"></span>
                <span class="ava" aria-hidden="true"><Link2 /></span>
                <p class="s">
                  <a href={docHref(s.source.address)}>{s.source.title}</a>
                  could link to <a href={docHref(s.target.address)}>{s.target.title}</a>
                  {#if s.rationale}<span class="why">“{s.rationale}”</span>{/if}
                </p>
                <span class="acts">
                  <button class="btn btn-outline" disabled={busy === s.id} onclick={() => decide(s, true)}>Add the link</button>
                  <button class="btn" disabled={busy === s.id} onclick={() => decide(s, false)}>Not relevant</button>
                </span>
                <time datetime={s.created_at}>{relativeTime(s.created_at)}</time>
              </div>
            </li>
          {/each}

          {#each shownDecisions as d (d.link_id)}
            {@const open = opened[d.link_id] ?? false}
            <li class="decision">
              <div class="irow">
                <button
                  class="tg"
                  aria-expanded={open}
                  aria-controls="decision-{d.link_id}"
                  aria-label={open ? 'Hide the details' : 'Show the details'}
                  onclick={() => (opened[d.link_id] = !open)}><ChevronRight /></button
                >
                <span class="ava" aria-hidden="true">{#if d.target_deleted}<Link2Off />{:else}<Link2 />{/if}</span>
                <p class="s">
                  <a href={docHref(d.source.address)}>{d.source.title}</a>
                  links to <strong>{d.target.title}</strong>,
                  {d.target_deleted ? 'which was deleted.' : 'which has moved.'}
                </p>
                {#if !open}
                  <span class="acts">
                    {#if d.target_deleted}
                      <button class="btn btn-outline" disabled={busy === d.link_id} onclick={() => restore(d)}>Restore “{d.target.title}”</button>
                    {:else}
                      <button class="btn btn-outline" disabled={busy === d.link_id} onclick={() => answer(d, 'update')}>Update the link</button>
                    {/if}
                  </span>
                {/if}
              </div>
              {#if open}
                <div class="ibody" id="decision-{d.link_id}">
                  {#if !d.target_deleted && d.suggested_href}
                    <p class="change small">
                      <code class="was">{d.href}</code>
                      <span class="faint" aria-hidden="true">→</span>
                      <span class="sr-only">would become</span>
                      <code class="now">{d.suggested_href}</code>
                    </p>
                  {/if}
                  <div class="decide">
                    {#if d.target_deleted}
                      <button class="btn btn-primary" disabled={busy === d.link_id} onclick={() => restore(d)}>Restore “{d.target.title}”</button>
                      <button class="btn" disabled={busy === d.link_id} onclick={() => answer(d, 'drop')}>Remove the link, keep the words</button>
                    {:else}
                      <button class="btn btn-primary" disabled={busy === d.link_id} onclick={() => answer(d, 'update')}>Update the link</button>
                      <button class="btn" disabled={busy === d.link_id} onclick={() => answer(d, 'keep')}>Keep as it is</button>
                      <button class="btn" disabled={busy === d.link_id} onclick={() => answer(d, 'drop')}>Remove the link</button>
                    {/if}
                  </div>
                  <p class="after">
                    {#if d.target_deleted}
                      Its history is kept, so restoring brings it back as it was.
                    {:else}
                      The link still opens it; only the address written in your page is out of date.
                    {/if}
                  </p>
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      </section>
    {/if}

    {#if shownAsked.length > 0}
      <section class="isec" aria-labelledby="asked-h">
        <h2 id="asked-h">You asked <span class="n">{shownAsked.length}</span></h2>
        <ul class="rows list-rows">
          {#each shownAsked as q (q.id)}
            <QuestionRow question={q} asked />
          {/each}
        </ul>
      </section>
    {/if}

    {#if shownNews.length > 0}
      <section class="isec" aria-labelledby="news-h">
        <h2 id="news-h">Notifications <span class="n">{shownNews.length}</span></h2>
        <ul class="rows list-rows feed">
          {#each shownNews as n (n.id)}
            {@const links = linksOf(n)}
            <li class:unread={n.status === 'unread'}>
              <div class="irow notif">
                {#if n.status === 'unread'}<span class="unread-dot" aria-hidden="true"></span>{/if}
                {@render avatar(actorOf(n))}
                <p class="s">
                  {#if n.status === 'unread'}<span class="sr-only">Unread: </span>{/if}
                  {describe(n)}
                  {#if links.length}
                    <span class="links">
                      {#each links as link, i (link.href + i)}
                        <a href={link.href} onclick={() => markRead(n)}>{link.label}</a>
                      {/each}
                    </span>
                  {/if}
                </p>
                <span class="acts">
                  {#if n.status === 'unread'}
                    <button class="btn" onclick={() => markRead(n)}>Mark as read</button>
                  {/if}
                  <button class="icon-btn" aria-label="Dismiss" title="Dismiss" onclick={() => dismiss(n)}><X /></button>
                </span>
                <time datetime={n.created_at}>{relativeTime(n.created_at)}</time>
              </div>
            </li>
          {/each}
        </ul>
      </section>
    {/if}
  {/if}

  {#if !loading && aiWeek.length > 0 && filter === 'all'}
    <section class="isec" aria-labelledby="ai-week-h">
      <h2 id="ai-week-h">Your AI tools this week <span class="n">{aiWeek.length}</span></h2>
      <ul class="rows list-rows">
        {#each aiWeek as t (t.via)}
          <li>
            <div class="irow week">
              <span class="ava ai" aria-hidden="true">{(t.tool === 'an AI tool' ? 'AI' : t.tool).slice(0, 1)}</span>
              <div class="s">
                <p>{weekWords(t)}</p>
                {#if t.read.length}
                  <p class="links muted small">Read:
                    {#each t.read.slice(0, 4) as d, i (d.id)}{#if i > 0}, {/if}<a href={docHref(d.address)}>{d.title}</a>{/each}{#if t.read.length > 4}{' '}and {t.read.length - 4} more{/if}
                  </p>
                {/if}
                {#if t.edited.length}
                  <p class="links muted small">Edited:
                    {#each t.edited.slice(0, 4) as d, i (d.id)}{#if i > 0}, {/if}<a href={docHref(d.address)}>{d.title}</a>{/each}{#if t.edited.length > 4}{' '}and {t.edited.length - 4} more{/if}
                  </p>
                {/if}
              </div>
              <time datetime={(t.read[0] ?? t.edited[0]).last_at}>{relativeTime((t.read[0] ?? t.edited[0]).last_at)}</time>
            </div>
          </li>
        {/each}
      </ul>
      <p class="faint small week-note">What your tools opened and saved for you over MCP. Each page also shows what read it, under Activity.</p>
    </section>
  {/if}
</div>

<style>
  .inbox { display: flex; flex-direction: column; }
  .filters { margin-top: var(--space-4); }
  .none { margin: 32px 0 0; }
  .keeper-lead { margin: 0 0 var(--space-2); }
  .isec { margin-top: var(--space-5); }
  .week .s { display: flex; flex-direction: column; gap: 2px; }
  .week .s p { margin: 0; }
  .week .links a { color: inherit; }
  .week-note { margin: 8px 0 0; padding: 0 10px; max-width: var(--measure); }
  /* A section's name over its rows, at the rows' own left edge. */
  .isec h2 { display: flex; align-items: baseline; gap: 8px; margin: 0; padding: 0 10px 4px; font-size: var(--step-1); font-weight: 600; }
  .isec h2 .n { color: var(--text-faint); font-size: var(--step--1); font-weight: 400; }

  /* A row with nothing to open keeps its avatar under the others'. */
  .spacer { flex: none; width: 24px; margin-left: -4px; }
  .why { display: block; color: var(--text-muted); font-size: var(--step--1); }

  .change { display: flex; align-items: center; gap: var(--space-2); flex-wrap: wrap; }
  .change code { padding: 0.1em 0.4em; border-radius: var(--radius-sm); background: var(--bg-code); overflow-wrap: anywhere; }
  .was { text-decoration: line-through; color: var(--text-muted); }
</style>
