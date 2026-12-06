# 0049 · A page's frontmatter is written at its top

**Status:** Accepted · 2026-11-17; built. It keeps the frontmatter contract of
[export.md](../export.md): the text is stored without frontmatter, and the keys CoDNA does not own
are kept in `frontmatter_extra`.

## Context

CoDNA has kept frontmatter from the start. An import fills it, the API takes it as a map, Page
info lists it, and an export writes it back above each file's text. Nobody could write it any other
way:

- **The editor had no place for it.** A `---` block typed at the top of a page was saved as text,
  and read as a rule, a paragraph and a heading.
- **AI tools could neither see it nor set it.** `get_document` gave the text alone, though a
  recording's page keeps where its transcript stands in its frontmatter "for an agent reading the
  page", and the write tools took only text.

A `---` block at the top of the text is how frontmatter is written in Obsidian, Jekyll and Hugo,
and it is what an AI tool writes unprompted.

## Decision

**A `---` block at the top of a page's text is its frontmatter. CoDNA takes it off the text when
the page is saved and keeps it apart, as an import does. The editor puts it back at the top while
the page is written, and AI tools read it in `get_document`'s header.**

### The rule

- A block is a first line that is `---`, YAML, and the next line that is `---`. The YAML is keys and
  values, or nothing at all (`markdown.SplitHeader`, and the editor's `frontmatter.ts`, which marks
  the same lines).
- **Saved, the block is taken off the text, whoever saves it:** the editor, the API, an AI tool or
  an automation. Its keys replace the page's frontmatter. `title`, `tags` and `status` in it are
  used when the save does not give them. CoDNA's other keys (`id`, `space`, `path`, `slug`,
  `version`, `created`, `updated`, `author`, `source`) are rewritten on export, so they are dropped.
- **A save with no block leaves the frontmatter as it was.**
- **A block whose YAML does not read stays in the text.** Three dashes, a sentence and three dashes
  are also a rule, a paragraph and a heading. Refusing them would break pages written before.
- **The YAML is plain** (added 2026-12-05, `internal/markdown/plainyaml.go`). A block is not read,
  like one whose YAML is broken, when it names a value to use it again (`&name`, `*name`, `<<`),
  nests more than 64 levels deep, or holds more than 1,000 keys in one map. Frontmatter comes from
  anyone, and each of the three made a little text cost the server everything: nine lines of
  aliases unfold to tens of gigabytes when the frontmatter is kept as JSON, and the YAML library
  reads deep nesting and one very large map in time that grows with the square of their size. The
  check reads the tokens, so a quoted `&` or `*` is text, and what passes is read in time
  proportional to its size. Lists of any length, and any number of maps, are unaffected. The same
  holds for frontmatter given as YAML to an AI tool's `frontmatter` and for a file's own block on
  import. An `&` or `*` that starts a value was never text in YAML; the refusal says to quote it.
- Raw is never touched: its text is evidence.
- What is stored does not change, so nothing is migrated: `content` never starts with frontmatter
  ([data-model.md](../data-model.md)).

### In the editor

- **Opened for editing, the page's frontmatter is a `---` block at the top of its text**
  (`frontmatter_text` on a document). The block is in CoDNA's own form: keys in order, a short list
  on its key's line, a date as a date, no comments. It is written from the values kept, not from
  what was typed.
- **Saved with `frontmatter_in_content`, the block is the whole of the frontmatter.** Taking it out
  takes the frontmatter away. A block whose YAML does not read is refused with the line it is on;
  nothing is saved, and the text stays to be put right.
- **Live preview draws the block as the page's properties,** as reading does (below), until the
  cursor goes into it: a click on a row puts the cursor at that key's value, and the block shows as
  written, small and in a typewriter face. So clicking into a page to edit it moves nothing. The
  editor reads the YAML to draw it (`js-yaml`, its core schema); a block that does not read stays as
  written. The title heading below it is still left out, and the cursor starts past both.

### On the page

- **Reading, a page shows its frontmatter above its text,** a row a key, as Notion lists a page's
  properties (`Properties.svelte`), with a rule between them and the text. The editor draws the same
  component in the same place. Page info still lists every key as it is kept.
- **A key is shown as a label,** its words apart and the first capitalised: `job_title` is "Job
  title". A key with spaces in it, or a word cased on purpose (`CoDNA`), is kept as written. An icon
  says what its value is.
- **A value is drawn as what it is:** a link goes to its page, a web address (without its
  `https://`) and an email are links, a date is written the reader's way with the date as written
  on hover, true and false are a box ticked or not, and a list's items are tags. Any other string is
  a line of the page's text; anything more than a line (`# 1`, `- first`) stays as written.
- **Empty values are left out.**
- **A raw page that CoDNA filed shows no properties.** Its frontmatter is what CoDNA wrote down
  about a file or a recording it took in: its name, its type, when it came, how a transcript stands.
  Page info lists it, and a recording's panel draws what a reader needs of it. An imported note
  shows its own keys, without the ones the import wrote (`imported_from`, `source_id`,
  `original_filename`, `archive`, `import_id`, `ingested_at`).
- Merges, drafts, the compare panel and restoring a version all work on the text with the block at
  its top. A change to the frontmatter merges and compares like any other change.

### For AI tools

- **`get_document`'s header has a `frontmatter:` line, with the YAML indented under it.** It is apart
  from the text, so text quoted for `edit_document` is unchanged.
- **`create_document` and `update_document` take `frontmatter`:** YAML, with or without its `---`
  lines. It is a string, because some clients refuse a schema with an open-ended object in it.
  `update_document`'s replaces the frontmatter, and `{}` removes it.
- **A block at the top of `content` does the same.** The result says the block became the
  frontmatter, or that it was kept as text and why.

### Links in it

Frontmatter often holds links: an Obsidian contact's `company: "[Evex](../evex.md)"`. Kept in the
text, such a link made an edge; taken off, it would have stopped. So **every string in a page's
frontmatter is read for links as its text is** (`markdown.ExtractPageLinks`):

- It is an edge, and its target lists the page as a backlink.
- **A move rebases it,** in the move's own revision, with the text's.
- **Updating or dropping it after its target moved changes it where it is written,** in the
  frontmatter, the text, or both.
- **The page shows it as a link,** above its text and in Page info.
- **An import rewrites it as it rewrites the text's links:** an Obsidian note's
  `company: "[[Evex]]"` becomes a link to Evex's page.

A `[[wiki link]]` saved into a page is not read as a link, in frontmatter or in text; only an import
turns one into a markdown link.

### History

A version has always kept its frontmatter (`document_revisions.frontmatter_extra`). Two things are
new:

- **Restoring a version restores its frontmatter too.**
- **A diff puts each side's block at its top,** so a version that changed only the frontmatter
  shows the change.

## Consequences

- **The block comes back in CoDNA's form.** Comments in the YAML, and the order of its keys, are
  lost at the first save.
- **A page saved in the editor that starts with `---` and has another `---` line below it is read
  as frontmatter,** when there are only keys and values between the two. Every tool that reads
  frontmatter does the same; a rule at the very top can be written `***`.
- **Pages saved with a block in their text before this keep it** until they are next saved, which
  takes it off.
- **A move writes the frontmatter as well as the text,** since links in it are rebased
  (`MoveDocument` sets `frontmatter_extra`).
- **The editor parses the whole text again when a block starts or stops being frontmatter**
  (its closing line typed or deleted). A parse that carries on from the last one would keep the
  first line as a rule. So the editor reads the block only in a text known to have one.

## Alternatives rejected

- **Keeping the block in the text and reading the frontmatter from it.** What was typed would come
  back exactly, but the text would no longer be the page's body: export, search, links, comment
  anchors and every reader would have to skip it, and frontmatter given over the API would have to
  be written into the text.
- **A form for properties beside the title.** It would be a second way to write what Obsidian users
  and AI tools already write as text, and a form for any YAML (lists, nested maps) is a YAML editor
  anyway. The properties are shown there, but written in the block.
- **Showing every key on every page.** A recording's page has seventeen, from its file's size to
  when its meeting ended, written for agents and for CoDNA itself.
- **The properties under the title, and the block as written in the editor.** The two differed in
  height, so the text jumped when a click opened the editor.
- **Refusing every save whose text starts with a block that does not read.** It would refuse pages
  that start with a rule.
