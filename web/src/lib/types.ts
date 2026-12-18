export type Space = 'raw' | 'wiki' | 'output';
export type DocumentStatus = 'draft' | 'active' | 'archived';

export interface Access {
  can_read: boolean;
  can_write: boolean;
  can_share: boolean;
  can_delete: boolean;
  can_restore: boolean;
  /** Separate from can_write: raw documents are never written but may be refiled. */
  can_move: boolean;
}

/** A name for an id: a creator, an author, someone a share can name
 *  (GET /api/me/people). */
export interface Person {
  id: string;
  name: string;
  email: string;
  /** An agent account's slug, when the person is one. */
  agent?: string;
}

export interface Doc {
  id: string;
  address: string;
  space: Space;
  path: string;
  slug: string;
  title: string;
  /** Present on single-document responses only. */
  content?: string;
  /** Present on list rows instead of content: the frontmatter's description (or summary) when
   *  it has one, otherwise how the body opens, past its title and any callout it leads with. */
  excerpt?: string;
  tags: string[];
  status: DocumentStatus;
  version: number;
  frontmatter?: Record<string, unknown>;
  /** Single-document responses: the frontmatter as the editor puts it at the top of the text, a
   *  `---` block and the blank line after it, or absent when there is none. Sent back at the top
   *  of `content` with `frontmatter_in_content`, it is taken off again exactly (docs/adr/0049). */
  frontmatter_text?: string;
  created_by: string;
  /** Present on single-document responses. */
  creator?: Person;
  created_at: string;
  updated_at: string;
  /** Set on rows of the restore listing (`deleted=true`). */
  deleted_at?: string;
  /** Set on a raw page that holds a recording. */
  recording?: Recording;
  /** Set while the organization's managers hold the document out of
   *  circulation; only its owner sees it then, so only its owner sees this. */
  quarantine?: { at: string; reason: string };
  access: Access;
  /** How widely the document is shared, on pages and list and tree rows alike. Present only when
   *  `access.can_share`; for anyone else it is absent, and says nothing about who else reads it.
   *  `grants` counts the people and groups it is shared with, Everyone as one, so 0 is "Only you";
   *  `everyone` is true when Everyone is among them. */
  sharing?: { grants: number; everyone: boolean };
  /** A wiki page's check (adr/0056): where it stands, on single-document responses and list rows. */
  check?: DocCheck;
}

/** Where a wiki page stands (adr/0056). `checked` is the check standing, also under an
 *  outdated mark; `outdated` the outdated mark. `changed_since` says the page has a newer
 *  version than the one it was checked at. */
export interface DocCheck {
  state: CheckState;
  checked?: CheckMark;
  outdated?: CheckMark;
  changed_since?: boolean;
  until?: string;
  /** The IANA zone the check's day is said in, its maker's; absent for UTC. */
  until_zone?: string;
}

export type CheckState = 'checked' | 'expired' | 'outdated' | 'unchecked';

/** One mark on a page: checked, unchecked (a check taken off), outdated, or cleared (an
 *  outdated mark taken off). */
export interface CheckMark {
  id: string;
  kind: 'checked' | 'unchecked' | 'outdated' | 'cleared';
  by: { id?: string; name: string; email?: string; agent?: string; automation?: string; tool?: string };
  version: number;
  until?: string;
  /** The IANA zone of whoever made a check, which the day it runs to is said
   *  in, so it reads as the day they gave; absent for UTC. */
  until_zone?: string;
  reason?: string;
  at: string;
}

/** What the person signed in may do to a page's check, as the server would allow it. */
export interface CheckPowers {
  check: boolean;
  outdate: boolean;
  clear: boolean;
}

/** Something AI tools searched for and could not find, in a wiki folder (adr/0058): seen by those
 *  who can read a page there, with no names. */
export interface Gap {
  id: string;
  folder: string;
  topic: string;
  status: 'open' | 'answered' | 'dismissed';
  reports: number;
  people: number;
  tools: string[];
  first_at: string;
  last_at: string;
  answer?: { id: string; address: string; title: string };
  reason?: string;
  closed_by?: string;
  closed_at?: string;
}

export interface TreeFolder {
  name: string;
  /** Full path within the space, "codna/adr". */
  path: string;
  documents: number;
  has_folders: boolean;
}

/** A folder that holds something the caller can read, at any depth
 *  (GET /api/folders): its path in the space, and how many readable
 *  documents are in it or beneath it. */
export interface FolderEntry {
  path: string;
  documents: number;
}

export interface TreeResponse {
  space: Space;
  path: string;
  folders: TreeFolder[];
  documents: Doc[];
}

export interface User {
  id: string;
  email: string;
  name: string;
  /** Always "person" here: management is a token, and never signs in. */
  kind: 'person' | 'management';
  via: string;
  /** False for an account made for single sign-on, which has no password to
   *  change. Only /api/auth/me and the login response say. */
  has_password?: boolean;
  /** When an agent last called a tool for this person, null if none has:
   *  whether the agent they connected works. Only /api/auth/me and the
   *  login response say. */
  agent_last_call_at?: string | null;
}

/** How an agent connects, when this instance has an MCP endpoint. */
export interface MCPConnect {
  url: string;
  /** Set when the identity provider cannot register clients by itself. */
  client_id?: string;
  /** The client is confidential; CoDNA never holds or shows its secret. */
  client_secret_required?: boolean;
  /** The loopback port the client's redirect URIs allow. */
  callback_port?: number;
}

/** Which CoDNA this is: GET /api/instance. */
export interface Instance {
  instance_id: string;
  org_name: string;
  public_url: string;
  version: string;
  capabilities: string[];
  /** Absent when the MCP endpoint is off. */
  mcp?: MCPConnect;
  /** The plugin for Claude Code this instance serves (docs/adr/0062): its
   *  name, and the two commands that install it. Absent when it serves none. */
  plugin?: { name: string; marketplace: string; install: string };
  /** Whether people can hold meetings here: a meetings service is set up. */
  meetings?: boolean;
  /** Whether pages and chat answers can be read aloud now: the
   *  transcription service says it speaks (docs/speech.md). */
  speech?: boolean;
}

/** How a page or a chat answer reads aloud (docs/speech.md). */
export interface SpeechInfo {
  /** The page's version the pieces belong to; absent for a chat answer. */
  version?: number;
  pieces: number;
  characters: number;
  /** "ka" for Georgian; absent when the voice works it out. */
  language?: string;
}

export interface SearchHit {
  id: string;
  address: string;
  title: string;
  space: Space;
  tags: string[];
  snippet: string;
  score: number;
  /** A wiki page's check (adr/0056), when it is checked, expired or outdated. */
  check?: 'checked' | 'expired' | 'outdated';
  /** Found by what it means and not by its words (adr/0064): the snippet is
   *  then the passage that matched, plain text with nothing marked. */
  by_meaning?: boolean;
}

export interface SearchResult {
  hits: SearchHit[];
  found: number;
  page: number;
  took_ms: number;
  facets: { spaces: Facet[]; tags: Facet[] };
}

export interface Facet {
  value: string;
  count: number;
}

export interface Revision {
  version: number;
  title: string;
  address: string;
  tags: string[];
  change_kind: string;
  change_summary?: string;
  author_id?: string;
  author?: Person;
  created_at: string;
  /** The version's text: given for one version asked for by number (even
   *  when empty), never on a history row. */
  content?: string;
  /** The version's frontmatter as a `---` block, given with `content`, as on a document. */
  frontmatter_text?: string;
  /** The suggested change accepting it made this version from. */
  suggestion?: AcceptedSuggestion;
  /** How it was made (docs/adr/0033): web, api, mcp:<tool>, suggestion,
   *  automation, import or cli; and the AI tool, when one made it. */
  via?: string;
  tool?: string;
}

/** Who suggested a change, and through which AI tool when that was kept,
 *  or which of their automations (docs/adr/0035). */
export interface Suggester {
  id?: string;
  name: string;
  agent?: string;
  tool?: string;
  automation?: string;
}

/** What an AI put into a page: an accepted suggestion, or a version a
 *  person's AI tool saved as them directly (direct). The strand margin
 *  lights the blocks whose text still matches its lines. */
export interface AiWritten {
  version: number;
  suggested_by: Suggester;
  reason: string;
  accepted_by?: Person;
  accepted_at?: string;
  lines: { text: string; replaced?: boolean }[];
  direct?: boolean;
  at?: string;
}

/** One AI tool's reads of a page, with no one named. */
export interface ReadsByTool {
  via: string;
  tool: string;
  reads: number;
  people: number;
  last_at: string;
}

/** What read a page (docs/adr/0033): this week and the last 30 days by
 *  tool, agent accounts by name, the reader's own, and who each tool read
 *  for only when the instance names people. */
export interface DocumentReads {
  week: ReadsByTool[];
  month: ReadsByTool[];
  agents: { id: string; slug: string; name: string; reads: number; last_at: string }[];
  mine: { via: string; tool: string; day: string; reads: number; last_at: string }[];
  names: boolean;
  people?: { via: string; tool: string; person: { id: string; name: string; email: string }; reads: number; last_at: string }[];
  /** What AI tools said of the page in the last 30 days (adr/0057): by tool with no names, agent
   *  accounts by name, what fell short (named only where the instance names readers), and the
   *  caller's own tools' verdicts. */
  feedback?: PageFeedback;
}

export interface PageFeedback {
  by_tool: { via: string; tool: string; helped: number; fell_short: number; people: number; last_at: string }[];
  agents: { id: string; slug: string; name: string; helped: number; fell_short: number; last_at: string }[];
  notes: { day: string; via: string; tool: string; version: number; note: string; at: string; person?: { id: string; name: string; email: string }; agent?: string }[];
  mine: { day: string; via: string; tool: string; verdict: 'helped' | 'fell_short'; note?: string; version: number; at: string }[];
}

/** A page one of your AI tools read or edited this week. */
export interface AiTouched {
  id: string;
  address: string;
  title: string;
  count: number;
  last_at: string;
}

/** One of your AI tools this week: what it read, and what it edited. */
export interface AiWeekTool {
  via: string;
  tool: string;
  reads: number;
  read: AiTouched[];
  edited: AiTouched[];
}

/** A suggestion as the version it became shows it. */
export interface AcceptedSuggestion {
  suggested_by: Suggester;
  reason: string;
  edits: SuggestedEdit[];
  title?: string;
  tags?: string[];
}

export interface Backlink {
  document: { id: string; address: string; title: string };
  state: 'resolved' | 'stale_text' | 'pending' | 'broken';
  text: string;
}

/** The links between the pages someone can read (docs/adr/0046): every page
 *  and the links among them, or the pages around one. */
export interface GraphData {
  /** `reads` is how often AI tools and agent accounts opened the page in
   *  the last 30 days. */
  nodes: { id: string; address: string; title: string; depth: number; reads?: number }[];
  edges: { source: string; target: string; state: Backlink['state'] }[];
  /** How many pages there were to draw; more than nodes when it was cut. */
  total: number;
}

export interface Principal {
  type: 'user' | 'group';
  id: string;
  /** An email, "group:<slug>" or "agent:<slug>": what a request names them by. */
  label: string;
  /** What people call them: a person's name, a group's, an agent's. */
  name?: string;
  /** An agent (docs/adr/0021): it reads what it is given, for whoever talks to it. */
  agent?: boolean;
  /** Who answers for an agent, as far as the caller may know them: in a
   *  document's access list only. */
  responsible?: { id: string; name: string }[];
}

/** An agent a person answers for, and so may share with. */
export interface Agent {
  id: string;
  slug: string;
  name: string;
  description: string;
  active: boolean;
  responsible?: Person[];
  last_used_at?: string | null;
  /** How many people may ask it (docs/adr/0051), for a share's warning. */
  askers_count?: number;
}

/** An agent account as its responsible people set it up to be asked
 *  (docs/adr/0051): its instructions page and model, who may ask it, and
 *  its month. */
export interface AgentAsking {
  agent_id: string;
  slug: string;
  name: string;
  instructions: ChatPageRef | null;
  about?: string;
  model: string | null;
  models: string[];
  ready: boolean;
  askers: AgentAsker[];
  askers_count: number;
  knows: number;
  cap_cents: number | null;
  month: string;
  asks: number;
  asked_by: number;
  spent_micros: number;
}

export interface AgentAsker {
  type: 'user' | 'group';
  id: string;
  label: string;
  name: string;
  at: string;
}

/** One piece of past work a change is tried on (docs/adr/0053): a question
 *  an agent was asked, with what a good answer says, or an ask an
 *  automation made, by its id. */
export interface ImproveExample {
  question?: string;
  good?: string;
  ask?: string;
  title?: string;
  at?: string;
  kept?: boolean;
}

/** What Improve would do, before it starts. */
export interface ImproveSetup {
  kind: 'agent' | 'automation';
  name: string;
  page: ChatPageRef | null;
  pages: ChatPageRef[];
  examples: ImproveExample[];
  max: number;
  kept: ChatPageRef | null;
  kept_at?: string;
  model: string;
  review_model: string;
  each_micros: number;
  review_micros: number;
  left_micros: number;
  refusal?: string;
  running?: Improvement;
  recent: Improvement[];
}

export interface TriedChange {
  kind: 'how' | 'subject';
  why: string;
  better: number;
  same: number;
  worse: number;
}

/** One improvement, for the person who started it. */
export interface Improvement {
  id: string;
  kind: 'agent' | 'automation';
  status: 'running' | 'done' | 'failed';
  note?: string;
  page: ChatPageRef | null;
  review: ChatPageRef | null;
  suggestion: string | null;
  error?: string;
  cost_micros: number;
  created_at: string;
  finished_at?: string;
  result?: {
    examples: number;
    changes: TriedChange[];
    choice: 'none' | '1' | '2' | 'both';
    summary: string;
    kept?: string;
    kept_error?: string;
    suggest_error?: string;
  };
}

export interface ImproveInput {
  note: string;
  examples: ImproveExample[];
  keep?: boolean;
  page?: string;
}

/** A question an agent was asked and its answer, never who asked. */
export interface AgentQuestion {
  id: string;
  question: string;
  answer: string;
  at: string;
}

/** A connection an agent's answers may be posted to (docs/adr/0045). */
export interface AnswerConnection {
  id: string;
  ref: string;
  label: string;
  kind: string;
}

/** How an answer's post to an agent's connection went. */
export interface AnswerDelivery {
  status: 'queued' | 'delivered' | 'failed';
  connection: string;
  attempts: number;
  error?: string;
  at: string | null;
}

/** A question an agent account put to people, as its page lists it. */
export interface AgentPutQuestion {
  id: string;
  text: string;
  to: string[];
  status: Question['status'];
  answer: string | null;
  ended_by?: string;
  asked_at: string;
  ended_at: string | null;
  delivery: AnswerDelivery | null;
}

/** Where an agent account's answers go, and what it asked: the questions
 *  only for its responsible people. */
export interface AgentAnswers {
  slug: string;
  name: string;
  connection: AnswerConnection | null;
  set_by?: string;
  by_management: boolean;
  set_at: string | null;
  stopped?: string;
  choices: AnswerConnection[];
  questions?: AgentPutQuestion[];
}

export interface AgentPageRef {
  id: string;
  address: string;
  title: string;
  updated_at?: string;
}

/** What an agent's responsible people see of it (docs/adr/0021). */
export interface AgentPage {
  agent: Agent;
  knowledge: { document: AgentPageRef; permission: string; reason: string; granted_at: string; granted_by?: Person }[];
  pages: AgentPageRef[];
  reads: { document: AgentPageRef; count: number; last_at: string }[];
  tools: { day: string; tool: string; count: number }[];
  views: { person: Person; last_at: string; requests: number }[];
}

export interface Grant {
  principal: Principal;
  permission: 'read' | 'write';
  reason: string;
  granted_by?: string;
  batch_id?: string;
  created_at: string;
  /** The caller may take it back: the owner any grant, an editor only theirs. */
  can_revoke: boolean;
}

/** A standing share of the caller's own pages in a folder (docs/adr/0014). */
export interface FolderShare {
  id: string;
  /** "wiki:engineering", or "wiki:" for a whole space. */
  folder: string;
  principal: Principal;
  permission: 'read' | 'write';
  created_at: string;
}

export interface Suggestion {
  document: { id: string; address: string; title: string };
  depth: number;
  via: string[];
}

export interface SharePreview {
  document: { id: string; address: string; title: string };
  recipient: Principal;
  permission: string;
  already_has_access: boolean;
  /** What the recipient may already do, by any grant that reaches them:
   *  "write", "read", or "" for nothing. Absent from an older server. */
  current_permission?: '' | 'read' | 'write';
  /** The group that gives current_permission, when it is not their own
   *  grant: Everyone, or a group they are in. */
  through?: Principal;
  suggestions: Suggestion[];
  /** Connections whose data the page holds that the recipient may not see:
   *  shared, it stays hidden from them until each is (adr/0038). */
  unseen?: DataSource[];
}

/** A connection whose data a page holds (adr/0038). */
export interface DataSource {
  /** owner/name, or instance/name. */
  ref: string;
  owner?: string;
  removed?: boolean;
}

export interface Notification {
  id: string;
  type: string;
  status: 'unread' | 'read' | 'resolved' | 'dismissed';
  requires_decision: boolean;
  payload: Record<string, any>;
  created_at: string;
}

export interface LinkDecision {
  link_id: string;
  source: { id: string; address: string; title: string };
  target: { id: string; address: string; title: string };
  state: 'stale_text' | 'broken';
  href: string;
  suggested_href: string;
  target_deleted: boolean;
}

export interface DocRef {
  id: string;
  address: string;
  title: string;
}

export interface LinkSuggestion {
  id: string;
  /** The document the link would be added to. */
  source: DocRef;
  target: DocRef;
  rationale?: string;
  status: 'pending' | 'accepted' | 'rejected';
  created_at: string;
}

/** A change suggested to a page (adr/0024): edits with a reason, waiting
 *  until someone who can edit the page accepts or rejects it. */
/** Who wrote a comment, opened a thread or resolved it (adr/0048). */
export interface CommentPerson {
  id?: string;
  name: string;
  /** The agent's slug, when an agent wrote it. */
  agent?: string;
  /** The AI tool that wrote it, when one did (adr/0033). */
  tool?: string;
}

export interface Comment {
  id: string;
  author: CommentPerson;
  body: string;
  created_at: string;
  edited_at?: string;
  deleted?: boolean;
  /** The viewer wrote it, and may change or delete it. */
  mine?: boolean;
}

/** A thread beside a page (adr/0048): about a quoted passage, or the whole
 *  page when quote is null. start and end are where the passage is in the
 *  page's text at version, in UTF-16 units. */
export interface CommentThread {
  id: string;
  quote: string | null;
  prefix: string;
  suffix: string;
  start: number;
  end: number;
  detached: boolean;
  version: number;
  status: 'open' | 'resolved';
  opened_by: CommentPerson;
  resolved_by?: string;
  resolved_at?: string;
  created_at: string;
  updated_at: string;
  can_resolve: boolean;
  can_delete: boolean;
  comments: Comment[];
}

export interface EditSuggestion {
  id: string;
  document: DocRef;
  /** A person, or an agent (with its slug); no id once they have left. */
  suggested_by: Suggester;
  reason: string;
  /** A new title or tags, when the suggestion changes them. */
  title?: string;
  tags?: string[];
  /** What was asked for, in edit_document's shape. */
  edits: SuggestedEdit[];
  /** What the edits made of the page at base_version: what the suggester saw. */
  diff: string;
  status: 'pending' | 'accepted' | 'rejected' | 'withdrawn';
  decision_reason?: string;
  base_version: number;
  current_version: number;
  accepted_version?: number;
  /** Why a waiting suggestion no longer applies to the page as it is now. */
  no_longer_applies?: string;
  created_at: string;
  decided_at?: string;
}

/** One edit of a suggestion: the operation and the text it names. */
export interface SuggestedEdit {
  op: string;
  old?: string;
  new?: string;
  all?: boolean;
  anchor?: string;
  text?: string;
  section?: string;
}

export interface LinkCandidate {
  document: DocRef;
  tags: string[];
  shared_tags: number;
  co_citations: number;
  score: number;
}

export interface ShareResult {
  batch_id: string;
  recipient: Principal;
  granted: DocRef[];
  skipped: { ref: string; reason: string }[];
  declined: string[];
}

export interface RecentGrant {
  document: { id: string; address: string; title: string };
  permission: string;
  reason: string;
  granted_at: string;
}

export interface IngestResult {
  ingestion_id: string;
  document_id: string;
  address: string;
  title: string;
  converter: string;
  /** Set when conversion worked but probably lost something — a scanned PDF, most often. */
  warning?: string;
}

/** A file of a page: an image or a PDF it holds (docs/adr/0015). */
export interface PageFile {
  name: string;
  /** How the page refers to it: onboarding.files/diagram.png. */
  href: string;
  /** Its place in an export. */
  path: string;
  /** Where it is served. */
  url: string;
  mime_type: string;
  size: number;
  image: boolean;
  created_at: string;
}

export interface UploadFailure {
  filename: string;
  error: string;
}

/** How fetching Teams recordings goes, for Home (docs/adr/0041). Where none
 *  are fetched, only that. */
export type TeamsProgress =
  | { fetched: false }
  | {
      fetched: true;
      every_seconds: number;
      /** When CoDNA last asked Microsoft about anyone's meetings. */
      last_asked_at: string | null;
      /** When Microsoft last failed to answer about meetings this person organised. */
      unanswered_at: string | null;
      /** This person's recent recordings that are not pages yet. */
      on_the_way: TeamsOnTheWay[];
    };

export interface TeamsOnTheWay {
  title: string;
  recorded_at: string | null;
  /** fetching now; waiting for Microsoft to give it, tried again at next_try_at; or failed. */
  state: 'fetching' | 'waiting' | 'failed';
  next_try_at?: string;
}

export interface Ingestion {
  id: string;
  filename: string;
  mime_type: string;
  byte_size: number;
  status: 'pending' | 'processing' | 'ready' | 'failed';
  error?: string;
  /** Absent when the ingestion failed, which is the case worth showing — except for a recording,
   *  whose page is filed first and stays when transcribing it fails. */
  address?: string;
  source?: string;
  created_at: string;
  /** For audio and video: where the transcript stands. */
  transcription?: RecordingStatus;
  /** How far the transcription service has got, 0 to 1, when it says. */
  progress?: number;
  /** Set on a recording still arriving, which has no ingestion of its own yet. */
  recording_id?: string;
}

export type RecordingStatus = 'uploading' | 'meeting' | 'queued' | 'transcribing' | 'done' | 'failed' | 'untranscribed';

/** A recording: audio or video that becomes a raw transcript (docs/transcription.md). */
export interface Recording {
  id: string;
  title: string;
  filename: string;
  mime_type: string;
  source: 'upload' | 'browser' | 'meeting';
  status: RecordingStatus;
  pieces: number;
  bytes: number;
  expected_bytes?: number;
  document_id?: string;
  /** Its raw page, once filed. */
  address?: string;
  /** Where the recording itself is served, once it has a page. */
  media_url?: string;
  progress?: number;
  error?: string;
  mine: boolean;
  can_retry: boolean;
  /** Whether the one reading may say who its transcript's speakers are (adr/0067). */
  can_name_speakers?: boolean;
  /** The speakers, as the page calls them now, the recording has a voiceprint of: naming
   *  one of them can remember their voice. Only for whoever may name them. */
  voiced_speakers?: string[];
  created_at: string;
  received_at?: string;
  finished_at?: string;
  transcribed_at?: string;
  /** Set on a recording of a meeting. */
  meeting?: Meeting;
  /** Set when its file arrived cut short: a download that stopped part-way. */
  cut_short?: CutShort;
}

/** What is known of a file that arrived cut short, each left out when it cannot be told:
 *  what the whole file comes to, how long it says it is, and how much of its sound is here. */
export interface CutShort {
  whole_bytes?: number;
  length_seconds?: number;
  sound_seconds?: number;
}

/** A meeting held through the meetings service (docs/meetings.md), as its page shows it. */
export interface Meeting {
  /** The service's: planned for a time and not open yet, nobody joined yet, someone in the
   *  call, over and being put together, recording fetched, or failed. */
  status: 'scheduled' | 'waiting' | 'live' | 'ended' | 'ready' | 'failed';
  /** The time a planned meeting is for, and when its call opens, shortly before. */
  starts_at?: string;
  opens_at?: string;
  /** The link a guest joins by, while the call is on, or before a planned one opens. */
  guest_url?: string;
  participants: MeetingParticipant[];
  started_at?: string;
  ended_at?: string;
  /** The call can still be joined. */
  on: boolean;
  /** The one asking started it, and may end it for everyone (or call off a planned one). */
  can_end: boolean;
  /** What was said so far may be sent to be transcribed now, while the call goes on. */
  can_transcribe?: boolean;
  /** What was asked to be transcribed while the call was on. */
  parts?: MeetingPart[];
}

/** A part of a meeting: what was said up to `until`, in seconds on the meeting's clock,
 *  transcribed while the call went on (docs/meetings.md). */
export interface MeetingPart {
  n: number;
  status: 'cutting' | 'queued' | 'transcribing' | 'done' | 'failed';
  asked_by?: string;
  until: number;
}

/** An invitation to a meeting still on, shown as a banner with Join. */
export interface MeetingInvite {
  /** The notification's: Join and Dismiss mark it read. */
  id: string;
  document_id: string;
  address: string;
  title: string;
  invited_by: string;
  created_at: string;
}

export interface MeetingInviteResult {
  invited: { recipient: string; name: string; people: number }[];
  skipped: { recipient: string; reason: string }[];
  /** How many people were told. */
  told: number;
}

export interface MeetingParticipant {
  name: string;
  guest: boolean;
  joined_at?: string;
  left_at?: string;
}

/** What people are told before they record or upload a recording. */
export interface TranscriptionPolicy {
  /** Whether this server takes recordings at all. */
  recordings: boolean;
  /** Whether recordings are transcribed here. */
  enabled: boolean;
  /** False when the transcription service could not be asked. */
  known: boolean;
  /** Whether the service keeps a copy of what it is sent. */
  retained?: boolean;
  /** Words for the people being recorded. */
  notice?: string;
  max_bytes?: number;
  piece_bytes?: number;
}

/** One file or page an import's report mentions. */
export interface ImportIssue {
  /** Where it sat in the archive. */
  path: string;
  /** What the export called it, when that is not its path. */
  name?: string;
  reason: string;
  /** The page it concerns: the one that failed, or the first that used it. */
  page?: string;
}

/** A link an import left as words, because nothing in the export was at the
 *  other end. */
export interface ImportLinkIssue {
  page: string;
  href: string;
  text: string;
}

export interface ImportReport {
  format: string;
  folder: string;
  archive: string;
  created: number;
  updated: number;
  unchanged: number;
  links_rewritten: number;
  /** Images the pages kept as their own, each page's once. */
  files: number;
  failed: ImportIssue[];
  warnings: ImportIssue[];
  skipped: ImportIssue[];
  unresolved: ImportLinkIssue[];
  kept: ImportIssue[];
  missing: ImportIssue[];
  ignored: ImportIssue[];
  /** How many entries each list left out. */
  more?: Record<string, number>;
}

/** An export archive being read, or read, into a folder of raw pages. */
export interface ImportJob {
  id: string;
  status: 'queued' | 'running' | 'done' | 'failed';
  /** notion, confluence, markdown or files. */
  format: string;
  archive: string;
  /** The folder's address, "raw:imports/acme". */
  folder: string;
  space: Space;
  path: string;
  done: number;
  total: number;
  summary?: {
    created: number; updated: number; unchanged: number;
    failed: number; skipped: number; unresolved: number;
  };
  report?: ImportReport;
  error?: string;
  created_at: string;
  started_at?: string;
  finished_at?: string;
}

export interface Group {
  id: string;
  slug: string;
  name: string;
  description?: string;
  /** "everyone" is the built-in group every person is in. */
  kind: 'custom' | 'everyone';
  member_count: number;
  created_at: string;
}

export interface Member {
  id: string;
  email: string;
  name: string;
  active: boolean;
  added_at: string;
}

export type AutomationKind = 'event' | 'schedule' | 'incoming';
export type RunStatus = 'ok' | 'failed' | 'timeout' | 'rejected';

export interface AutomationScope {
  space?: string;
  path_prefix?: string;
  tags?: string[];
  /** One page, by id (adr/0055). */
  document?: string;
}

export interface Automation {
  id: string;
  name: string;
  description?: string;
  kind: AutomationKind;
  enabled: boolean;
  triggers: string[];
  scope: AutomationScope;
  schedule?: string;
  timezone?: string;
  next_run_at?: string;
  last_run_at?: string;
  script: string;
  /** What its actions.ask goes to, provider/model; absent is the instance's default (adr/0026). */
  model?: string;
  owner_id: string;
  created_at: string;
  updated_at: string;
  /** Why CoDNA switched it off after it kept failing, while it stays off. */
  disabled_reason?: string;
  disabled_at?: string;
  /** Its script calls actions.ask: the UI lists it as an agent (adr/0026). */
  asks_model: boolean;
  /** The last page its model wrote, where that page is now. */
  latest_report?: { document_id: string; address: string; title: string; at?: string };
  /** An incoming automation's (adr/0027): how its owner names the connection
   *  it listens to, and which it is. An id without from: they may no longer
   *  use it; neither: it was removed. */
  from?: string;
  connection_id?: string;
  /** What it keeps between runs (adr/0029): given to each run, changed by
   *  actions.remember and actions.add. Its owner's alone. */
  state: Record<string, unknown>;
  /** How many later steps wait (adr/0031), on one read. */
  waiting?: number;
}

/** A step an automation asked to run later (adr/0031), or one that did. */
export interface LaterStep {
  id: string;
  due: string;
  key?: string;
  then?: unknown;
  step: number;
  asked_by_run: string;
  status: 'waiting' | 'claimed' | 'ran' | 'dropped' | 'cancelled' | 'replaced';
  run?: string;
  note?: string;
  finished_at?: string;
}

/** Which models an automation may name, and what is left of the month's
 *  budget, as anyone on the instance may know it (adr/0026). */
export interface ModelChoices {
  on: boolean;
  allowed: string[];
  default: string;
  prices: Record<string, { in: number; out: number }>;
  /** The month the budget is for, as 2026-10. */
  month: string;
  budget_left_cents: number;
  /** People may chat on model keys of their own (adr/0072). */
  own_keys: boolean;
}

/** A provider the person keeps a key of their own for (adr/0072), and the
 *  models it reaches. Never the key. */
export interface OwnModelKey {
  provider: 'anthropic' | 'gemini' | 'openai';
  models: string[];
  checked_at: string;
  set_at: string;
}

/** The person's own model keys: whether the instance allows them, those
 *  kept, and the model their chat starts with ('' for the default). */
export interface OwnModelKeys {
  allowed: boolean;
  keys: OwnModelKey[];
  providers: string[];
  chosen: string;
}

/** One line of a person's own asks this month: which automation, which
 *  model, how many and how they went, the tokens and the cost. */
export interface ModelUse {
  automation_id?: string;
  automation_name: string;
  model: string;
  asks: number;
  failed: number;
  tokens_in: number;
  tokens_out: number;
  cost_micros: number;
}

/** What create and update send, field for field what the server decodes. */
export interface AutomationInput {
  name: string;
  description: string;
  kind: AutomationKind;
  enabled: boolean;
  triggers: string[];
  /** document is one page, as an address or id (adr/0055). */
  scope: { space: string; path_prefix: string; tags: string[]; document?: string };
  schedule: string;
  timezone: string;
  script: string;
  /** provider/model; empty is the instance's default. Absent on an update keeps it. */
  model?: string;
  /** The incoming connection an incoming automation listens to; absent on an update keeps it. */
  from?: string;
}

export interface RunAction {
  type: string;
  document?: string;
  principal?: string;
  permission?: string;
  tag?: string;
  message?: string;
  applied: boolean;
  /** Why an action was refused — the field that explains a script that appears
   *  to work and changes nothing. */
  reason?: string;
  /** Its effect already held, which reason says how: not a refusal. */
  unchanged?: boolean;
  /** A dry run's answer: it passed every check and would be applied. */
  would_apply?: boolean;
  /** suggest_link's other page and why; a post's connection. */
  target?: string;
  rationale?: string;
  /** What a post sends, or would; whom an email goes to, as { to: [...] }. */
  payload?: unknown;
  /** An email's subject and plain-text body. */
  subject?: string;
  body?: string;
  /** A written page's title (adr/0026); its text stays with the page. */
  title?: string;
  /** An ask's prompt stays with the ask; the pages it gave the model (adr/0026). */
  documents?: string[];
  /** A preview's: what the model wrote for an ask, written nowhere, or why
   *  it wrote nothing, with what it cost (adr/0026). */
  answer?: { model: string; page?: string; error?: string; tokens_in: number; tokens_out: number; cost_micros: number };
  /** How a post, email or ask went once applied: queued, then delivered or failed. */
  delivery?: {
    status: 'queued' | 'delivered' | 'failed';
    attempts?: number;
    error?: string;
    finished_at?: string;
    /** Where a post that landed led: the session a Claude routine started. */
    link?: string;
    /** The page an ask's answer became, and what the ask cost, in millionths of a dollar. */
    page?: string;
    cost_micros?: number;
    /** A call's (adr/0028): what the API answered, its start, and how long it took. */
    answer_status?: number;
    answer?: string;
    took_ms?: number;
    /** The run its answer started (adr/0030), or why none did. */
    next_run?: string;
    next_note?: string;
    /** The media links a call carried (adr/0055), with their uses; how
     *  many bytes an import brought into its page. */
    links?: MediaLinkMade[];
    bytes?: number;
  };
}

/** A media link a call carried to a recording (adr/0055), and how it was used. */
export interface MediaLinkMade {
  page: string;
  made: string;
  expires: string;
  uses: number;
  latest?: { at: string; range?: string; status: number; address?: string }[];
}

/** What a person's scripts may reach outside CoDNA (docs/adr/0023). */
export interface Reach {
  capabilities: { connections: boolean; email: boolean; model: boolean };
  connections: {
    /** How a script names it: its name, or owner/name or instance/name. */
    name: string;
    /** A person's email, when it is theirs; absent for the instance's. */
    owner?: string;
    kind: Connection['kind'];
    host: string;
    description: string;
    example: string;
    call: string;
    /** What actions.call may send it (adr/0028). */
    methods?: string[];
  }[];
}

/** One document's run in a run by hand, or a dry run's account of it. */
export interface TryOutcome {
  /** Absent for a scheduled automation's tick. */
  document?: string;
  title?: string;
  status: RunStatus;
  actions: RunAction[];
  logs?: string;
  error?: string;
  /** The sources its inputs read, or in a dry run would read (adr/0025). */
  reads?: RunInput[];
}

/** What POST /automations/{id}/run answers. */
export interface TryResult {
  dry_run: boolean;
  /** A preview read its sources and made its asks for real (adr/0026). */
  preview?: boolean;
  event: string;
  runs: TryOutcome[];
  /** The scope holds more documents than this page went through. */
  more: boolean;
  next_offset: number;
}

export interface AutomationRun {
  id: string;
  status: RunStatus;
  duration_ms: number;
  limit_hit?: string;
  actions: RunAction[];
  reads: number;
  logs?: string;
  error?: string;
  created_at: string;
  /** What its reads of sources answered (adr/0025), each cut short; absent
   *  when it read none, or once it is 30 days old. */
  inputs?: RunInput[];
  /** What the automation kept when this run started (adr/0029), for 30 days. */
  state?: Record<string, unknown>;
}

/** One source a run's inputs read, and what it answered or why not. */
export interface RunInput {
  input: string;
  connection: string;
  kind?: string;
  bytes: number;
  took_ms?: number;
  error?: string;
  truncated?: boolean;
  /** The answer, cut at 64 KB: JSON, or a string when it was cut. */
  answer?: unknown;
  answer_cut?: boolean;
  /** A later step's (adr/0031): when it was due. */
  due?: string;
}

/** The error shape every failure takes, matching internal/api/errors.go. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
  ) {
    super(message);
    this.name = 'ApiError';
  }

  /** A denied read is reported as not-found, so these are the same case. */
  get isMissing() {
    return this.status === 404;
  }
  get isUnauthenticated() {
    return this.status === 401;
  }
}

/** A connection, as its owner (or whoever may use it) sees it (adr/0025).
 *  Never its URL or the value of its header. */
export interface Connection {
  id: string;
  name: string;
  kind: 'webhook' | 'slack' | 'teams' | 'claude-routine' | 'http' | 'postgres' | 'incoming' | 'jira';
  host: string;
  header_name?: string;
  description: string;
  example: string;
  enabled: boolean;
  /** How a script names it. */
  ref: string;
  call: string;
  created_at: string;
  updated_at: string;
  /** Whose it is; absent for the instance's. */
  owner?: { id: string; email: string; name: string; left: boolean };
  /** Who else may use it: on one's own. */
  /** Who it is shared with: to see its data, in the pages holding it, or to
   *  use it as well (adr/0038). An older server says no permission: use. */
  shared?: {
    type: 'user' | 'group';
    id: string;
    ref: string;
    name: string;
    everyone?: boolean;
    permission?: 'see' | 'use';
    at: string;
  }[];
  deliveries?: {
    since: string;
    delivered: number;
    failed: number;
    queued: number;
    last_delivered_at?: string;
    last_failed_at?: string;
    last_failure?: string;
    failing: boolean;
    /** An incoming connection's: requests taken and refused (adr/0027). */
    received?: number;
    refused?: number;
    last_received_at?: string;
  };
  /** Where other apps send to an incoming connection: its owner's alone. */
  address?: string;
  /** What scripts may send an API connection with actions.call (adr/0028),
   *  none when it is only read; and the plain headers sent with every request. */
  methods: string[];
  plain_headers: Record<string, string>;
  /** One that signs in with OAuth (adr/0032): through which app, for which
   *  scopes, as whose account, and why it needs signing in again. */
  oauth_app?: string;
  scopes?: string[];
  signed_in_as?: string;
  needs_sign_in?: string;
  /** The signature an incoming connection checks, and its header for
   *  hmac-sha256; absent, the address alone is the credential. */
  signature?: 'github' | 'stripe' | 'standard-webhooks' | 'hmac-sha256';
  signature_header?: string;
}

/** A request another app sent to an incoming connection (adr/0027). */
export interface ReceivedRequest {
  id: string;
  at: string;
  /** What the sender was told: 202 taken, else refused, and why. */
  status: number;
  reason?: string;
  method: string;
  content_type?: string;
  remote?: string;
  query: Record<string, string>;
  headers: Record<string, string>;
  /** The JSON, or the form's fields; text anything else. */
  body?: unknown;
  text?: string;
  bytes: number;
  /** How many automation runs it started. */
  runs: number;
}

/** A person's Connections page. */
export interface ConnectionsPage {
  own: Connection[];
  shared: Connection[];
  instance: Connection[];
  /** Whether members make their own, and the hosts theirs may point at. */
  policy: { members: boolean; hosts: string[] };
  /** Whether scripts post at all here. */
  posting: boolean;
}

export interface ConnectionInput {
  name?: string;
  kind?: Connection['kind'];
  url?: string;
  header_name?: string;
  header_value?: string;
  no_header?: boolean;
  description?: string;
  example?: string;
  enabled?: boolean;
  /** An API connection's (adr/0028): given, each replaces what it has. */
  methods?: string[];
  plain_headers?: Record<string, string>;
  /** Signing in through one of the instance's apps, for these scopes (adr/0032). */
  oauth_app?: string;
  scopes?: string[];
  /** An incoming connection's signature check (adr/0027): '' checks none. */
  signature?: string;
  signature_header?: string;
  signature_secret?: string;
  /** A Jira connection's account and API token (adr/0047); its url is the
   *  site. Given alone, either keeps the other. */
  email?: string;
  token?: string;
}

/** One of the instance's OAuth apps a person may sign in with (adr/0032). */
export interface OAuthApp {
  id: string;
  name: string;
  provider: 'google' | 'microsoft' | 'oauth2';
  scopes: string[];
}

/** One answer a question offers (adr/0045). */
export interface QuestionOption {
  label: string;
  /** This answer needs a comment saying why. */
  comment: boolean;
  /** This answer carries the draft as the person left it. */
  changes: boolean;
}

/** What went back to whoever asked: shown to the asker's side only. */
export interface QuestionReply {
  question: string;
  status: 'waiting' | 'answered' | 'expired' | 'withdrawn';
  answer?: string;
  by?: { email: string; name: string };
  at?: string;
  comment?: string;
  draft?: string;
  changed: boolean;
  /** A hash of the text, draft and answers as they were shown. */
  shown: string;
  data?: unknown;
}

/** A question put to people (adr/0045): answered once, by one of them, in
 *  these pages, and handed back unchanged to whoever asked. */
export interface Question {
  id: string;
  status: 'waiting' | 'answered' | 'expired' | 'withdrawn';
  /** Who asked, and the automation when a script did: "Dana (automation refunds)". */
  who: string;
  automation: string;
  asked_by: { name: string; email: string; agent: string };
  /** Whom it was put to, as written: emails and group:slug. */
  to: string[];
  text: string;
  draft: string | null;
  answers: QuestionOption[];
  shown: string;
  due: string | null;
  created_at: string;
  ended_at: string | null;
  /** It waits on the person reading, who may answer it now. */
  may_answer: boolean;
  /** The person reading asked it, or answers for whoever did. */
  mine: boolean;
  /** What it was asked through: web, api, mcp:Claude, automation:refunds. */
  via: string;
  answer?: {
    label: string;
    by: { name: string; email: string };
    at: string;
    comment: string;
    draft: string | null;
    changed: boolean;
  };
  withdrawn_by?: string;
  reply?: QuestionReply;
}

/* A person's chat (docs/adr/0050). */

/** A tool call as the person sees it: one plain sentence, and how it went.
 *  One that changes something (`asks`) waits for Do it or Don't. */
export interface ChatTool {
  id: string;
  name: string;
  sentence: string;
  asks?: boolean;
  // local: handed to the desktop app, to run in a folder on the person's
  // computer (docs/adr/0071).
  state: 'running' | 'done' | 'refused' | 'waiting' | 'declined' | 'local';
  /** The page the call read, or changed when `changed` says so. */
  page?: ChatPageRef;
  changed?: boolean;
  /** What a change waiting for the person would do. */
  preview?: ChatPreview;
}

/** A page as the chat names it to the person: one they may read. */
export interface ChatPageRef {
  document_id: string;
  address?: string;
  title?: string;
  version?: number;
  added?: boolean;
}

/** What a waiting change would do: the page and a diff of its text, a new
 *  page's text, or why it would not apply; then everything else it was given. */
export interface ChatPreview {
  address?: string;
  title?: string;
  retitled?: string;
  diff?: string;
  content?: string;
  /** What a send through a connection sends, exactly. */
  sends?: string;
  cut?: boolean;
  problem?: string;
  /** What to know before saying yes that the call's own words do not say. */
  notes?: string[];
  /** Everything else the call was given, whole: what the yes is to. */
  given?: ChatGiven[];
}

/** One thing a waiting call was given. A long one is drawn under its name. */
export interface ChatGiven {
  name: string;
  value: string;
  long?: boolean;
  cut?: boolean;
}

/** What a person was looking at when they wrote: a page, a passage of it, or a folder. */
export interface ChatItemContext {
  document_id?: string;
  address?: string;
  title?: string;
  version?: number;
  selection?: string;
  folder?: string;
  /** Pages the message points to: added to Raw from the chat, or picked with @. */
  pages?: { document_id: string; address?: string; title?: string; version?: number; added?: boolean }[];
}

/** What goes with a message: the page by id, a passage, a folder as space:path, and pages it points to. */
export interface ChatContext {
  document?: string;
  selection?: string;
  folder?: string;
  pages?: { document: string; added?: boolean }[];
}

/** One turn: what the person wrote, or what the chat wrote and the tools it called. */
export interface ChatItem {
  /** The message's id, for the Wrong mark (docs/adr/0052); none while it streams. */
  id?: string;
  role: 'user' | 'assistant';
  text: string;
  model?: string;
  tools?: ChatTool[];
  context?: ChatItemContext;
  /** The person's Wrong mark on an answer, with what they said. */
  wrong?: { note?: string; at: string };
  at: string;
}

/** A person's chat memory (docs/adr/0052): on or off, its page, and what
 *  last night changed. */
export interface ChatMemory {
  on: boolean;
  off: boolean;
  instance_off: boolean;
  page: ChatPageRef | null;
  note?: ChatMemoryNote;
}

/** A person's keeper (docs/adr/0063): GET /api/chat/keeper. */
export interface Keeper {
  on: boolean;
  /** False when management switched keepers off for everyone. */
  allowed: boolean;
  /** How many proposals wait on the person. */
  held: number;
  note?: KeeperNote;
}

/** What a night of the keeper left for the morning. */
export interface KeeperNote {
  at: string;
  proposed: number;
  pages: { address: string; title: string }[];
  /** What the raw pages hold that no wiki page covers. */
  uncovered: { topic: string; source: { address: string; title: string } }[];
}

/** A change the keeper proposed, held for its person alone. */
export interface KeeperProposal {
  id: string;
  document: { address: string; title: string };
  /** The raw page it came from; its address is empty when that page is gone. */
  source: { address: string; title: string };
  reason: string;
  diff: string;
  base_version: number;
  current_version: number;
  /** Why it no longer applies; then it can only be dropped. */
  problem?: string;
  /** Whether the person can edit the page, and so apply it themselves. */
  can_apply: boolean;
  created_at: string;
}

export interface KeeperState {
  keeper: Keeper;
  proposals: KeeperProposal[];
  /** After applying one: the page's new version. */
  version?: number;
}

export interface ChatMemoryNote {
  lines: string[];
  fixes?: { address: string; title: string; what: string }[];
  at: string;
  before: number;
  after: number;
  undone?: boolean;
}

export interface ChatConversation {
  id: string;
  title: string;
  items: ChatItem[];
  created_at: string;
  closed_at?: string;
  /** The model no longer gets the whole conversation, only its latest part. */
  long: boolean;
  /** Where its answers stand (adr/0070): answered, answering, waiting on the
   *  person, failed or stopped, with why. */
  state?: ChatConvState;
  state_reason?: string;
  /** Failed or stopped since the person last looked. */
  unseen?: boolean;
  /** A sub-session (adr/0070): the conversation that started it, its name,
   *  its mode and the report it left when it last ended. */
  parent?: string;
  name?: string;
  mode?: ChatMode;
  report?: ChatReport;
  /** The sub-sessions this conversation started. */
  subs?: ChatSub[];
  /** An answer under way on this server: the items end where it began, and
   *  its stream from the start draws the rest. */
  running?: { seq: number };
}

export interface ChatBudget {
  cents: number;
  /** Management set this person's budget, in place of everyone's default. */
  own: boolean;
  /** The group whose budget this is, when it is a group's. */
  group?: string;
  spent_micros: number;
  month: string;
}

/** An open conversation in the person's list (adr/0070): where it stands,
 *  without its messages. */
/** Where a conversation stands (adr/0070): done is a sub-session that
 *  finished its brief; waiting_sessions a conversation that waits for its
 *  sub-sessions. */
export type ChatConvState = 'idle' | 'working' | 'waiting' | 'failed' | 'stopped' | 'done' | 'waiting_sessions';

/** What a sub-session may change without asking. */
export type ChatMode = 'write' | 'ask' | 'suggest' | 'read';

/** What a sub-session left when it ended. */
export interface ChatReport {
  state: string;
  reason?: string;
  answer: string;
  pages?: { document_id: string; address: string; title: string }[];
  /** The addresses of the pages it changed. */
  changed?: string[];
  cost_micros: number;
}

/** A change a conversation waits on its person for: answered from
 *  Activity with its id, as Do it / Don't in the conversation would. */
export interface ChatAsked {
  id: string;
  tool: string;
  sentence: string;
}

export interface ChatSub {
  id: string;
  name: string;
  title: string;
  mode: ChatMode;
  state: ChatConvState;
  state_reason?: string;
  unseen?: boolean;
  report?: ChatReport;
  asking?: ChatAsked[];
  created_at: string;
  updated_at: string;
}

export interface ChatOpenOne {
  id: string;
  title: string;
  state: ChatConvState;
  state_reason?: string;
  unseen?: boolean;
  /** What it waits on the person for, while it waits. */
  asking?: ChatAsked[];
  created_at: string;
  updated_at: string;
  /** Its open sub-sessions, in the order they started. */
  subs?: ChatSub[];
}

export interface ChatState {
  /** The latest open conversation, in full. */
  conversation: ChatConversation | null;
  /** Every open conversation, the latest first (adr/0070); absent from a
   *  server before it. */
  open?: ChatOpenOne[];
  closed: { id: string; title: string; created_at: string; closed_at: string }[];
  models: string[];
  model: string;
  /** The person may add model keys of their own in Settings (adr/0072);
   *  models on them are named own:provider/model. */
  own_keys?: boolean;
  budget: ChatBudget;
  /** Why the person cannot send now; "" when they can. */
  refusal: string;
  busy: boolean;
  /** Their chat memory (docs/adr/0052). */
  memory?: ChatMemory;
  /** The agents they may ask through the chat (docs/adr/0051), the first 20
   *  by name; empty when there are none or `refusal` is set. */
  agents?: ChatAgent[];
  /** How many more they may ask beyond those listed; absent when none. */
  more_agents?: number;
}

/** An agent account a person may ask, as the chat lists it. */
export interface ChatAgent {
  /** What `ask_agent` takes, and what *ask …* names. */
  slug: string;
  name: string;
  /** The first paragraph of its instructions: what it knows, when to ask it. */
  about: string;
}

/** What sending, or deciding, streams back. */
/** What a chat answer streams. `seq` numbers the events of one answer from 1
 *  (adr/0070), so a window can follow it again from the last it had. */
export type ChatEvent = { seq?: number } & (
  | { type: 'started'; conversation: string }
  | { type: 'text'; text: string }
  | { type: 'tool' | 'confirm'; tool: ChatTool }
  | { type: 'waiting' }
  | { type: 'held' }
  | { type: 'done'; budget?: ChatBudget }
  | { type: 'stopped'; reason: string; budget?: ChatBudget }
  | { type: 'failed'; reason: string; code?: string }
);

/** Someone this person named in a transcript, whose voice is remembered for them (adr/0067). */
export interface Voice {
  name: string;
  /** How many recordings' speakers were given the name. */
  samples: number;
  /** How much of their speech the voiceprints were made from, in seconds. */
  seconds: number;
  named_at: string;
}
