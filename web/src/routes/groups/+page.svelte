<script lang="ts">
  import { pageTitle } from '$lib/title';
  import Users from '@lucide/svelte/icons/users';
  import { api } from '$lib/api';
  import EmptyState from '$lib/EmptyState.svelte';
  import { listKeys } from '$lib/listKeys';
  import Loading from '$lib/Loading.svelte';
  import PageHeader from '$lib/PageHeader.svelte';
  import { relativeTime } from '$lib/time';
  import { ApiError, type Group, type Member } from '$lib/types';

  // Groups are how something is shared with a team instead of a list of names.
  // They are read here, never changed: your organization's managers make them
  // and decide who is in them. Nothing downstream memorises who is in what, so
  // a change reaches people on their next page load.

  let mine = $state<Group[]>([]);
  let groups = $state<Group[]>([]);
  let members = $state<Record<string, Member[]>>({});
  let open = $state<string | null>(null);
  let error = $state<string | null>(null);
  let loading = $state(true);

  load();

  async function load() {
    error = null;
    try {
      [mine, groups] = await Promise.all([api.myGroups().then((r) => r.groups), api.groups().then((r) => r.groups)]);
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not load the groups.';
    } finally {
      loading = false;
    }
  }

  async function show(g: Group) {
    open = open === g.id ? null : g.id;
    if (open && !members[g.id]) {
      try {
        members = { ...members, [g.id]: (await api.groupMembers(g.id)).members };
      } catch {
        members = { ...members, [g.id]: [] };
      }
    }
  }

  const everyone = (g: Group) => g.kind === 'everyone';
</script>

<svelte:head><title>{pageTitle('Groups')}</title></svelte:head>

<div class="page wide-page" {@attach listKeys}>
  <PageHeader title="Groups" description="Share with a group to reach a team instead of a list of names." />

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  {#if loading}
    <Loading />
  {:else}
    <section aria-labelledby="mine-h">
      <h2 id="mine-h">My groups</h2>
      <ul class="chips">
        {#each mine as g (g.id)}
          <li class="tag" title={g.description ?? ''}>{g.name}</li>
        {/each}
      </ul>
    </section>

    <section aria-labelledby="groups-h">
      <h2 id="groups-h">All groups</h2>
      {#if groups.length === 0}
        <EmptyState inline icon={Users} title="No groups yet." />
      {:else}
        <ul class="list-rows">
          {#each groups as g (g.id)}
            <li class="list-row">
              <div class="list-row-main">
                <span class="list-row-icon" aria-hidden="true"><Users /></span>
                <span class="list-row-text">
                  <span class="list-row-title">{g.name}</span>
                  {#if everyone(g)}
                    <span class="list-row-sub whole">Every person here, including people who join later. Sharing with it notifies nobody.</span>
                  {:else if g.description}
                    <span class="list-row-sub">{g.description}</span>
                  {/if}
                </span>
              </div>
              <span class="list-row-when">{g.member_count} {g.member_count === 1 ? 'person' : 'people'}</span>
              <!-- Every row keeps the button's place, so the counts line up;
                   Everyone has no list of members to open. -->
              <span class="list-row-acts members">
                {#if !everyone(g)}
                  <button class="btn btn-quiet" aria-expanded={open === g.id} aria-controls="members-{g.id}" onclick={() => show(g)}>
                    {open === g.id ? 'Hide' : 'Members'}
                  </button>
                {/if}
              </span>

              {#if open === g.id}
                <div class="list-row-more detail" id="members-{g.id}">
                  {#if !members[g.id]}
                    <Loading />
                  {:else if members[g.id].length === 0}
                    <p class="faint small">Nobody is in this group yet.</p>
                  {:else}
                    <div class="table-wrap">
                      <table class="table">
                        <thead>
                          <tr><th scope="col">Name</th><th scope="col">Email</th><th scope="col">Added</th></tr>
                        </thead>
                        <tbody>
                          {#each members[g.id] as m (m.id)}
                            <tr class:inactive={!m.active}>
                              <td>{m.name}</td>
                              <td class="faint small">{m.email}</td>
                              <td class="faint small">{relativeTime(m.added_at)}</td>
                            </tr>
                          {/each}
                        </tbody>
                      </table>
                    </div>
                  {/if}
                </div>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
    </section>
  {/if}

  <p class="page-note">
    Your organization's managers make the groups and decide who is in them; joining one takes effect
    on your next page load.
  </p>
</div>

<style>
  /* One root, like every other page: the layout centres a single child of
     main, and several roots become side-by-side columns. */
  .page { display: flex; flex-direction: column; gap: var(--space-5); }
  .page > p { margin: 0; }
  section { display: flex; flex-direction: column; gap: var(--space-2); }
  h2 { font-size: var(--step-1); margin: 0; padding: 0 10px; }

  .chips { list-style: none; margin: 0; padding: 0 10px; display: flex; gap: var(--space-2); flex-wrap: wrap; }
  .chips .tag { display: inline-flex; gap: 0.4em; }

  .detail { max-width: var(--measure); padding-top: var(--space-1); padding-bottom: var(--space-3); }
  .detail p { margin: 0; }
  tr.inactive { opacity: 0.5; }
  .members { min-width: 5.25rem; justify-content: flex-end; }
</style>
