<script lang="ts">
  import Bot from '@lucide/svelte/icons/bot';
  import Braces from '@lucide/svelte/icons/braces';
  import Database from '@lucide/svelte/icons/database';
  import Hash from '@lucide/svelte/icons/hash';
  import Inbox from '@lucide/svelte/icons/inbox';
  import KeyRound from '@lucide/svelte/icons/key-round';
  import SquareKanban from '@lucide/svelte/icons/square-kanban';
  import Users from '@lucide/svelte/icons/users';
  import Webhook from '@lucide/svelte/icons/webhook';
  import type { Connection, OAuthApp } from '$lib/types';

  /** A connection's kind as a 16px glyph: no brand marks, only what it does. */
  let { kind, provider }: { kind: Connection['kind']; provider?: OAuthApp['provider'] } = $props();
  const Icon = $derived(
    provider ? KeyRound
      : ({ slack: Hash, teams: Users, incoming: Inbox, http: Braces, postgres: Database, jira: SquareKanban, webhook: Webhook, 'claude-routine': Bot } as const)[kind] ?? Webhook,
  );
</script>

<Icon />
