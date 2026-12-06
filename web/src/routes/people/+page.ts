import { redirect } from '@sveltejs/kit';

// People & groups became Groups when running the instance moved to its
// managers; an old bookmark lands on the page that replaced it.
export function load() {
  redirect(308, '/groups');
}
