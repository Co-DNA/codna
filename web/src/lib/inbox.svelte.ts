import { api } from './api';

export interface InboxCounts {
  decisions: number;
  suggestions: number;
  changes: number;
  questions?: number;
  unread: number;
}

/** The inbox badge: how much waits on the person. Link decisions, links
 *  proposed into their pages, changes suggested to them, questions put to
 *  them, and news they have
 *  not read -- a share, a quarantine, a reset password -- all count; a badge
 *  that left the news out read as "nothing new" when there was. One request,
 *  asked again whenever something changes for this person and whenever the
 *  tab comes back into view (lib/live.ts); the inbox page sets it directly
 *  after an action, so the number moves at once. */
class InboxStore {
  decisions = $state(0);
  suggestions = $state(0);
  changes = $state(0);
  /** Questions put to them that wait for their answer (adr/0045). */
  questions = $state(0);
  unread = $state(0);

  get total(): number {
    return this.decisions + this.suggestions + this.changes + this.questions + this.unread;
  }

  #asked = 0;

  async refresh() {
    // Only the latest answer counts: changes can come in quick succession,
    // and an earlier request answering last would put back an old number.
    const mine = ++this.#asked;
    try {
      const counts = await api.inboxCounts();
      if (mine === this.#asked) this.set(counts);
    } catch {
      // A badge is not worth an error; the next refresh will try again.
    }
  }

  set(c: InboxCounts) {
    this.decisions = c.decisions;
    this.suggestions = c.suggestions;
    // An older server does not count them.
    this.changes = c.changes ?? 0;
    this.questions = c.questions ?? 0;
    this.unread = c.unread;
  }
}

export const inbox = new InboxStore();
