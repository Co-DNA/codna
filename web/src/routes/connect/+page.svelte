<script lang="ts">
  import { pageTitle } from '$lib/title';
  import Bot from '@lucide/svelte/icons/bot';
  import Clock from '@lucide/svelte/icons/clock';
  import Code from '@lucide/svelte/icons/code';
  import ExternalLink from '@lucide/svelte/icons/external-link';
  import CircleCheck from '@lucide/svelte/icons/circle-check';
  import MessagesSquare from '@lucide/svelte/icons/messages-square';
  import SquareTerminal from '@lucide/svelte/icons/square-terminal';
  import Monitor from '@lucide/svelte/icons/monitor';
  import Plug from '@lucide/svelte/icons/plug';
  import CopyBlock from '$lib/CopyBlock.svelte';
  import { connectLinks } from '$lib/connectLinks';
  import EmptyState from '$lib/EmptyState.svelte';
  import Loading from '$lib/Loading.svelte';
  import { api } from '$lib/api';
  import { instance } from '$lib/instance.svelte';
  import { relativeTime } from '$lib/time';
  import type { MCPConnect } from '$lib/types';

  // CoDNA is meant to be read by the agent a person already talks to. This
  // page is how they connect it: the address, and a command for each client,
  // built only from what this instance says about itself -- a client id and a
  // callback port where its identity provider needs them, and never a secret,
  // which CoDNA does not hold.

  let loading = $state(true);
  /** When this person's agent last called a tool, so whoever has just
   *  connected one can see that it works; null if none has. */
  let agentAt = $state<string | null>(null);
  $effect(() => {
    instance.load().finally(() => (loading = false));
    api
      .me()
      .then((r) => (agentAt = r.user.agent_last_call_at ?? null))
      .catch(() => {});
  });

  const info = $derived(instance.current);
  const mcp = $derived(info?.mcp);

  /** What Claude Code calls the server: the organization, in a form any shell
   *  takes unquoted, or "codna". */
  const serverName = $derived(
    (info?.org_name ?? '')
      .toLowerCase()
      .normalize('NFKD')
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 40) || 'codna',
  );

  function claudeCode(m: MCPConnect): string {
    const parts = ['claude mcp add --transport http'];
    if (m.client_id) parts.push(`--client-id ${m.client_id}`);
    if (m.client_secret_required) parts.push('--client-secret');
    if (m.callback_port) parts.push(`--callback-port ${m.callback_port}`);
    parts.push(serverName, m.url);
    return parts.join(' ');
  }

  /** Links that add this CoDNA to a tool in one step, its address filled in. */
  const links = $derived(mcp ? connectLinks(mcp.url, info?.org_name || 'CoDNA', serverName) : null);

  const discovery = $derived(mcp ? new URL('/.well-known/oauth-protected-resource', mcp.url).href : '');
  /** The address for runs nobody watches (docs/adr/0060). */
  const unattended = $derived(mcp ? mcp.url.replace(/\/+$/, '') + '/unattended' : '');
</script>

<svelte:head><title>{pageTitle('Connect an AI agent')}</title></svelte:head>

<div class="page">
  <header>
    <h1 class="page-title">Connect an AI agent</h1>
    <p class="lead">
      Ask Claude, ChatGPT or any agent that speaks MCP about what your organization knows. It searches, reads
      and writes here as you, and sees exactly what you can see, nothing more.
    </p>
    {#if mcp && agentAt}
      <p class="connected"><CircleCheck /> Your agent is connected: it last called {relativeTime(agentAt)}.</p>
    {/if}
  </header>

  {#if loading}
    <Loading />
  {:else if instance.error}
    <p class="notice notice-error" role="alert">Could not find out how to connect: {instance.error}</p>
  {:else if !mcp}
    <EmptyState icon={Plug} title="Agents can't connect to this CoDNA yet">
      <p class="muted small explain">
        Agents sign in through an identity provider, and this CoDNA has none set up. Whoever runs it can add one;
        until then, everything here is in the web UI.
      </p>
    </EmptyState>
  {:else}
    <section aria-labelledby="address-h">
      <h2 id="address-h">The address</h2>
      <p class="muted">Every agent connects to this. The first time, it opens your browser for you to sign in.</p>
      <CopyBlock value={mcp.url} label="Copy address" />
    </section>

    <section aria-labelledby="claude-code-h" class="client">
      <h2 id="claude-code-h"><SquareTerminal /> Claude Code</h2>
      <ol>
        <li>
          In a terminal, add {info?.org_name || 'this CoDNA'}:
          <CopyBlock value={claudeCode(mcp)} label="Copy command" command />
        </li>
        {#if mcp.client_secret_required}
          <li>
            It asks for a client secret. Your organization's managers can give it to you; CoDNA does not keep it.
          </li>
        {/if}
        <li>In Claude Code, run <kbd>/mcp</kbd>, choose <strong>{serverName}</strong>, and sign in when your browser opens.</li>
      </ol>
      {#if info?.plugin && !mcp.client_id}
        <h3 id="plugin-h">Or install the plugin</h3>
        <p class="muted">
          It connects Claude Code the same way, and does two things more. Each session starts knowing what
          {info.org_name || 'this CoDNA'} holds for you. And when a session ends, your own Claude files a short
          note of it in Raw, private to you: what was done, what was decided, what is left.
        </p>
        <ol aria-labelledby="plugin-h">
          <li>
            In a terminal:
            <CopyBlock value={info.plugin.marketplace} label="Copy marketplace command" command />
            <CopyBlock value={info.plugin.install} label="Copy install command" command />
          </li>
          <li>In Claude Code, run <kbd>/mcp</kbd>, choose the plugin's connection, and sign in when your browser opens.</li>
        </ol>
        <p class="muted small">
          The note is written by Claude Code on your computer, on your Claude plan, and only for sessions you worked
          in. Nothing else leaves your computer. To stop the notes, set <strong>Keep a note of each session</strong> to
          off under <kbd>/plugin</kbd>.
        </p>
      {/if}
    </section>

    <section aria-labelledby="claude-h" class="client">
      <h2 id="claude-h"><Monitor /> Claude on the web, desktop and phone</h2>
      {#if links}
        <p class="one-step">
          <a class="btn" href={links.claude} target="_blank" rel="noopener noreferrer"><ExternalLink /> Add to Claude</a>
          <span class="muted small">Opens Claude's dialog with the name and the address filled in. Or by hand:</span>
        </p>
      {/if}
      <ol>
        <li>In Claude, open <strong>Customize → Connectors</strong> and choose <strong>Add custom connector</strong>.</li>
        <li>Name it {info?.org_name || 'CoDNA'} and paste the address above.</li>
        {#if mcp.client_id}
          <li>
            Under <strong>Advanced settings</strong>, or for <strong>OAuth client</strong> choosing <strong>Use your own
            OAuth client</strong>, set the client ID to <code>{mcp.client_id}</code>{#if mcp.client_secret_required},
              and the client secret to the one your organization's managers give you{/if}.
          </li>
        {:else}
          <li>If it asks how Claude identifies itself (<strong>OAuth client</strong>), choose <strong>Register automatically</strong>.</li>
        {/if}
        <li>Connect, and sign in with your account here.</li>
        <li>In a chat, turn it on under <strong>+ → Connectors</strong>.</li>
      </ol>
      <p class="muted small">
        On a Team or Enterprise plan, an Owner adds it once, under <strong>Organization settings → Connectors</strong>
        (<strong>Add → Custom</strong>){#if links}, or from
          <a href={links.claudeAdmin} target="_blank" rel="noopener noreferrer">the same dialog, filled in</a>{/if}.
        Everyone else finds it in <strong>Customize → Connectors</strong>, marked Custom, and chooses
        <strong>Connect</strong>.
      </p>
    </section>

    <section aria-labelledby="chatgpt-h" class="client">
      <h2 id="chatgpt-h"><MessagesSquare /> ChatGPT</h2>
      <ol>
        <li>
          In ChatGPT, open <strong>Plugins</strong> (in the sidebar, under <strong>Customize</strong>) and choose
          <strong>Add → Add custom MCP server</strong>. In a Business, Enterprise or Edu workspace, an admin may have to
          allow it first.
        </li>
        <li>
          Name it {info?.org_name || 'CoDNA'}, paste the address above, and leave <strong>Authentication</strong> on
          <strong>OAuth</strong>{#if mcp.client_id}. Under <strong>Advanced OAuth settings</strong>, choose a
            user-defined client with the client ID <code>{mcp.client_id}</code>{#if mcp.client_secret_required} and the
              client secret your organization's managers give you{/if}{/if}.
        </li>
        <li>
          Tick <strong>I understand and want to continue</strong>, choose <strong>Create as a plugin</strong>, then
          <strong>Connect</strong>, and sign in with your account here.
        </li>
        <li>On its page, <strong>Try in chat</strong> opens a chat with it switched on.</li>
      </ol>
      <p class="muted small">
        ChatGPT creates and changes pages without asking, under its default <strong>Allow low-risk tools</strong>, and asks
        before a delete; <strong>Settings → Plugins</strong> changes that. Whether it may write depends on the plan: on Pro
        it reads and writes, while OpenAI has described writing as Business, Enterprise and Edu only.
      </p>
    </section>

    <section aria-labelledby="codex-h" class="client">
      <h2 id="codex-h"><SquareTerminal /> Codex, and the ChatGPT desktop app</h2>
      <ol>
        <li>
          In the ChatGPT desktop app, open <strong>Settings → Plugins → MCPs</strong>, then <strong>Add</strong> and
          <strong>Connect to a custom MCP</strong>.
        </li>
        <li>
          Name it <code>{serverName}</code>, choose <strong>Streamable HTTP</strong> and paste the address above. Leave the
          bearer token and the headers empty.
        </li>
        <li><strong>Save</strong>, then choose <strong>Authenticate</strong> beside it and sign in.</li>
        <li>Start a new thread: one begun before it was added does not see it.</li>
      </ol>
      <p class="muted small">From a terminal, the Codex CLI does the same:</p>
      <CopyBlock value={`codex mcp add ${serverName} --url ${mcp.url}`} label="Copy Codex command" command />
      <CopyBlock value={`codex mcp login ${serverName}`} label="Copy sign-in command" command />
    </section>

    {#if links && !mcp.client_id}
      <section aria-labelledby="cursor-h" class="client">
        <h2 id="cursor-h"><Code /> Cursor</h2>
        <p class="one-step">
          <a class="btn" href={links.cursor}><ExternalLink /> Add to Cursor</a>
          <span class="muted small">Opens Cursor, which asks to install it. Choose <strong>Install</strong>, then sign in when your browser opens.</span>
        </p>
        <p class="muted small">By hand, the same in <code>~/.cursor/mcp.json</code>:</p>
        <CopyBlock value={links.cursorConfig} label="Copy Cursor settings" />
      </section>

      <section aria-labelledby="vscode-h" class="client">
        <h2 id="vscode-h"><Code /> VS Code</h2>
        <p class="one-step">
          <a class="btn" href={links.vscode}><ExternalLink /> Add to VS Code</a>
          <span class="muted small">Opens VS Code, which asks to install it. Choose <strong>Install</strong>, then sign in when your browser opens.</span>
        </p>
        <p class="muted small">From a terminal:</p>
        <CopyBlock value={`code --add-mcp '${links.vscodeConfig}'`} label="Copy VS Code command" command />
      </section>
    {/if}

    <section aria-labelledby="other-h" class="client">
      <h2 id="other-h"><Bot /> Other agents</h2>
      <p>
        Anything that speaks MCP over HTTP can use the address above. It finds where to sign in by itself, from
        <a href={discovery} target="_blank" rel="noopener noreferrer">its discovery document</a>.
        {#if mcp.client_id}
          If it asks for a client ID, it is <code>{mcp.client_id}</code>{#if mcp.callback_port}, with the callback port
            <code>{mcp.callback_port}</code>{/if}.
        {/if}
      </p>
    </section>

    <section aria-labelledby="unattended-h" class="client">
      <h2 id="unattended-h"><Clock /> A run nobody watches</h2>
      <p>
        For a Claude routine, a scheduled job, or anything that runs without you there, add a second connector at
        this address and give the run only that one. It reads what you can read, writes its own pages in Output,
        and suggests changes to everything else for you to accept. It can't edit the wiki, share, delete or run
        automations.
      </p>
      <CopyBlock value={unattended} label="Copy the unattended address" />
    </section>

    <section aria-labelledby="can-h">
      <h2 id="can-h">What your agent can do</h2>
      <ul class="can">
        <li>Search and read what you can read, and nothing else.</li>
        <li>Write and edit pages in Wiki and Output, and file what you give it into Raw.</li>
        <li>Share a page only when you ask: it shows you what would be shared, and you decide.</li>
        <li>Work through your inbox with you: links to update, keep or remove.</li>
        <li>It can't add people, change groups, or see anything you can't.</li>
      </ul>
    </section>
  {/if}
</div>

<style>
  .page { display: flex; flex-direction: column; gap: var(--space-6); }
  header { display: flex; flex-direction: column; gap: var(--space-2); }
  .lead { margin: 0; color: var(--text-muted); font-size: var(--step-1); max-width: var(--measure); }
  .connected { margin: 0; display: flex; align-items: center; gap: var(--space-2); color: var(--success); }
  .connected :global(svg.lucide) { width: 1.1em; height: 1.1em; flex: none; }
  .client > p { max-width: var(--measure); }
  /* A one-step button with what it does beside it, or under it on a phone. */
  .one-step { display: flex; flex-wrap: wrap; align-items: center; gap: var(--space-2) var(--space-3); }
  .one-step .btn { flex: none; text-decoration: none; }
  section { display: flex; flex-direction: column; gap: var(--space-3); }
  section > p { margin: 0; }
  h2 { font-size: var(--step-1); display: flex; align-items: center; gap: var(--space-2); }
  h2 :global(svg.lucide) { color: var(--text-muted); }
  h3 { font-size: var(--step-0); margin: var(--space-2) 0 0; }
  .client { padding: var(--space-5); border: 1px solid var(--border); border-radius: var(--radius-lg); background: var(--bg-raised); }
  ol { margin: 0; padding-left: 1.3em; display: flex; flex-direction: column; gap: var(--space-3); }
  li :global(.copy) { margin-top: var(--space-2); }
  .can { margin: 0; padding-left: 1.2em; display: flex; flex-direction: column; gap: var(--space-2); }
  .explain { max-width: 40ch; margin: 0; }
  /* A client id is typed as it is: never split at its hyphen. */
  code { padding: 0.05em 0.35em; background: var(--bg-code); border: 1px solid var(--border); border-radius: 4px; font-size: 0.9em; white-space: nowrap; }
</style>
