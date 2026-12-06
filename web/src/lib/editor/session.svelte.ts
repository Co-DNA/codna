import type { DocDraft } from './drafts';
import type { EditFields } from './merge';
import type { Doc, DocumentStatus } from '$lib/types';

/** The text a page is written as: its body, with its frontmatter put back
 *  at the top as a `---` block (docs/adr/0049). Saved with
 *  `frontmatter_in_content`, the block is taken off again and kept apart, so
 *  what is typed there is the page's frontmatter. A version is written the
 *  same way, so a merge measures every side alike. */
export const editText = (d: { content?: string; frontmatter_text?: string }): string =>
  (d.frontmatter_text ?? '') + (d.content ?? '');

/** What an edit holds, and what of it has changed.
 *
 * `patch()` sends only the fields that differ from the document the edit
 * began from, plus the version it began from: the server treats a missing
 * field as "leave it", which is what lets one person retag while another
 * edits the body, and the version is what turns two people saving over each
 * other into a conflict rather than a silent overwrite. */
export class EditSession {
  title = $state('');
  content = $state('');
  tags = $state<string[]>([]);
  status = $state<DocumentStatus>('active');
  summary = $state('');
  baseVersion = $state(0);
  /** When a draft was restored into this session, its timestamp. */
  restored = $state<string | null>(null);

  #base = $state({ title: '', content: '', tags: '', status: '' });
  /** The fields of the version the edit is measured from, for a merge. */
  #basis = $state.raw<(EditFields & { version: number }) | null>(null);

  dirty = $derived(
    this.title !== this.#base.title ||
      this.content !== this.#base.content ||
      this.tags.join(',') !== this.#base.tags ||
      this.status !== this.#base.status,
  );

  begin(doc: Doc) {
    this.title = doc.title;
    this.content = editText(doc);
    this.tags = [...doc.tags];
    this.status = doc.status;
    this.summary = '';
    this.baseVersion = doc.version;
    this.restored = null;
    this.#from(doc);
  }

  #from(doc: Doc) {
    this.#base = { title: doc.title, content: editText(doc), tags: doc.tags.join(','), status: doc.status };
    this.#basis = { version: doc.version, title: doc.title, content: editText(doc), tags: [...doc.tags], status: doc.status };
  }

  /** What this person wrote, as fields a merge takes. */
  fields(): EditFields {
    return { title: this.title, content: this.content, tags: [...this.tags], status: this.status };
  }

  /** The version the edit will be saved against, as it was -- what a merge
   *  measures both sides from. Null when the text was written from another:
   *  a draft from an older version, or after "Overwrite with mine". */
  basis(): EditFields | null {
    return this.#basis?.version === this.baseVersion ? this.#basis : null;
  }

  /** Carries the edit onto a newer version of the document: `fields` are
   *  this person's changes merged with that version's, and from now on are
   *  measured from it. The note stays, as does a restored draft's notice. */
  rebase(onto: Doc, fields: EditFields) {
    this.title = fields.title;
    this.content = fields.content;
    this.tags = [...fields.tags];
    this.status = fields.status;
    this.baseVersion = onto.version;
    this.#from(onto);
  }

  applyDraft(d: DocDraft) {
    this.title = d.title;
    this.content = d.content;
    this.tags = [...d.tags];
    this.status = d.status;
    this.summary = d.summary;
    this.baseVersion = d.version;
    this.restored = d.savedAt;
  }

  snapshot(): DocDraft {
    return {
      version: this.baseVersion,
      title: this.title,
      content: this.content,
      tags: [...this.tags],
      status: this.status,
      summary: this.summary,
      savedAt: new Date().toISOString(),
    };
  }

  patch(): {
    title?: string;
    content?: string;
    tags?: string[];
    status?: DocumentStatus;
    change_summary?: string;
    expected_version: number;
    frontmatter_in_content?: boolean;
  } {
    const body: ReturnType<EditSession['patch']> = { expected_version: this.baseVersion };
    if (this.title !== this.#base.title) body.title = this.title;
    if (this.content !== this.#base.content) {
      body.content = this.content;
      body.frontmatter_in_content = true;
    }
    if (this.tags.join(',') !== this.#base.tags) body.tags = [...this.tags];
    if (this.status !== this.#base.status) body.status = this.status;
    if (this.summary.trim()) body.change_summary = this.summary.trim();
    return body;
  }
}
