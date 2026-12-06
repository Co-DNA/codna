import { api } from './api';
import { instance } from './instance.svelte';
import type { MeetingInvite } from './types';

/** Invitations to meetings still on, which every page shows as a banner with
 *  Join. Asked on boot and again whenever something changes for this person
 *  (lib/live.ts): an invitation arriving is news, and a meeting ending answers
 *  its invitations, so the banner comes and goes with them. Only where the
 *  server holds meetings at all. */
class InvitesStore {
  list = $state.raw<MeetingInvite[]>([]);
  #asked = 0;

  async refresh() {
    const mine = ++this.#asked;
    try {
      const i = await instance.load();
      if (!i?.meetings) return;
      const { invites } = await api.meetingInvites();
      if (mine === this.#asked) this.list = invites;
    } catch {
      // A banner is not worth an error; the next change will ask again.
    }
  }

  /** Takes one out of the banner at once, as Join and Dismiss do. */
  drop(id: string) {
    this.list = this.list.filter((i) => i.id !== id);
  }

  clear() {
    this.#asked++;
    this.list = [];
  }
}

export const invites = new InvitesStore();
