<script lang="ts">
  import { pageTitle } from '$lib/title';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { api } from '$lib/api';
  import { docHref, folderHref } from '$lib/address';
  import Field from '$lib/Field.svelte';
  import FolderShareDialog from '$lib/FolderShareDialog.svelte';
  import { tree } from '$lib/tree.svelte';
  import { ApiError, type ImportIssue, type ImportJob } from '$lib/types';

  // Bringing in what a company already has: a whole export, as one zip, read
  // in the background into a folder of raw pages. The page says plainly where
  // the pages go and what will not come over, because both surprise people.

  let file = $state<File | null>(null);
  let folder = $state('');
  let dragging = $state(false);
  let uploading = $state(false);
  let uploaded = $state(0);
  let error = $state<string | null>(null);
  let input = $state<HTMLInputElement>();

  let current = $state<ImportJob | null>(null);
  let history = $state<ImportJob[]>([]);
  let sharing = $state(false);
  let shareButton = $state<HTMLButtonElement>();

  const selected = $derived(page.url.searchParams.get('id'));
  const running = $derived(current?.status === 'queued' || current?.status === 'running');
  const percent = $derived(
    current && current.total > 0 ? Math.min(100, Math.round((current.done / current.total) * 100)) : 0,
  );
  const report = $derived(current?.report);

  const FORMATS: Record<string, string> = {
    notion: 'Notion export',
    confluence: 'Confluence space',
    markdown: 'Markdown folder',
    files: 'Files',
  };

  loadHistory();

  async function loadHistory() {
    try {
      history = (await api.imports()).imports;
    } catch {
      // Context, not the task: the import itself must not wait on it.
      history = [];
    }
  }

  // The import named in the address, followed until it is done. The address
  // holds it so a reload, or coming back later, shows the same import.
  $effect(() => {
    const id = selected;
    if (!id) {
      current = null;
      return;
    }
    let stopped = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const poll = async () => {
      try {
        const { import: job } = await api.importJob(id);
        if (stopped) return;
        current = job;
        if (job.status === 'queued' || job.status === 'running') {
          timer = setTimeout(poll, 1000);
        } else {
          // The sidebar's Raw tree is cached; the new folder belongs in it.
          tree.invalidate('raw');
          loadHistory();
        }
      } catch (err) {
        if (stopped) return;
        error = err instanceof ApiError && err.status === 404 ? 'That import is not one of yours.' : 'Could not load the import.';
      }
    };
    poll();
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  });

  function pick(list: FileList | null) {
    const chosen = list?.[0];
    if (!chosen) return;
    file = chosen;
    error = null;
  }

  function drop(event: DragEvent) {
    event.preventDefault();
    dragging = false;
    pick(event.dataTransfer?.files ?? null);
  }

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (!file) return;
    uploading = true;
    uploaded = 0;
    error = null;
    try {
      const job = await api.startImport(file, folder, (f) => (uploaded = f));
      file = null;
      folder = '';
      if (input) input.value = '';
      current = job;
      await goto(`/import?id=${job.id}`, { keepFocus: true, noScroll: true });
      loadHistory();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'The upload failed.';
    } finally {
      uploading = false;
    }
  }

  function again(job: ImportJob) {
    folder = job.path;
    file = null;
    input?.closest('form')?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    input?.click();
  }

  function size(bytes: number): string {
    if (bytes < 1024 * 1024) return `${Math.max(1, Math.round(bytes / 1024))} KB`;
    return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
  }

  function more(list: string): number {
    return report?.more?.[list] ?? 0;
  }

  /** A file by its name: the page it was on says where it was, and an
   *  export's full paths (Notion's run to hundreds of characters) say it
   *  again, at length. The path is kept for hovering. */
  function label(issue: ImportIssue): string {
    return issue.name || issue.path.split('/').pop() || issue.path;
  }

  function folderLink(job: ImportJob): string {
    return folderHref(job.space, job.path);
  }

  function plural(n: number, one: string, many = `${one}s`): string {
    return `${n} ${n === 1 ? one : many}`;
  }
</script>

<svelte:head><title>{pageTitle('Import')}</title></svelte:head>

<div class="page">
  <h1 class="page-title">Import from another tool</h1>
  <p class="muted">
    Bring in what your company already has: a Notion or Confluence export, an Obsidian vault or any folder of
    markdown, or files downloaded from Google Drive, as one <code>.zip</code>. Its pages land in
    <span class="space-badge space-raw">Raw</span> in one folder, with the folders kept and the links between pages
    working. Raw is evidence: write what you conclude in <span class="space-badge space-wiki">Wiki</span>, and link back.
  </p>

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  {#if current}
    <section class="job" data-testid="import-job" aria-live="polite">
      <header>
        <h2>{current.archive}</h2>
        <span class="faint small">{FORMATS[current.format] ?? current.format} → <a href={folderLink(current)}>{current.folder}</a></span>
      </header>

      {#if running}
        <p>
          {#if current.status === 'queued'}Waiting to start…{:else}Reading pages: {current.done} of {current.total}{/if}
        </p>
        <div class="bar" role="progressbar" aria-label="Import progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent}>
          <div style:width="{percent}%"></div>
        </div>
        <p class="faint small">You can leave this page; the import goes on, and it is listed below when you come back.</p>
      {:else if current.status === 'failed'}
        <p class="notice notice-error" role="alert">{current.error || 'The import failed.'}</p>
      {/if}

      {#if report && !running}
        <p class="summary" data-testid="import-summary">
          {#if report.created}<strong>{plural(report.created, 'page')} imported</strong>{/if}{#if report.updated}{report.created ? ', ' : ''}<strong>{plural(report.updated, 'page')} updated</strong>{/if}{#if report.unchanged}{report.created || report.updated ? ', ' : ''}{report.unchanged} unchanged{/if}{#if !report.created && !report.updated && !report.unchanged}No pages imported{/if}.
          {#if report.links_rewritten}{plural(report.links_rewritten, 'link')} between them now point at their new pages.{/if}
          {#if report.files}{plural(report.files, 'image')} came with {report.files === 1 ? 'its page' : 'their pages'}.{/if}
        </p>
        <p class="faint small">
          The pages are yours alone until you share them, as every new page is.
        </p>
        <div class="actions">
          <a class="btn btn-primary" href={folderLink(current)}>Open the folder</a>
          <button class="btn" type="button" bind:this={shareButton} aria-haspopup="dialog" aria-expanded={sharing} onclick={() => (sharing = !sharing)}>Share this folder…</button>
        </div>

        {#if report.skipped.length > 0}
          <details open data-testid="import-skipped">
            <summary>Images and attachments not brought over ({report.skipped.length + more('skipped')})</summary>
            <p class="faint small">
              A page keeps PNG, JPEG, GIF and WebP images of up to 20 MB. What it cannot keep is noted where it was on
              its page; an image shown from the web is still shown from there.
            </p>
            <ul>
              {#each report.skipped as item (item.path + (item.page ?? ''))}
                <li>
                  <code title={item.path}>{label(item)}</code>
                  <span class="faint small">{item.reason}{#if item.page}, on <a href={docHref(item.page)}>{item.page}</a>{/if}</span>
                </li>
              {/each}
              {#if more('skipped')}<li class="faint small">and {more('skipped')} more</li>{/if}
            </ul>
          </details>
        {/if}

        {#if report.unresolved.length > 0}
          <details open data-testid="import-unresolved">
            <summary>Links left as words ({report.unresolved.length + more('unresolved')})</summary>
            <p class="faint small">Nothing in the export was at the other end, so the words stay and the link does not.</p>
            <ul>
              {#each report.unresolved as link, i (i)}
                <li>
                  “{link.text}” on <a href={docHref(link.page)}>{link.page}</a>
                  <span class="faint small">pointed at <code>{link.href}</code></span>
                </li>
              {/each}
              {#if more('unresolved')}<li class="faint small">and {more('unresolved')} more</li>{/if}
            </ul>
          </details>
        {/if}

        {#each [
          { key: 'failed', title: 'Pages that could not be read', items: report.failed },
          { key: 'warnings', title: 'Worth a second look', items: report.warnings },
          { key: 'kept', title: 'Deleted here since the last import, left deleted', items: report.kept },
          { key: 'missing', title: 'No longer in the export, left as they are', items: report.missing },
        ] as section (section.key)}
          {#if section.items.length > 0}
            <details open>
              <summary>{section.title} ({section.items.length + more(section.key)})</summary>
              <ul>
                {#each section.items as item (item.path)}
                  <li>
                    {#if item.page}<a href={docHref(item.page)}>{item.page}</a>{:else}<code>{item.path}</code>{/if}
                    <span class="faint small">{item.reason}</span>
                  </li>
                {/each}
                {#if more(section.key)}<li class="faint small">and {more(section.key)} more</li>{/if}
              </ul>
            </details>
          {/if}
        {/each}

        {#if report.ignored.length > 0}
          <details>
            <summary>Passed over ({report.ignored.length + more('ignored')})</summary>
            <p class="faint small">The export's own files, second copies, and anything unsafe.</p>
            <ul>
              {#each report.ignored as item (item.path)}
                <li><code>{item.path}</code> <span class="faint small">{item.reason}</span></li>
              {/each}
            </ul>
          </details>
        {/if}
      {/if}
    </section>
    <FolderShareDialog folder={current.folder} bind:open={sharing} anchor={shareButton} />
  {/if}

  <form onsubmit={submit}>
    <div
      class="dropzone"
      class:dragging
      role="button"
      tabindex="0"
      ondragover={(e) => { e.preventDefault(); dragging = true; }}
      ondragleave={() => (dragging = false)}
      ondrop={drop}
      onclick={() => input?.click()}
      onkeydown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); input?.click(); } }}
    >
      {#if file}
        <p><strong>{file.name}</strong> <span class="faint small">{size(file.size)}</span></p>
        <p class="faint small">Click to choose another</p>
      {:else}
        <p>Drop the export’s .zip here, or click to choose it</p>
        <p class="faint small">Notion, Confluence, Obsidian or markdown, Google Drive</p>
      {/if}
      <input
        bind:this={input}
        type="file"
        accept=".zip,application/zip"
        hidden
        aria-label="Export archive"
        onchange={(e) => pick((e.currentTarget as HTMLInputElement).files)}
      />
    </div>

    <Field label="Folder in Raw" optional hint="Leave empty to name it after the export, under imports/. Import a newer export into the same folder to update its pages.">
      {#snippet children(a)}<input {...a} class="input" bind:value={folder} placeholder="imports/…" />{/snippet}
    </Field>

    <button class="btn btn-primary" disabled={uploading || !file}>
      {uploading ? `Uploading… ${Math.round(uploaded * 100)}%` : 'Import'}
    </button>
  </form>

  <details class="how">
    <summary>How to export</summary>
    <dl>
      <dt>Notion</dt>
      <dd>Settings → Export all workspace content (or a page’s ⋯ menu → Export). Choose <em>Markdown &amp; CSV</em>,
        include subpages, and include files and images so the pages keep their pictures.</dd>
      <dt>Confluence</dt>
      <dd>Space settings → Export space → <em>HTML</em>.</dd>
      <dt>Obsidian, or any folder of markdown</dt>
      <dd>Zip the vault or the folder.</dd>
      <dt>Google Drive</dt>
      <dd>Select the files or a folder and choose Download: Google Docs arrive as Word files, which are read with
        their headings, lists and tables. Spreadsheets and slides are listed as not brought over.</dd>
    </dl>
  </details>

  {#if history.length > 0}
    <section class="history">
      <h2>Your imports</h2>
      <div class="table-wrap">
        <table class="table">
          <thead>
            <tr>
              <th scope="col">Archive</th>
              <th scope="col">Folder</th>
              <th scope="col">Status</th>
              <th scope="col">Started</th>
              <th scope="col"><span class="sr-only">Actions</span></th>
            </tr>
          </thead>
          <tbody>
            {#each history as job (job.id)}
              <tr>
                <td><a href="/import?id={job.id}">{job.archive}</a></td>
                <td><a href={folderLink(job)}>{job.folder}</a></td>
                <td class="small">
                  {#if job.status === 'failed'}
                    <span class="warn">failed</span>
                  {:else if job.status === 'done' && job.summary}
                    <span class="faint">{plural(job.summary.created, 'new page')}{#if job.summary.updated}, {job.summary.updated} updated{/if}</span>
                  {:else}
                    <span class="faint">{job.status}</span>
                  {/if}
                </td>
                <td class="faint small">{new Date(job.created_at).toLocaleDateString()}</td>
                <td><button class="btn" type="button" onclick={() => again(job)}>Import a newer export here</button></td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </section>
  {/if}
</div>

<style>
  /* One root, like every other page. */
  .page { display: flex; flex-direction: column; gap: var(--space-5); }
  .page > h1 { margin: 0; }
  .page > p { margin: 0; }
  form { display: grid; gap: var(--space-4); }
  form > .btn { justify-self: start; }

  .dropzone {
    border: 2px dashed var(--border);
    border-radius: 10px;
    padding: 2.5rem 1rem;
    text-align: center;
    cursor: pointer;
    background: var(--bg-raised);
  }
  .dropzone:hover, .dropzone.dragging { border-color: var(--accent); background: var(--bg-code); }
  .dropzone p { margin: 0.15rem 0; overflow-wrap: anywhere; }

  .job {
    display: flex; flex-direction: column; gap: var(--space-3);
    padding: var(--space-4); border: 1px solid var(--border); border-radius: 10px; background: var(--bg-raised);
  }
  .job header { display: flex; flex-wrap: wrap; align-items: baseline; gap: var(--space-2) var(--space-3); }
  .job h2 { font-size: var(--step-1); margin: 0; overflow-wrap: anywhere; }
  .job p { margin: 0; }
  .bar { height: 0.5rem; border-radius: 999px; background: var(--bg-code); overflow: hidden; }
  .bar > div { height: 100%; background: var(--accent); transition: width 0.3s ease; }
  .actions { display: flex; flex-wrap: wrap; gap: var(--space-2); }
  details summary { cursor: pointer; }
  details ul { margin: var(--space-2) 0 0; padding-left: 1.2rem; display: grid; gap: 0.25rem; }
  details li { overflow-wrap: anywhere; }
  details > p { margin: var(--space-2) 0 0; }
  .warn { color: var(--warn); }

  .how summary { color: var(--text-muted); }
  .how dl { margin: var(--space-3) 0 0; display: grid; gap: var(--space-2); }
  .how dt { font-weight: 600; }
  .how dd { margin: 0 0 var(--space-2); }

  .history h2 { font-size: var(--step-1); margin: 0 0 var(--space-3); }
  .history .btn { white-space: nowrap; }
</style>
