<script lang="ts">
  import { pageTitle } from '$lib/title';
  import { api } from '$lib/api';
  import { docHref } from '$lib/address';
  import Field from '$lib/Field.svelte';
  import { toast } from '$lib/toast.svelte';
  import { tree } from '$lib/tree.svelte';
  import { cutShortWords, isRecording, transcriptionWords, uploadRecording, waitForPage } from '$lib/recordings';
  import { ApiError, type Ingestion, type IngestResult, type TranscriptionPolicy, type UploadFailure } from '$lib/types';

  // Uploading is how source material enters raw. The page states that plainly,
  // because the difference between raw and wiki is the one thing a new user
  // has to understand and the one thing no UI convention conveys.

  let files = $state<File[]>([]);
  let dragging = $state(false);
  let busy = $state(false);
  let error = $state<string | null>(null);
  let ingested = $state<IngestResult[]>([]);
  let failed = $state<UploadFailure[]>([]);

  let pasteTitle = $state('');
  let pasteSource = $state('');
  let pasteBody = $state('');

  let history = $state<Ingestion[]>([]);
  let input: HTMLInputElement;

  // Audio and video go up in pieces, each with its own progress: a recording
  // of a meeting is hundreds of megabytes, and one cut off part-way carries
  // on from where it stopped when it is picked again.
  let policy = $state<TranscriptionPolicy | null>(null);
  let sending = $state<Record<string, number>>({});
  const recordings = $derived(files.filter(isRecording));
  api.transcription().then((p) => (policy = p)).catch(() => (policy = null));

  loadHistory();

  // While anything recorded is still being transcribed, the history looks again
  // now and then, so its status moves without a reload.
  $effect(() => {
    if (!history.some((h) => h.transcription === 'queued' || h.transcription === 'transcribing' || h.transcription === 'uploading')) return;
    const id = setInterval(loadHistory, 5000);
    return () => clearInterval(id);
  });

  async function loadHistory() {
    try {
      history = (await api.ingestions()).ingestions;
    } catch {
      // The history is context, not the task. A failure here must not block
      // the upload the person came to do.
      history = [];
    }
  }

  function pick(list: FileList | null) {
    if (list) files = [...files, ...Array.from(list)];
  }

  function drop(event: DragEvent) {
    event.preventDefault();
    dragging = false;
    pick(event.dataTransfer?.files ?? null);
  }

  async function submitFiles(event: SubmitEvent) {
    event.preventDefault();
    if (files.length === 0) return;
    busy = true;
    error = null;
    try {
      const media = policy?.recordings !== false ? files.filter(isRecording) : [];
      const rest = files.filter((f) => !media.includes(f));
      const result = rest.length > 0 ? await api.upload(rest) : { ingested: [], failed: [] };
      ingested = result.ingested ?? [];
      failed = result.failed ?? [];
      for (const file of media) {
        const key = file.name + file.size;
        sending = { ...sending, [key]: 0 };
        try {
          const rec = await waitForPage((await uploadRecording(file, (sent, total) => (sending = { ...sending, [key]: sent / total }))).id);
          ingested = [...ingested, {
            ingestion_id: rec.id, document_id: rec.document_id ?? '', address: rec.address ?? '', title: rec.title,
            // A file cut short is said first: what it holds, and to download it again.
            converter: 'transcription', warning: cutShortWords(rec) ?? transcriptionWords(rec),
          }];
        } catch (err) {
          failed = [...failed, { filename: file.name, error: err instanceof ApiError ? err.message : 'The upload did not reach the server. Pick the same file again to carry on.' }];
        } finally {
          const { [key]: _, ...others } = sending;
          sending = others;
        }
      }
      files = [];
      if (input) input.value = '';
      if (ingested.length > 0) {
        // The sidebar's Raw tree is cached; what was just filed belongs in it.
        tree.invalidate('raw');
        toast.success(`${ingested.length} file${ingested.length === 1 ? '' : 's'} filed into Raw`);
      }
      await loadHistory();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'The upload failed.';
    } finally {
      busy = false;
    }
  }

  async function submitPaste(event: SubmitEvent) {
    event.preventDefault();
    busy = true;
    error = null;
    try {
      const result = await api.ingestText({
        title: pasteTitle,
        content: pasteBody,
        source: pasteSource || undefined,
      });
      ingested = [result];
      failed = [];
      pasteTitle = pasteSource = pasteBody = '';
      tree.invalidate('raw');
      toast.success(`Filed “${result.title}” into Raw`);
      await loadHistory();
    } catch (err) {
      error = err instanceof ApiError ? err.message : 'Could not file that.';
    } finally {
      busy = false;
    }
  }

  function size(bytes: number): string {
    if (bytes < 1024) return `${bytes} B`;
    if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
    return `${(bytes / 1024 / 1024).toFixed(1)} MB`;
  }
</script>

<svelte:head><title>{pageTitle('Add source material')}</title></svelte:head>

<div class="page">
  <h1 class="page-title">Add source material</h1>
  <p class="muted">
    Everything you add here lands in <span class="space-badge space-raw">Raw</span> exactly as it arrived.
    Raw is never edited: write what you conclude in <span class="space-badge space-wiki">Wiki</span>, and
    link back to the source.
  </p>
  <p class="muted">
    Moving a whole workspace from Notion, Confluence, Obsidian or Google Drive?
    <a href="/import">Import its export</a> instead, and its pages keep their folders and links.
  </p>

  {#if error}<p class="notice notice-error" role="alert">{error}</p>{/if}

  {#if ingested.length > 0 || failed.length > 0}
    <div class="notice" data-testid="upload-result" role="status">
      {#if ingested.length > 0}
        <p><strong>Filed into Raw:</strong></p>
        <ul>
          {#each ingested as item (item.ingestion_id)}
            <li>
              {#if item.address}<a href={docHref(item.address)}>{item.title}</a>{:else}<span>{item.title}</span>{/if}
              <span class="addr faint small">{item.address}</span>
              {#if item.warning}
                <span class="warn small">⚠ {item.warning}</span>
              {/if}
            </li>
          {/each}
        </ul>
      {/if}
      {#if failed.length > 0}
        <p><strong>Could not be read:</strong></p>
        <ul>
          {#each failed as item (item.filename)}
            <li>
              <code>{item.filename}</code>
              <span class="faint small">{item.error}</span>
            </li>
          {/each}
        </ul>
        <p class="faint small">
          The originals are stored regardless, so nothing was lost and they can be converted later.
        </p>
      {/if}
    </div>
  {/if}

  <form onsubmit={submitFiles}>
    <div
      class="dropzone"
      class:dragging
      role="button"
      tabindex="0"
      ondragover={(e) => { e.preventDefault(); dragging = true; }}
      ondragleave={() => (dragging = false)}
      ondrop={drop}
      onclick={() => input.click()}
      onkeydown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); input.click(); } }}
    >
      <p>Drop files here, or click to choose</p>
      <p class="faint small">
        Markdown, PDF, Word, HTML, CSV, JSON, plain text{#if policy?.recordings !== false}; audio and video, {policy?.enabled ? 'transcribed with who spoke when' : 'kept with a page of their own'}{/if}
      </p>
      <input
        bind:this={input}
        type="file"
        multiple
        hidden
        aria-label="Files to upload"
        onchange={(e) => pick((e.currentTarget as HTMLInputElement).files)}
      />
    </div>

    {#if recordings.length > 0 && policy?.notice}
      <p class="notice small" class:notice-warn={policy.retained} data-testid="recording-notice">
        {#if policy.retained}<strong>Tell the people in these recordings:</strong>{/if}
        {policy.notice}
      </p>
    {/if}

    {#if files.length > 0}
      <ul class="filelist" data-testid="pending-files">
        {#each files as file, i (file.name + i)}
          <li>
            <span>{file.name}</span>
            {#if sending[file.name + file.size] !== undefined}
              <span class="bar" role="progressbar" aria-label="Sending {file.name}" aria-valuemin={0} aria-valuemax={100}
                aria-valuenow={Math.round(sending[file.name + file.size] * 100)}>
                <span style:width="{Math.round(sending[file.name + file.size] * 100)}%"></span>
              </span>
            {/if}
            <span class="faint small">{size(file.size)}</span>
            <button
              type="button"
              class="btn"
              onclick={() => (files = files.filter((_, j) => j !== i))}
            >Remove</button>
          </li>
        {/each}
      </ul>
    {/if}

    <button class="btn btn-primary" disabled={busy || files.length === 0}>
      {busy ? 'Uploading…' : `Upload ${files.length || ''}`.trim()}
    </button>
  </form>

  <details class="paste">
    <summary>Or paste something</summary>
    <form onsubmit={submitPaste}>
      <Field label="What is it">
        {#snippet children(a)}<input {...a} class="input" bind:value={pasteTitle} placeholder="Acme renewal email" required />{/snippet}
      </Field>
      <Field label="Where it came from" optional>
        {#snippet children(a)}<input {...a} class="input" bind:value={pasteSource} placeholder="https://… or a person" />{/snippet}
      </Field>
      <Field label="Content">
        {#snippet children(a)}<textarea {...a} class="input" rows="10" bind:value={pasteBody} required></textarea>{/snippet}
      </Field>
      <button class="btn btn-primary" disabled={busy}>File into Raw</button>
    </form>
  </details>

  {#if history.length > 0}
    <section class="history">
      <h2>Recently added</h2>
      <div class="table-wrap">
      <table class="table">
        <thead>
          <tr>
            <th scope="col">File</th>
            <th scope="col" class="num">Size</th>
            <th scope="col">Status</th>
            <th scope="col">Added</th>
          </tr>
        </thead>
        <tbody>
          {#each history as row (row.id)}
            <tr>
              <td>
                {#if row.address}
                  <a href={docHref(row.address)}>{row.filename}</a>
                {:else}
                  <span>{row.filename}</span>
                {/if}
              </td>
              <td class="faint small num">{size(row.byte_size)}</td>
              <td>
                {#if row.transcription}
                  <span class="small" class:warn={row.transcription === 'failed'} class:faint={row.transcription !== 'failed'} title={row.error}>
                    {transcriptionWords({ status: row.transcription, progress: row.progress, error: row.error })}
                  </span>
                {:else if row.status === 'failed'}
                  <span class="warn small" title={row.error}>failed</span>
                {:else}
                  <span class="faint small">{row.status}</span>
                {/if}
              </td>
              <td class="faint small">{new Date(row.created_at).toLocaleDateString()}</td>
            </tr>
          {/each}
        </tbody>
      </table>
      </div>
    </section>
  {/if}
</div>

<style>
  /* One root, like every other page: the layout centres a single child of
     main, and several roots become side-by-side columns. */
  .page { display: flex; flex-direction: column; gap: var(--space-5); }
  .page > h1 { margin: 0; }
  .page > p { margin: 0; }
  form { display: grid; gap: var(--space-4); }
  /* A grid stretches its children, which turned the submit button into a
     full-width slab. */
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
  .dropzone p { margin: 0.15rem 0; }

  .filelist { list-style: none; padding: 0; margin: 0; display: grid; gap: 0.35rem; }
  .filelist li {
    display: flex; align-items: center; gap: 0.75rem;
    padding: 0.4rem 0.6rem; background: var(--bg-code); border-radius: 6px;
  }
  .filelist li span:first-child { flex: 1; overflow-wrap: anywhere; }
  .bar { flex: 0 0 6rem; height: 0.4rem; border-radius: 999px; background: var(--bg-raised); overflow: hidden; }
  .bar > span { display: block; height: 100%; background: var(--accent); transition: width 0.3s ease; }

  .warn { color: var(--warn); }
  /* A warning can be a sentence, a file cut short saying what to do: on its own line,
     under the page it is about. */
  [data-testid='upload-result'] li .warn { display: block; margin-top: 0.15rem; }

  .paste { margin: 0; }
  .paste summary { cursor: pointer; color: var(--text-muted); }

  .history h2 { font-size: var(--step-1); margin: 0 0 var(--space-3); }
</style>
