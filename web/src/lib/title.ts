import { session } from './session.svelte';

/** The document title: the page, then whose CoDNA this is.
 *
 * Read inside a template so it follows the organisation name once /version
 * has answered. */
export function pageTitle(...parts: string[]): string {
  return [...parts, session.org || 'CoDNA'].join(' · ');
}
