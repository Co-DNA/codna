import { ApiError } from './types';
import { readEvents } from './chat';
import type { Kept, PageState, Refresher, StateChange } from './dashboard';
import { viewAs } from './viewAs.svelte';
import type {
  CheckMark,
  Gap,
  CheckPowers,
  DocCheck,
  Agent, AgentAnswers, AgentAsking, AgentPage, AgentQuestion, AiWeekTool, AiWritten, Backlink, DataSource, DocumentReads, Doc, DocumentStatus, FolderEntry, GraphData, FolderShare, Grant, LinkDecision, Notification, RecentGrant, Revision,
  Automation, AutomationInput, AutomationRun, ModelChoices, ModelUse, OwnModelKeys, Reach, TryResult, Connection, ConnectionInput, ConnectionsPage, ReceivedRequest, LaterStep, OAuthApp, Group, ImportJob, Ingestion, IngestResult, Instance, TeamsProgress,
  CommentThread, EditSuggestion, LinkCandidate, LinkSuggestion, Member, MeetingInvite, MeetingInviteResult, MeetingPart, PageFile, Person, Recording,
  TranscriptionPolicy, Voice,
  ChatContext, ChatConversation, ChatEvent, ChatMemory, ChatState, ChatSub, KeeperState, ImproveInput, ImproveSetup, Improvement, Question, SearchResult, SharePreview, ShareResult, Space, SpeechInfo, TreeResponse, UploadFailure, User,
} from './types';

async function request<T>(path: string, init: RequestInit = {}): Promise<T> {
  const response = await fetch(`/api${path}`, {
    ...init,
    // Sessions are cookie-based, so every request must carry them.
    credentials: 'same-origin',
    headers: {
      ...(init.body ? { 'Content-Type': 'application/json' } : {}),
      // Reading routes answer as the agent; anything else refuses a change.
      ...(viewAs.agent ? { 'X-Codna-View-As': viewAs.agent.slug } : {}),
      ...init.headers,
    },
  });

  if (response.status === 204) return undefined as T;

  const text = await response.text();
  const body = text ? JSON.parse(text) : null;

  if (!response.ok) {
    const err = body?.error ?? {};
    throw new ApiError(response.status, err.code ?? 'unknown', err.message ?? response.statusText);
  }
  return body as T;
}

const json = (body: unknown) => JSON.stringify(body);

export const api = {
  /* auth */
  login: (email: string, password: string) =>
    request<{ user: User }>('/auth/login', { method: 'POST', body: json({ email, password }) }),
  logout: () => request<void>('/auth/logout', { method: 'POST' }),
  me: () => request<{ user: User }>('/auth/me'),
  changePassword: (current_password: string, new_password: string) =>
    request<void>('/auth/password', { method: 'POST', body: json({ current_password, new_password }) }),

  /** What this person is called, wherever their name is shown. */
  setName: (name: string) =>
    request<{ user: User }>('/auth/name', { method: 'POST', body: json({ name }) }),

  /** Which CoDNA this is, and how to connect an agent to it. */
  instance: () => request<Instance>('/instance'),

  /** How a page or one of the person's chat answers reads aloud: how many
   *  pieces, each fetched as audio from its own address (listen.ts). */
  speech: (kind: 'page' | 'answer', id: string) =>
    request<SpeechInfo>(kind === 'page' ? `/documents/${encodeURIComponent(id)}/speech` : `/chat/messages/${encodeURIComponent(id)}/speech`),

  /* documents */
  list: (params: {
    space?: Space; path?: string; tags?: string; status?: DocumentStatus;
    sort?: 'updated' | 'title'; limit?: number; offset?: number;
    /** The restore listing: tombstones the caller may bring back. */
    deleted?: boolean;
    /** Only what is directly in `path`, not what is beneath it. */
    exact?: boolean;
  } = {}) =>
    request<{ documents: Doc[] }>(
      `/documents?${query({ ...params, deleted: params.deleted ? 'true' : undefined, exact: params.exact ? '1' : undefined })}`,
    ),
  /** One level of a space: subfolders and the documents directly in a folder. */
  tree: (space: Space, path = '') =>
    request<TreeResponse>(`/documents/tree?${query({ space, path })}`),
  /** Every folder of a space that holds something the caller can read,
   *  for choosing one by name. */
  folders: (space: Space) =>
    request<{ space: Space; folders: FolderEntry[] }>(`/folders?${query({ space })}`),
  get: (id: string) => request<{ document: Doc }>(`/documents/${id}`),
  byAddress: (address: string) =>
    request<{ document: Doc }>(`/documents/by-address?address=${encodeURIComponent(address)}`),
  /** `frontmatter_in_content`: the `---` block at the top of `content` is the page's frontmatter,
   *  and one whose YAML does not read is refused rather than kept as text (docs/adr/0049). */
  create: (body: {
    space: Space; title: string; content: string; path?: string; slug?: string; tags?: string[];
    status?: DocumentStatus; frontmatter_in_content?: boolean;
  }) => request<{ document: Doc }>('/documents', { method: 'POST', body: json(body) }),
  update: (
    id: string,
    body: {
      title?: string; content?: string; tags?: string[]; status?: DocumentStatus;
      change_summary?: string; expected_version?: number; frontmatter_in_content?: boolean;
    },
  ) => request<{ document: Doc }>(`/documents/${id}`, { method: 'PATCH', body: json(body) }),
  remove: (id: string) => request<void>(`/documents/${id}`, { method: 'DELETE' }),
  restore: (id: string) => request<{ document: Doc }>(`/documents/${id}/restore`, { method: 'POST' }),
  move: (id: string, address: string) =>
    request<{ document: Doc }>(`/documents/${id}/move`, { method: 'POST', body: json({ address }) }),

  history: (id: string) => request<{ revisions: Revision[] }>(`/documents/${id}/history`),
  revision: (id: string, version: number) =>
    request<{ revision: Revision }>(`/documents/${id}/revisions/${version}`),
  /** The page as an AI tool reading it for this person receives it from
   *  get_document; viewing as an agent, as that agent does. */
  asAgent: (id: string) => request<{ text: string }>(`/documents/${id}/as-agent`),
  /** What AI tools wrote into the page through accepted suggestions. */
  aiWritten: (id: string) => request<{ accepted: AiWritten[] }>(`/documents/${id}/ai-written`),
  /** What read a page: by AI tool, and your own (docs/adr/0033). */
  reads: (id: string) => request<{ reads: DocumentReads }>(`/documents/${id}/reads`),
  /** What your own AI tools read and edited in the last seven days. */
  aiWeek: () => request<{ tools: AiWeekTool[] }>('/me/ai-week'),
  diff: (id: string, from: number, to: number) =>
    request<{ from: number; to: number; unified: string }>(`/documents/${id}/diff?from=${from}&to=${to}`),
  backlinks: (id: string) => request<{ backlinks: Backlink[] }>(`/documents/${id}/backlinks`),
  /** Every page and the links among them, or one `space`'s alone; with
   *  `around`, the pages within `depth` links of one. */
  graph: (params: { around?: string; depth?: number; space?: Space } = {}) =>
    request<GraphData>(`/graph?${query(params)}`),

  /* search */
  search: (params: {
    q: string; space?: string; tags?: string; path?: string;
    status?: DocumentStatus | 'any'; page?: number; per_page?: number;
    /** By words alone, where search by meaning is on (adr/0064): for a
     *  search made as someone types, which has half a word to go on. */
    words?: boolean;
  }) => request<SearchResult>(`/search?${query(params)}`),

  /* links between documents */
  linkCandidates: (id: string, limit = 10) =>
    request<{ candidates: LinkCandidate[] }>(`/documents/${id}/link-candidates?limit=${limit}`),
  proposeLink: (id: string, body: { target: string; rationale?: string }) =>
    request<{ suggestion: LinkSuggestion }>(`/documents/${id}/link-suggestions`, {
      method: 'POST', body: json(body),
    }),

  /* sharing */
  access: (id: string) =>
    request<{ access: Grant[]; holds_data_from?: DataSource[] }>(`/documents/${id}/access`),
  sharePreview: (id: string, recipient: string, permission = 'read') =>
    request<SharePreview>(`/documents/${id}/share/preview`, {
      method: 'POST', body: json({ recipient, permission }),
    }),
  share: (body: {
    documents: string[]; recipient: string; permission?: string; declined?: string[];
  }) => request<ShareResult>('/share', { method: 'POST', body: json(body) }),
  /** Every active document carrying all of the tags, as far as the caller may share it. */
  shareByTag: (body: { tags: string[]; recipient: string; permission?: 'read' | 'write' }) =>
    request<ShareResult>('/share/by-tag', { method: 'POST', body: json(body) }),
  revoke: (id: string, principal: string) =>
    request<void>(`/documents/${id}/access?principal=${encodeURIComponent(principal)}`, {
      method: 'DELETE',
    }),
  recentAccess: () => request<{ granted: RecentGrant[] }>('/me/recent-access'),

  /* a page's files */
  /** Adds one file to a page; answers with the href to write in it. */
  uploadFile: async (docId: string, file: File): Promise<PageFile> => {
    const form = new FormData();
    form.append('file', file, file.name || 'image');
    const response = await fetch(`/api/documents/${docId}/files`, {
      method: 'POST',
      body: form,
      credentials: 'same-origin',
    });
    const text = await response.text();
    const body = text ? JSON.parse(text) : null;
    if (!response.ok) {
      const err = body?.error ?? {};
      throw new ApiError(response.status, err.code ?? 'unknown', err.message ?? response.statusText);
    }
    return body as PageFile;
  },
  files: (docId: string) => request<{ files: PageFile[] }>(`/documents/${docId}/files`),
  /** What keeps a dashboard's numbers current (adr/0036): null when no
   *  automation has written the page. */
  refresher: (docId: string) => request<{ refresher: Refresher | null }>(`/documents/${docId}/refresher`),
  /** What a dashboard keeps of what people change in it (adr/0042). */
  documentState: (docId: string, drawing?: string) =>
    request<PageState>(`/documents/${docId}/state${drawing ? `?drawing=${encodeURIComponent(drawing)}` : ''}`),
  /** Changes it: keys set, added to or taken out. `drawing` names the
   *  drawing that asked, when one did. */
  changeDocumentState: (docId: string, changes: StateChange[], drawing?: string, on?: string) =>
    request<{ kept: Kept[] }>(`/documents/${docId}/state`, { method: 'POST', body: json({ changes, drawing, on }) }),
  /** Publishes the drawing a page shows again as this person's own. */
  adoptDrawing: (docId: string, drawing: string) =>
    request<{ unnamed?: string[]; carried?: string[] }>(`/documents/${docId}/drawing/adopt`, { method: 'POST', body: json({ drawing }) }),
  /** Names a data page for a drawing this person published: the link called
   *  `name`, leading to the page `document` as the page showed it. */
  nameDrawingSource: (docId: string, drawing: string, name: string, document: string) =>
    request<{ named: string }>(`/documents/${docId}/drawing/sources`, { method: 'POST', body: json({ drawing, name, document }) }),
  /** Takes one key out, or all of them. */
  clearDocumentState: (docId: string, key?: string) =>
    request<{ cleared: number }>(`/documents/${docId}/state${key === undefined ? '' : `?key=${encodeURIComponent(key)}`}`, { method: 'DELETE' }),

  /* ingestion */
  // Not routed through request(): a multipart body must not get a JSON
  // content-type, and the browser has to set its own multipart boundary.
  upload: async (files: File[]): Promise<{ ingested: IngestResult[]; failed: UploadFailure[] }> => {
    const form = new FormData();
    for (const file of files) form.append('file', file);

    const response = await fetch('/api/ingest/upload', {
      method: 'POST', body: form, credentials: 'same-origin',
    });
    const text = await response.text();
    const body = text ? JSON.parse(text) : null;
    if (!response.ok) {
      const err = body?.error ?? {};
      throw new ApiError(response.status, err.code ?? 'unknown', err.message ?? response.statusText);
    }
    return body;
  },
  ingestText: (body: { title: string; content: string; source?: string; format?: string }) =>
    request<IngestResult>('/ingest/text', { method: 'POST', body: json(body) }),
  ingestions: () => request<{ ingestions: Ingestion[] }>('/me/ingestions'),
  /** How fetching Teams recordings goes, for Home. */
  teamsProgress: () => request<TeamsProgress>('/me/teams'),

  /** Uploads an export archive and queues its import. XMLHttpRequest rather
   *  than fetch, because an archive can be hundreds of megabytes and the
   *  page should say how much of it has gone up. The folder goes first: the
   *  server reads the body as a stream. */
  startImport: (file: File, folder: string, onProgress?: (fraction: number) => void): Promise<ImportJob> =>
    new Promise((resolve, reject) => {
      const form = new FormData();
      if (folder.trim()) form.append('folder', folder.trim());
      form.append('file', file);
      const xhr = new XMLHttpRequest();
      xhr.open('POST', '/api/imports');
      xhr.withCredentials = true;
      xhr.upload.onprogress = (e) => {
        if (e.lengthComputable && onProgress) onProgress(e.loaded / e.total);
      };
      xhr.onload = () => {
        let body: { import?: ImportJob; error?: { code?: string; message?: string } } | null = null;
        try {
          body = xhr.responseText ? JSON.parse(xhr.responseText) : null;
        } catch {
          body = null;
        }
        if (xhr.status >= 200 && xhr.status < 300 && body?.import) resolve(body.import);
        else if (xhr.status === 413) reject(new ApiError(413, 'too_large', 'The archive is larger than this server accepts.'));
        else reject(new ApiError(xhr.status, body?.error?.code ?? 'unknown', body?.error?.message ?? 'The upload failed.'));
      };
      xhr.onerror = () => reject(new ApiError(0, 'network', 'The upload did not reach the server.'));
      xhr.send(form);
    }),
  imports: () => request<{ imports: ImportJob[] }>('/imports'),

  /* recordings (docs/transcription.md) */
  /** What people are told before recording: whether recordings are transcribed here, and the
   *  service's notice while it keeps them. */
  transcription: () => request<TranscriptionPolicy>('/transcription'),
  createRecording: (body: { title?: string; filename: string; source: 'upload' | 'browser'; size?: number }) =>
    request<{ recording: Recording }>('/recordings', { method: 'POST', body: json(body) }),
  recording: (id: string) => request<{ recording: Recording }>(`/recordings/${encodeURIComponent(id)}`),
  recordings: (unfinished = false) =>
    request<{ recordings: Recording[] }>(`/recordings${unfinished ? '?unfinished=true' : ''}`),
  /** Sends piece n of a recording. A 409 names the piece the server waits for, in `next`. */
  putPiece: async (id: string, n: number, piece: Blob, signal?: AbortSignal): Promise<Recording> => {
    const response = await fetch(`/api/recordings/${encodeURIComponent(id)}/pieces/${n}`, {
      method: 'PUT', body: piece, credentials: 'same-origin', signal,
      headers: { 'Content-Type': 'application/octet-stream' },
    });
    const text = await response.text();
    let body: { recording?: Recording; next?: number; error?: { code?: string; message?: string } } | null = null;
    try {
      body = text ? JSON.parse(text) : null;
    } catch {
      body = null;
    }
    if (!response.ok) {
      const err = new ApiError(response.status, body?.error?.code ?? 'unknown', body?.error?.message ?? response.statusText);
      (err as ApiError & { next?: number }).next = body?.next;
      throw err;
    }
    return body!.recording!;
  },
  finishRecording: (id: string, pieces: number) =>
    request<{ recording: Recording }>(`/recordings/${encodeURIComponent(id)}/finish`, { method: 'POST', body: json({ pieces }) }),
  transcribeAgain: (id: string) =>
    request<{ recording: Recording }>(`/recordings/${encodeURIComponent(id)}/transcribe`, { method: 'POST' }),
  discardRecording: (id: string) => request<void>(`/recordings/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  /** Says who a speaker of a page's transcript is, by someone who can read it: every
   *  paragraph of theirs carries the name, as the page's next version (adr/0067). */
  /** With `remember`, and a recording that came with a voiceprint of the speaker, their
   *  voice is kept with the name and named in this person's later recordings; without, what
   *  was kept of this speaker is forgotten. `voiced` says whether there was a voiceprint,
   *  `remembered` how many of this recording's are kept under the name now. */
  nameSpeaker: (documentId: string, speaker: string, name: string, remember = true) =>
    request<{ recording: Recording; voiced: boolean; remembered: number }>(
      `/documents/${encodeURIComponent(documentId)}/speakers`, { method: 'POST', body: json({ speaker, name, remember }) }),
  /** The people this person named, whose voices are remembered for them (adr/0067). */
  voices: () => request<{ voices: Voice[] }>('/voices'),
  /** Forgets every voiceprint kept under a name. The name goes in the body: addresses are logged. */
  forgetVoice: (name: string) => request<void>('/voices/forget', { method: 'POST', body: json({ name }) }),
  importJob: (id: string) => request<{ import: ImportJob }>(`/imports/${encodeURIComponent(id)}`),

  /* meetings (docs/meetings.md) */
  /** Starts a meeting and files its page; join_url opens the call for the one who started it. */
  /** Starts a meeting now, or with `plan`, plans it for a time: its page at once, its call
   *  shortly before that time. */
  startMeeting: (title: string, plan?: { starts_at: string; time_zone: string }) =>
    request<{ recording: Recording; join_url?: string }>('/meetings', { method: 'POST', body: json({ title, ...plan }) }),
  /** A link, good once and for a few minutes, that opens the call of the meeting a page holds. */
  joinMeeting: (documentId: string) =>
    request<{ url: string; expires_at?: string }>(`/documents/${encodeURIComponent(documentId)}/meeting/join`, { method: 'POST' }),
  endMeeting: (documentId: string) =>
    request<void>(`/documents/${encodeURIComponent(documentId)}/meeting/end`, { method: 'POST' }),
  /** Gives a planned meeting another time, before its call opens, by whoever planned it. */
  moveMeeting: (documentId: string, plan: { starts_at: string; time_zone: string }) =>
    request<{ recording: Recording }>(`/documents/${encodeURIComponent(documentId)}/meeting/move`, { method: 'POST', body: json(plan) }),
  /** Has what was said so far in a meeting transcribed now, while the call goes on. */
  transcribeMeeting: (documentId: string) =>
    request<MeetingPart>(`/documents/${encodeURIComponent(documentId)}/meeting/transcribe`, { method: 'POST' }),
  /** A new name for a meeting, by whoever started it. */
  renameMeeting: (documentId: string, title: string) =>
    request<{ recording: Recording }>(`/documents/${encodeURIComponent(documentId)}/meeting`, { method: 'PATCH', body: json({ title }) }),
  /** Shares the meeting's page with people or groups, and invites each person in them. */
  inviteToMeeting: (documentId: string, recipients: string[]) =>
    request<MeetingInviteResult>(`/documents/${encodeURIComponent(documentId)}/meeting/invite`, { method: 'POST', body: json({ recipients }) }),
  /** Invitations to meetings still on, not yet answered. */
  meetingInvites: () => request<{ invites: MeetingInvite[] }>('/me/meeting-invites'),
  /** A meeting's page, by the meeting's id, for whoever can read it. */
  meetingPage: (id: string) =>
    request<{ document_id: string; address: string; title: string }>(`/meetings/${encodeURIComponent(id)}`),

  /** Shares a folder of the caller's, standing: its pages now, and the ones
   *  that arrive in it later (docs/adr/0014). */
  shareFolder: (body: { folder: string; recipient: string; permission: 'read' | 'write' }) =>
    request<{ granted: string[] }>('/folder-shares', { method: 'POST', body: json(body) }),
  /** The caller's folder shares, every folder. */
  folderShares: () => request<{ folder_shares: FolderShare[] }>('/folder-shares'),
  /** Ends a folder share; with revokeExisting, what it shared goes too. */
  unshareFolder: (folder: string, principal: string, revokeExisting: boolean) =>
    request<{ revoked: number }>(`/folder-shares?${query({ folder, principal, revoke_existing: revokeExisting })}`, {
      method: 'DELETE',
    }),

  /* groups: read here, run by the organization's managers */
  groups: () => request<{ groups: Group[] }>('/groups'),
  myGroups: () => request<{ groups: Group[] }>('/me/groups'),
  groupMembers: (id: string) => request<{ members: Member[] }>(`/groups/${id}/members`),
  /** Who the caller can name when sharing: everyone in a named group, and whoever they have
   *  shared with or been shared with by. Not the whole organisation; sorted by name, at most 500. */
  people: () => request<{ people: Person[] }>('/me/people'),
  /** The agents this person answers for: the ones they may share with. */
  myAgents: () => request<{ agents: Agent[] }>('/me/agents'),
  agentPage: (slug: string) => request<AgentPage>(`/agents/${encodeURIComponent(slug)}`),
  removeFromAgent: (slug: string, documentId: string) =>
    request<void>(`/agents/${encodeURIComponent(slug)}/knowledge/${documentId}`, { method: 'DELETE' }),
  /** Asking an agent (docs/adr/0051), for its responsible people. */
  agentAsking: (slug: string) => request<AgentAsking>(`/agents/${encodeURIComponent(slug)}/asking`),
  setAgentAsking: (slug: string, instructions: string | null, model: string | null) =>
    request<AgentAsking>(`/agents/${encodeURIComponent(slug)}/asking`, { method: 'PUT', body: json({ instructions, model }) }),
  shareAsking: (slug: string, withWhom: string) =>
    request<AgentAsking>(`/agents/${encodeURIComponent(slug)}/askers`, { method: 'POST', body: json({ with: withWhom }) }),
  unshareAsking: (slug: string, withWhom: string) =>
    request<AgentAsking>(`/agents/${encodeURIComponent(slug)}/askers/${encodeURIComponent(withWhom)}`, { method: 'DELETE' }),
  agentQuestions: (slug: string) => request<{ questions: AgentQuestion[] }>(`/agents/${encodeURIComponent(slug)}/questions`),
  /** Improve (docs/adr/0053): try a change on past work, and suggest it. */
  improveAgentSetup: (slug: string) => request<ImproveSetup>(`/agents/${encodeURIComponent(slug)}/improve`),
  improveAgent: (slug: string, input: ImproveInput) =>
    request<Improvement>(`/agents/${encodeURIComponent(slug)}/improve`, { method: 'POST', body: json(input) }),
  improveAutomationSetup: (id: string, page?: string) =>
    request<ImproveSetup>(`/automations/${encodeURIComponent(id)}/improve${page ? `?page=${encodeURIComponent(page)}` : ''}`),
  improveAutomation: (id: string, input: ImproveInput) =>
    request<Improvement>(`/automations/${encodeURIComponent(id)}/improve`, { method: 'POST', body: json(input) }),
  improvement: (id: string) => request<Improvement>(`/improvements/${encodeURIComponent(id)}`),
  /** Where an agent's answers to its questions go (docs/adr/0045). */
  agentAnswers: (slug: string) => request<AgentAnswers>(`/agents/${encodeURIComponent(slug)}/answers`),
  setAgentAnswers: (slug: string, connection: string | null) =>
    request<AgentAnswers>(`/agents/${encodeURIComponent(slug)}/answers`, { method: 'PUT', body: json({ connection }) }),

  /* automations */
  automations: () =>
    request<{ automations: Automation[]; available_triggers: string[] }>('/automations'),
  automation: (id: string) => request<{ automation: Automation }>(`/automations/${id}`),
  createAutomation: (body: AutomationInput) =>
    request<{ automation: Automation }>('/automations', { method: 'POST', body: json(body) }),
  updateAutomation: (id: string, body: AutomationInput) =>
    request<{ automation: Automation }>(`/automations/${id}`, { method: 'PATCH', body: json(body) }),
  deleteAutomation: (id: string) => request<void>(`/automations/${id}`, { method: 'DELETE' }),
  setAutomationEnabled: (id: string, enabled: boolean) =>
    request<{ automation: Automation }>(`/automations/${id}/enabled`, {
      method: 'POST', body: json({ enabled }),
    }),
  automationRuns: (id: string, limit = 20) =>
    request<{ runs: AutomationRun[] }>(`/automations/${id}/runs?limit=${limit}`),
  /** What a script may reach outside CoDNA: capabilities and connections. */
  automationReach: () => request<Reach>('/automations/connections'),
  /** Which models an automation may name, and the month's budget left; a
   *  person's own asks this month (adr/0026). */
  models: () => request<{ models: ModelChoices }>('/models'),
  ownModelUsage: () => request<{ since: string; uses: ModelUse[] }>('/models/usage'),
  /** The person's own model keys (adr/0072): set, checked again, removed; never read back. */
  ownModelKeys: () => request<OwnModelKeys>('/me/model-keys'),
  setOwnModelKey: (provider: string, key: string) =>
    request<OwnModelKeys>(`/me/model-keys/${encodeURIComponent(provider)}`, { method: 'PUT', body: json({ key }) }),
  checkOwnModelKey: (provider: string) =>
    request<OwnModelKeys>(`/me/model-keys/${encodeURIComponent(provider)}/check`, { method: 'POST' }),
  removeOwnModelKey: (provider: string) =>
    request<OwnModelKeys>(`/me/model-keys/${encodeURIComponent(provider)}`, { method: 'DELETE' }),
  /* connections: a person's own, shared for use (adr/0025) */
  connections: () => request<ConnectionsPage>('/connections'),
  createConnection: (body: ConnectionInput) =>
    request<{ connection: Connection }>('/connections', { method: 'POST', body: json(body) }),
  updateConnection: (id: string, body: ConnectionInput) =>
    request<{ connection: Connection }>(`/connections/${id}`, { method: 'PATCH', body: json(body) }),
  deleteConnection: (id: string) => request<void>(`/connections/${id}`, { method: 'DELETE' }),
  testConnection: (id: string) =>
    request<{ delivered: boolean; reason: string; sent: unknown; link?: string; signed_in_as?: string }>(`/connections/${id}/test`, { method: 'POST' }),
  connectionUses: (id: string) =>
    request<{ automations: number; enabled: number; owners: { name: string; email: string; automations: number }[]; pages?: number }>(
      `/connections/${id}/uses`,
    ),
  shareConnection: (id: string, withRef: string, permission: 'see' | 'use' = 'use') =>
    request<{ connection: Connection }>(`/connections/${id}/share`, {
      method: 'POST',
      body: json({ with: withRef, permission }),
    }),
  unshareConnection: (id: string, withRef: string) =>
    request<{ connection: Connection }>(`/connections/${id}/unshare`, { method: 'POST', body: json({ with: withRef }) }),
  /* signing in with OAuth (adr/0032): the apps a person may use */
  oauthApps: () => request<{ apps: OAuthApp[]; redirect_url: string }>('/oauth-apps'),
  /* an incoming connection's address, and what it was sent (adr/0027) */
  newConnectionAddress: (id: string) =>
    request<{ connection: Connection }>(`/connections/${id}/address`, { method: 'POST' }),
  connectionRequests: (id: string) =>
    request<{ requests: ReceivedRequest[]; kept_days: number }>(`/connections/${id}/requests`),
  /** Runs an automation by hand; with dry_run, says what it would do; with
   *  preview, reads and asks for real and says what its model wrote. */
  /** What an automation has waiting to run later, and cancelling it (adr/0031). */
  automationLaters: (id: string) => request<{ later: LaterStep[] }>(`/automations/${id}/later`),
  cancelLaters: (id: string, later?: string) =>
    request<{ cancelled: number }>(`/automations/${id}/later${later ? `?id=${later}` : ''}`, { method: 'DELETE' }),
  /** Forget what an automation keeps: one key, or all of it (adr/0029). */
  clearAutomationState: (id: string, key?: string) =>
    request<{ automation: Automation }>(`/automations/${id}/state${key ? `?key=${encodeURIComponent(key)}` : ''}`, { method: 'DELETE' }),
  runAutomation: (
    id: string,
    body: { document?: string; documents?: string[]; all_in_scope?: boolean; dry_run?: boolean; preview?: boolean; event?: string; offset?: number; request?: unknown; answer?: unknown; then?: unknown; later?: boolean },
  ) => request<TryResult>(`/automations/${id}/run`, { method: 'POST', body: json(body) }),

  /* inbox */
  notifications: () => request<{ notifications: Notification[] }>('/me/notifications'),
  decisions: () => request<{ decisions: LinkDecision[] }>('/me/link-decisions'),
  updateLink: (linkId: string) =>
    request<{ updated: boolean; from: string; to: string }>(`/links/${linkId}/update`, {
      method: 'POST',
    }),
  dropLink: (linkId: string) => request<void>(`/links/${linkId}/drop`, { method: 'POST' }),
  /** Leaves a moved link as written: it still opens its page. */
  keepLink: (linkId: string) => request<void>(`/links/${linkId}/keep`, { method: 'POST' }),
  /** What the inbox badge counts, in one request. */
  inboxCounts: () =>
    request<{ decisions: number; suggestions: number; changes: number; questions?: number; unread: number }>('/me/inbox-counts'),
  /** Questions put to this person (adr/0045), or the ones they asked. */
  questions: (which: 'for_me' | 'asked' = 'for_me', status?: Question['status']) =>
    request<{ questions: Question[] }>(`/me/questions?which=${which}${status ? `&status=${status}` : ''}`),
  question: (id: string) => request<{ question: Question }>(`/questions/${encodeURIComponent(id)}`),

  /* the chat (docs/adr/0050) */
  /** The Chat page: the open conversation, the closed ones, the models and the budget. */
  /** The chat's state, with the agents the person may ask (`agents`). */
  chat: () => request<ChatState>('/chat'),
  /** Keeps the model the chat starts with; '' goes back to the default (adr/0072). */
  chatChooseModel: (model: string) => request<ChatState>('/chat/model', { method: 'PUT', body: json({ model }) }),
  /** One of the person's closed conversations, to read. */
  chatConversation: (id: string) => request<{ conversation: ChatConversation }>(`/chat/conversations/${encodeURIComponent(id)}`),
  /** Closes the open conversation; the next message opens a new one. */
  chatStartOver: () => request<void>('/chat/start-over', { method: 'POST' }),
  /** The chat's memory (docs/adr/0052). */
  chatWrong: (message: string, wrong: boolean, note = '') =>
    request<void>('/chat/wrong', { method: 'POST', body: json({ message, wrong, note }) }),
  chatMemory: (on: boolean, empty = false) =>
    request<ChatMemory>('/chat/memory', { method: 'POST', body: json({ on, empty }) }),
  chatMemoryUndo: () => request<ChatMemory>('/chat/memory/undo', { method: 'POST' }),
  chatMemoryDismiss: () => request<ChatMemory>('/chat/memory/dismiss', { method: 'POST' }),
  /** The person's keeper (docs/adr/0063), with the proposals it holds for them. */
  keeper: () => request<KeeperState>('/chat/keeper'),
  setKeeper: (on: boolean) => request<KeeperState>('/chat/keeper', { method: 'POST', body: json({ on }) }),
  keeperDismiss: () => request<KeeperState>('/chat/keeper/dismiss', { method: 'POST' }),
  /** Sends a held proposal on to the page's editors, applies it, or drops it. */
  decideProposal: (id: string, decision: 'send' | 'apply' | 'drop') =>
    request<KeeperState>(`/chat/keeper/proposals/${encodeURIComponent(id)}`, { method: 'POST', body: json({ decision }) }),
  /** Sends a message; what the chat does streams to onEvent until it answers, stops, or waits. */
  chatSend: (text: string, model: string, context: ChatContext | undefined, onEvent: (e: ChatEvent) => void, signal?: AbortSignal,
    to: { conversation?: string; new?: boolean } = {}) =>
    stream('/chat/messages', { text, model, ...(context ? { context } : {}), ...to }, onEvent, signal),
  /** Follows the answer running in a conversation from the event after `after`
   *  (adr/0070); ends at once when none runs. */
  chatFollow: (id: string, after: number, onEvent: (e: ChatEvent) => void, signal?: AbortSignal) =>
    stream(`/chat/conversations/${encodeURIComponent(id)}/stream?after=${after}`, undefined, onEvent, signal),
  /** Stops the answer running in a conversation; its stream ends with `stopped`. */
  chatStop: (id: string) => request<void>(`/chat/conversations/${encodeURIComponent(id)}/stop`, { method: 'POST' }),
  /** Marks a conversation looked at: a failed or stopped answer is no longer new. */
  chatSeen: (id: string) => request<void>(`/chat/conversations/${encodeURIComponent(id)}/seen`, { method: 'POST' }),
  /** Do it, or Don't, for changes the chat asked about; the rest of the answer streams on. */
  chatDecide: (decisions: { id: string; do: boolean }[], onEvent: (e: ChatEvent) => void, signal?: AbortSignal, conversation?: string) =>
    stream('/chat/decide', { decisions, ...(conversation ? { conversation } : {}) }, onEvent, signal),
  /** Starts a sub-session of one of the person's open conversations, as
   *  /spawn does (adr/0070): it runs at once, and the conversation stays free. */
  chatStartSub: (id: string, body: { brief: string; name?: string; mode?: string; model?: string }) =>
    request<{ sub: ChatSub }>(`/chat/conversations/${encodeURIComponent(id)}/sessions`, { method: 'POST', body: json(body) }),
  /** Closes one of the person's open conversations; it stays to read (adr/0070). */
  chatFork: (id: string) =>
    request<{ conversation: ChatConversation }>(`/chat/conversations/${encodeURIComponent(id)}/fork`, { method: 'POST' }),
  chatClose: (id: string) => request<void>(`/chat/conversations/${encodeURIComponent(id)}/close`, { method: 'POST' }),
  /** The person's own answer, from these pages: once, and for good. */
  answerQuestion: (id: string, body: { answer: string; comment?: string; draft?: string }) =>
    request<{ question: Question }>(`/questions/${encodeURIComponent(id)}/answer`, { method: 'POST', body: json(body) }),
  withdrawQuestion: (id: string) =>
    request<{ question: Question }>(`/questions/${encodeURIComponent(id)}/withdraw`, { method: 'POST' }),
  markAllRead: () => request<void>('/me/notifications/read', { method: 'POST' }),
  linkSuggestions: () => request<{ suggestions: LinkSuggestion[] }>('/me/link-suggestions'),
  acceptSuggestion: (id: string) =>
    request<{ suggestion: LinkSuggestion }>(`/link-suggestions/${id}/accept`, { method: 'POST' }),
  rejectSuggestion: (id: string) =>
    request<{ suggestion: LinkSuggestion }>(`/link-suggestions/${id}/reject`, { method: 'POST' }),
  /* comments beside a page (adr/0048) */
  comments: (docId: string, resolved = false) =>
    request<{ threads: CommentThread[]; version: number; can_comment: boolean; resolved_count?: number }>(
      `/documents/${docId}/comments${resolved ? '?resolved=1' : ''}`),
  openThread: (docId: string, input: { quote?: string; start?: number; version?: number; body: string }) =>
    request<{ thread: CommentThread }>(`/documents/${docId}/comments`, { method: 'POST', body: json(input) }),
  replyToThread: (id: string, body: string) =>
    request<{ thread: CommentThread }>(`/comment-threads/${id}/replies`, { method: 'POST', body: json({ body }) }),
  resolveThread: (id: string) => request<{ thread: CommentThread }>(`/comment-threads/${id}/resolve`, { method: 'POST' }),
  reopenThread: (id: string) => request<{ thread: CommentThread }>(`/comment-threads/${id}/reopen`, { method: 'POST' }),
  deleteThread: (id: string) => request<void>(`/comment-threads/${id}`, { method: 'DELETE' }),
  editComment: (id: string, body: string) =>
    request<{ thread: CommentThread }>(`/comments/${id}`, { method: 'PATCH', body: json({ body }) }),
  deleteComment: (id: string) => request<{ thread: CommentThread | null }>(`/comments/${id}`, { method: 'DELETE' }),
  /* what AI tools could not find, in a wiki folder (adr/0058) */
  gaps: (folder: string, status: 'open' | 'all' = 'all') =>
    request<{ gaps: Gap[] }>(`/gaps?folder=${encodeURIComponent(folder)}&status=${status}`),
  closeGap: (id: string, input: { answer?: string; dismiss?: string }) =>
    request<{ gap: Gap }>(`/gaps/${id}/close`, { method: 'POST', body: json(input) }),
  /* a wiki page's check (adr/0056) */
  documentCheck: (docId: string) =>
    request<{ check: DocCheck; marks: CheckMark[]; version: number; can: CheckPowers }>(`/documents/${docId}/check`),
  markCheck: (docId: string, input: { state: 'checked' | 'outdated' | 'unchecked'; until?: string; time_zone?: string; reason?: string }) =>
    request<{ check: DocCheck; can: CheckPowers }>(`/documents/${docId}/check`, { method: 'POST', body: json(input) }),
  /** Changes suggested to pages this person can edit (adr/0024). */
  editSuggestions: () => request<{ suggestions: EditSuggestion[] }>('/me/edit-suggestions'),
  /** One page's: all of them for its editors, waiting ones first. */
  pageEditSuggestions: (docId: string) =>
    request<{ suggestions: EditSuggestion[] }>(`/documents/${docId}/edit-suggestions`),
  acceptEdit: (id: string) =>
    request<{ suggestion: EditSuggestion; version: number }>(`/edit-suggestions/${id}/accept`, { method: 'POST' }),
  rejectEdit: (id: string, reason?: string) =>
    request<{ suggestion: EditSuggestion }>(`/edit-suggestions/${id}/reject`, {
      method: 'POST', body: json({ reason: reason || undefined }),
    }),
  markRead: (id: string) => request<void>(`/notifications/${id}/read`, { method: 'POST' }),
  dismiss: (id: string) => request<void>(`/notifications/${id}/dismiss`, { method: 'POST' }),

  /** A URL, not a request: the export must be a navigation so the browser
   *  streams the archive to disk. It holds what this person can read.
   *  with_originals is sent only when unticked, because the server defaults it
   *  to true only when the key is absent. */
  exportUrl: (opts: {
    with_history?: boolean; include_deleted?: boolean; with_originals?: boolean; spaces?: Space[];
  } = {}) =>
    `/api/me/export?${query({
      with_history: opts.with_history ? 'true' : undefined,
      include_deleted: opts.include_deleted ? 'true' : undefined,
      with_originals: opts.with_originals === false ? 'false' : undefined,
      spaces: opts.spaces?.join(','),
    })}`,
};

/** Posts, and reads the server-sent events the answer streams. A refusal
 *  arrives as the last event, `failed`. */
/** Reads a chat answer's events: POSTs `body`, or GETs when there is none. */
async function stream(path: string, body: unknown, onEvent: (e: ChatEvent) => void, signal?: AbortSignal): Promise<void> {
  const response = await fetch(`/api${path}`, body === undefined
    ? { method: 'GET', credentials: 'same-origin', headers: { Accept: 'text/event-stream' }, signal }
    : {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json', Accept: 'text/event-stream' },
      body: JSON.stringify(body),
      signal,
    });
  if (!response.ok) {
    const text = await response.text();
    const err = (text ? JSON.parse(text) : null)?.error ?? {};
    throw new ApiError(response.status, err.code ?? 'unknown', err.message ?? response.statusText);
  }
  await readEvents(response, onEvent);
}

function query(params: Record<string, string | number | boolean | undefined>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== '') search.set(key, String(value));
  }
  return search.toString();
}

export { ApiError };
