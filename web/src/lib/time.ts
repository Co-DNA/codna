const relative = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' });

/** "just now", "3 minutes ago", "yesterday", then a date past a month. */
export function relativeTime(iso: string): string {
  const then = new Date(iso).getTime();
  const seconds = Math.round((then - Date.now()) / 1000);
  const abs = Math.abs(seconds);
  if (abs < 45) return 'just now';
  if (abs < 3600) return relative.format(Math.round(seconds / 60), 'minute');
  if (abs < 86400) return relative.format(Math.round(seconds / 3600), 'hour');
  if (abs < 30 * 86400) return relative.format(Math.round(seconds / 86400), 'day');
  return shortDate(iso);
}

/** "12 Sep 2026", in the reader's locale; the day it is in timeZone when
 *  one is given (an IANA name, such as Asia/Tbilisi), else where they are. */
export function shortDate(iso: string, timeZone?: string): string {
  return new Date(iso).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric', timeZone });
}

/** Which of the palette's groups a moment falls in, by the reader's own
 *  calendar: today, the six days before it, or earlier. */
export function recency(iso: string, now = new Date()): 'today' | 'week' | 'earlier' {
  const then = new Date(iso);
  const midnight = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  if (then >= midnight) return 'today';
  const weekAgo = new Date(midnight);
  weekAgo.setDate(weekAgo.getDate() - 6);
  return then >= weekAgo ? 'week' : 'earlier';
}

/** A time short enough for the end of a row: "14:05" today, "Mon" in the
 *  past week, "12 Sep" before that. */
export function rowTime(iso: string, now = new Date()): string {
  const then = new Date(iso);
  switch (recency(iso, now)) {
    case 'today':
      return then.toLocaleTimeString(undefined, { hour: 'numeric', minute: '2-digit' });
    case 'week':
      return then.toLocaleDateString(undefined, { weekday: 'short' });
    default:
      return then.toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
  }
}

/** Date and time, for history and logs. */
export function dateTime(iso: string): string {
  return new Date(iso).toLocaleString(undefined, {
    day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit',
  });
}
