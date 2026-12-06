import { dateTime, relativeTime } from './time';
import type { Automation } from './types';

/** What an automation's summary says, as words: on its own page
 *  (AutomationSummary) and as the one line under its name on a list. Kept
 *  here so the two never say it differently. */

/** What fires it: its timetable, the connection it listens to, or the
 *  events it answers. */
export function firesWords(a: Automation): string {
  if (a.kind === 'schedule') return `${a.schedule} (${a.timezone ?? 'UTC'})`;
  if (a.kind === 'incoming') {
    if (a.from) return `when ${a.from} is sent a request`;
    return a.connection_id ? 'listening to a connection you may no longer use' : 'listening to a connection that was removed';
  }
  return a.triggers.join(', ');
}

/** Which pages it answers for, or nothing when it is every page. */
export function scopeWords(a: Automation): string {
  const parts: string[] = [];
  if (a.scope?.space) parts.push(a.scope.space);
  if (a.scope?.path_prefix) parts.push(`under ${a.scope.path_prefix}`);
  if (a.scope?.tags?.length) parts.push(`tagged ${a.scope.tags.join(' + ')}`);
  return parts.join(' · ');
}

/** When it runs next, or last ran. An automation that is off has no next
 *  run, whatever is stored for it. The next one is a time on a timetable,
 *  so it is given as one. */
export function runWords(a: Automation): { label: string; at: string; text: string } | null {
  if (a.kind === 'schedule' && a.enabled && a.next_run_at) {
    return { label: 'Next run', at: a.next_run_at, text: dateTime(a.next_run_at) };
  }
  return a.last_run_at ? { label: 'Last ran', at: a.last_run_at, text: relativeTime(a.last_run_at) } : null;
}

/** Its kind, as a word that starts a line: "Schedule", "Event", "Incoming". */
export function kindWord(a: Automation): string {
  return a.kind.charAt(0).toUpperCase() + a.kind.slice(1);
}
