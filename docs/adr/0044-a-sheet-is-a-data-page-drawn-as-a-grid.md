# 0044 · A sheet is a data page CoDNA draws as a grid, and AI tools write one from a spreadsheet

**Status:** Accepted · 2026-11-12, the day it was proposed. Steps 1 and 2 (the grid and `write_sheet`) are built; downloads and uploads are not. It builds on data pages from
[0042](0042-a-dashboard-keeps-what-people-change-in-it.md) (a dashboard reads the data pages it
names), datasets from [0036](0036-a-page-can-be-a-dashboard.md) (a page can be a dashboard) and page
files from [0015](0015-page-owned-files.md) (images and files belong to a page). It keeps to the
direction of 2026-10-25 (`wiki:decisions/codna-sits-under-the-ai-tools`): CoDNA stores what AI tools
write, and builds no editor to compete with theirs.

## Context

On 2026-11-12 a pilot user asked: "Can Claude add Excel files the way it adds documents?" Her team
keeps working figures in spreadsheets. They want their AI tool to put a spreadsheet where the rest of
their knowledge already is, and to read it back later.

Today an AI tool has three options, and none of them works well:

- **A markdown table.** Agents can write one now. It works for twenty rows. At two hundred rows it
  can't be read, all its values are text, and it doesn't export to anything a spreadsheet opens.
- **A data page** (0042). `publish_dashboard` with datasets and no HTML stores rows as JSON in the
  page, with a version for each change. Agents read it with `get_document`. But a person opening the
  page sees a block of JSON. It only looks like a table once someone publishes a drawing for it.
- **The file itself.** An AI tool can't add a file to a page at all: 0015 gave agents `get_file` for
  reading and nothing for writing. People can upload only PNG, JPEG, GIF, WebP and PDF.

Underneath, the request is that the company memory should hold tables as well as prose. It is not a
request for a spreadsheet application. Claude, ChatGPT, Google and Microsoft each have one, with
formulas, charts and co-editing, and the decision of 2026-10-25 stops CoDNA competing on editors.
What they don't have is one table that every AI tool can read and write, kept with the company's other
knowledge and governed the same way: who can see it, what read it, and every version.

## Decision

**A sheet is a data page whose datasets are rows, and CoDNA draws those datasets as a grid itself,
with no drawing to publish.** AI tools write sheets with a tool named for what people ask for. People
can download a sheet as `.xlsx` or CSV, and turn an `.xlsx` or CSV they upload into one.

### A sheet is not a new kind of page

**CoDNA still gives the data no shape** (0042). A sheet has no column types, no schema and no row
IDs. It is a page with one or more datasets, under `## Data` as 0036 has them. What makes it a sheet
is only how a dataset is drawn:

- **A dataset is drawn as a grid when it is rows:** an array of objects whose values are strings,
  numbers, booleans or null. The columns are every key that appears, in the order they first appear.
  A missing key is an empty cell. A dataset of any other shape is shown as JSON, as it is now.
- **One dataset is one tab.** A page with several datasets of rows shows them as tabs named after the
  datasets, the way a workbook shows its worksheets.
- **This applies to every page with datasets,** dashboards included. A dashboard's drawing is still
  what its page shows first. Its datasets below the drawing become grids too.
- **The grid is for reading.** Sort, filter, column widths and hiding columns happen in the browser,
  for that person, and are not saved. Selecting cells and copying them pastes into Excel or Google
  Sheets as a table.
- **Changing a sheet works the same as changing any data page.** An AI tool writes it again; an
  automation keeps it current with `actions.write`; a person edits the JSON in the editor. The editor
  gets no grid editing (see "What this does not decide").

The page text above `## Data` says what the sheet holds and where its figures come from, so the next
person, or AI tool, can trust it or check it. `write_sheet` asks for that description.

### AI tools write sheets with `write_sheet`

A new MCP tool. It does exactly what `publish_dashboard` does with datasets and no HTML, through the
same service and under the same limits. It has its own name because an agent asked to "put this Excel
into CoDNA" will look for a sheet, not a dashboard.

- **`write_sheet`** takes `address`, `title`, `description` and `sheets`, a name to an array of rows.
  A new page needs all four. On an existing page, a named sheet replaces the dataset of that name,
  `null` removes one, and any sheet not named is kept. That is 0036's rule, so an agent that updates
  one tab can't wipe out the others.
- **Values, not formulas.** A cell holds what the formula worked out. The AI tool does the
  arithmetic, as it already does in its own sandbox, and the page says how a column was worked out
  when that matters. When it reads a spreadsheet's file, it takes the cached values.
- **Reading back** stays with `get_document`, which returns the datasets with the rest of the page.
  Its header names each sheet with its row and column counts, so an agent can decide whether to read
  the whole page.
- **The tool's description says how to add a spreadsheet:** read the file in the agent's own sandbox
  (claude.ai, ChatGPT and Claude Code can all read `.xlsx`), then call `write_sheet` with its rows,
  one sheet per worksheet, and the first row as the keys. That answers the pilot's question as it was
  asked, with nothing new for the AI tool to upload.
- **What AI tools are told** (the initialize instructions and `docs/mcp.md`) gains one line: a table
  of more than a few rows belongs in a sheet, not a markdown table.

### Downloading a sheet as `.xlsx` or CSV

- The page menu has **Download as Excel** (one worksheet per dataset of rows) and, from each tab,
  **Download as CSV**. The API gets the same: `GET /api/documents/<space>/<path>/sheet.xlsx` and
  `/sheet/<name>.csv`. Both are in the `content` class and follow the reading rules of
  [0015](0015-page-owned-files.md)'s files route (the same 404 whether the page exists or not).
- **Nothing in a cell runs.** In `.xlsx`, every cell is written as a value, and a string that starts
  with `=`, `+`, `-` or `@` is still a string. In CSV, such a string gets a leading `'`, the usual
  defence against formula injection, because a sheet's text came from an AI tool or a source system
  that nobody checked.
- `.xlsx` is written with [excelize](https://github.com/qax-os/excelize) (BSD-3-Clause), which is also
  used to read uploads below. It is the one new dependency.

### Making a sheet from an `.xlsx` or CSV people upload

- **New → Sheet from a file** on a folder, and dropping an `.xlsx`, `.csv` or `.tsv` on the import
  page, make a sheet. Each worksheet becomes a dataset named after it (slugified). The first row
  becomes the keys. Each value is a number, a boolean or a string, taken as the cell's cached value.
  Merged cells, formatting, charts and comments are left behind. The page text says what was dropped
  and from which file.
- **The original file stays on the page**, as a page file under 0015, so nothing someone gave CoDNA is
  lost. `.xlsx` and `.csv` join the allowed types, as **downloads only** (`Content-Disposition:
  attachment`), as PDFs already are. `.xlsm` and the old binary `.xls` are refused: one can carry
  macros, and the other can't be checked.
- **The type comes from the bytes,** as 0015 requires. An `.xlsx` is a zip, so it passes only if the
  zip has `[Content_Types].xml` declaring a worksheet and no `vbaProject.bin`. It is opened with
  limits on its uncompressed size and entry count, so a zip bomb fails at the limit and not on the
  server's memory.

### Limits

- **A sheet page is at most 1 MB**, about ten thousand rows of ten short columns. Every version is
  kept forever, so a sheet should hold what people and AI tools read, such as this quarter's figures,
  and not a source system's whole table. A bigger upload is refused, and the message says how many
  rows would fit.
- **At most 50 datasets** on a page, and 500 columns in one.
- An uploaded `.xlsx` is at most 20 MB, the limit 0015 sets for every file, and at most 100 MB once
  uncompressed.

## What this does not decide

- **Editing cells in a grid.** Correcting a figure means editing the JSON in the editor, or asking the
  AI tool. A grid editor is the start of a spreadsheet application, which is on the 2026-10-25 stop
  list. It is reconsidered only if a paying customer's people, not their AI tools, are the ones
  keeping a sheet current.
- **Formulas, charts and pivots.** A chart of a sheet is a dashboard (0036): a drawing that names the
  sheet as a data page (0042).
- **AI tools uploading files.** An `attach_file` tool, which would also let agents add images, is not
  part of this. Sending a file as base64 in a tool call is large and differs between clients, and
  reading the file in the sandbox and calling `write_sheet` covers the question that was asked. It
  gets its own decision if a request needs the original file kept.
- **Slides and documents.** Writing together and decks stay with Claude, Google and Microsoft.

## Consequences

- **The pilot's question has an answer it can try:** "Claude, put this spreadsheet into CoDNA" gives a
  page the whole team sees as a table, that every AI tool reads back, and that downloads to Excel.
- **One table for every AI tool.** A sheet written from ChatGPT is read from Claude, with the same
  sharing, read audit (0033) and history as any page. The decision of 2026-10-25 rests on exactly this.
- **Data pages get easier to read for free.** Every data page and dashboard dataset made under 0036
  and 0042 shows as a grid, with no change to the data.
- **The history is the sheet's history.** 0036 writes an array one row per line, so a version diff
  shows which rows changed and who, or which AI tool, changed them.
- **People who expect Excel will miss it.** No formulas and no typing into cells. The page says the
  figures came from an AI tool or a file, and a person who needs to work on them downloads the
  `.xlsx`. That is intended, but it has to be said in the guide, or it reads as a broken spreadsheet.
- **A second tool does what one tool already does.** `write_sheet` and `publish_dashboard` without
  HTML make the same page. That's acceptable: tools are chosen by name, and both call one service.
- **Every version is kept,** so a sheet rewritten every hour by an automation grows its history fast.
  The 1 MB limit bounds each version, not all of them. If that becomes a problem, pruning old versions
  of data pages is a separate decision.

## Alternatives rejected

- **A spreadsheet editor with formulas.** It's what the request sounds like, and it's the race the
  decision of 2026-10-25 left: Claude, Google and Microsoft each out-build CoDNA on it.
- **Keeping the `.xlsx` as a file with a preview.** The pilot gets back the file it gave. But AI tools
  can't read it with `get_document`, search can't see its cells, and a new version is a new opaque
  file with no diff. That's a file share, not memory.
- **A table page kind with typed columns.** Columns typed as date, money or person, with checks on
  them. That's the predefined structure CoDNA decided against on 2026-11-11: the data stays JSON that
  its author shapes.
- **Markdown tables only, drawn better.** They are already allowed, and stay so for short tables. They
  hold only text, they become unreadable as markdown, and a single changed cell shows up in a diff as
  the whole line.
- **Linking out to Google Sheets or Excel online.** Each AI tool needs its own access, the figures
  leave the instance (and Georgia), and CoDNA's read audit and history stop at the link.

## Building it

1. **The grid.** Datasets of rows are drawn as grids with tabs, in reading view, on every page with
   datasets. Sort, filter and copy. No server change.
2. **`write_sheet`**, the instruction line, `docs/mcp.md` and a skill page, `wiki:skills/add-a-sheet`.
   Tested from Claude Code and claude.ai with a real `.xlsx`. This is the step the pilot tries.
3. **Downloads** as `.xlsx` and CSV, with the formula-injection checks and their tests.
4. **Uploads** of `.xlsx`, `.csv` and `.tsv`, with the zip checks, the original kept as a page file,
   and import's archive path (0016) turning loose spreadsheets in a zip into sheets.

Steps 1 and 2 are enough for the pilot. 3 and 4 follow when it uses them.

## Settled when it was accepted (2026-11-12)

Tornike accepted it with the defaults proposed:

- 1 MB for a page written with `write_sheet`, and 50 sheets. Still to check against a real
  spreadsheet from the pilot.
- No `columns` input: the columns are in the order their keys first appear. An AI tool that wants
  another order gives the first row every key in that order.
