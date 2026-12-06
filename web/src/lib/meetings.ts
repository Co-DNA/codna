import { goto } from '$app/navigation';
import { api } from './api';
import { docHref } from './address';
import { meetingTitle, openCall, plannedFor } from './recordings';
import { toast } from './toast.svelte';
import { tree } from './tree.svelte';
import { ApiError, type Recording } from './types';

/** Meetings (docs/meetings.md): started from the New menu at once, held in
 *  the meetings service's app in a new tab, and filed in Raw. */

let starting = false;

/** Plans a meeting for a time: its page is filed at once, with the guest link
 *  to send and people to invite, and this tab goes there. The call opens
 *  shortly before that time. */
export async function scheduleMeeting(title: string, at: Date): Promise<void> {
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
  const { recording } = await api.startMeeting(title.trim() || meetingTitle(at), { starts_at: at.toISOString(), time_zone: zone });
  tree.invalidate('raw');
  toast.success(`Planned for ${plannedFor(at)}. Send the guest link, or invite people, from its page.`);
  if (recording.address) await goto(docHref(recording.address));
}

/** Starts a meeting at once: the call opens in a new tab and this one goes to
 *  the meeting's page, where it can be renamed and people invited. Called
 *  straight from the click, so the browser lets the tab open. A tab the
 *  browser would not open leaves Join on the page. */
export async function startMeeting(): Promise<void> {
  if (starting) return;
  starting = true;
  let rec: Recording | null = null;
  try {
    const opened = await openCall(async () => {
      const started = await api.startMeeting(meetingTitle(new Date()));
      rec = started.recording;
      return started.join_url;
    });
    tree.invalidate('raw');
    const started = rec as Recording | null;
    if (started?.address) {
      if (!opened) toast.info('The meeting started. Join the call from its page.');
      await goto(docHref(started.address));
    }
  } catch (err) {
    toast.error(err instanceof ApiError ? err.message : 'The meeting could not be started.');
  } finally {
    starting = false;
  }
}
