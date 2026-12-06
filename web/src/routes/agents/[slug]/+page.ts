import { redirect } from '@sveltejs/kit';

// An agent account's page was here before agents became automations that ask
// a model (docs/adr/0026); its old address still reaches it.
export function load({ params }) {
  redirect(308, `/agent-accounts/${encodeURIComponent(params.slug)}`);
}
