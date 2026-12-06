# Dashboards

A dashboard is a page that draws its numbers: charts, figures and tables, made by an AI tool and
shared like any other page ([adr/0036](adr/0036-a-page-can-be-a-dashboard.md)). Claude makes
dashboards in claude.ai and in Claude Code; asked to put one on CoDNA, it publishes it here, where
the people it is for can open it, and an automation can keep its numbers current.

## What a dashboard is

A page, in markdown, like every other: what the dashboard shows, the line that shows it, and the
data it draws.

````markdown
Spend for each campaign over the last 30 days, from the campaign database.

![Campaigns](campaigns.files/dashboard.html)

## Data

```json stats
[
{"day":"2026-11-05","campaign":"Autumn","spend":120.5,"clicks":3400},
{"day":"2026-11-05","campaign":"Welcome","spend":80,"clicks":2100}
]
```

```json target
{
  "spend": 100
}
```
````

- **The drawing** is an HTML file of the page, `campaigns.files/dashboard.html`, beside it as its
  images are ([files.md](files.md)). The image line shows it where it is, as wide as the page's
  column and as tall as what it draws. Writing the page, its place and name stand for it; it is
  drawn when the page is read.
- **The data** is each fenced block whose info string is `json` and a name: a **dataset**. Its body
  is one JSON value, most often rows as an array of objects. A drawing reads its own page's
  datasets and nothing else. Reading a page that shows a drawing, each folds away under its name
  and size. On any other page, a dataset of rows is drawn as a grid ([Sheets](#sheets)).

Because the data is in the page:

- an AI tool reading the page reads the numbers, and can answer from them;
- every change to them is a version in the page's history, and a diff shows which rows changed;
- a number corrected by hand in the editor is the number the dashboard draws.

Everything else is the page's: who can see it, its folder, search, the trash, export. A dashboard is
shared, moved and deleted as a page is.

## Publishing one

An AI tool publishes with `publish_dashboard` over MCP; anything with a token can
`POST /api/dashboards`. Both take:

- `document`: the page. An address for a new one, such as `output:dashboards/campaigns`, or an
  existing page's address or id.
- `title`: what people call it. Needed for a new page.
- `description`: markdown, saying what it shows and where its numbers come from. Needed for a new
  page.
- `html`: the drawing, at most 1 MB. Needed for a new page.
- `data`: datasets by name (letters, digits, `-` and `_`, up to 64). `null` takes one out.
- `change_summary` and `expected_version`, as for any edit.

A new page is made as the person, private to them until it is shared. Publishing to a page that is
there is an edit, by someone who can edit it, and a new version:

- **With a description**, the page is written whole: the description, the drawing, then `## Data`
  and its datasets.
- **Without one**, only what is given changes and the page's own text stays. A new drawing is added
  (`dashboard-2.html`, and on) and the image line points at it, so older versions still show the
  drawing they had. A dataset given replaces the block of that name, or is added at the end; one
  not given stays as the page has it.

`output` is for a dashboard an automation refreshes, as it is for reports; `wiki` for one kept by
hand. A dataset should be what the dashboard shows, summed up (30 days of daily totals, not every
event): every version is kept.

### Writing the drawing

The drawing is a whole HTML document or a fragment. CoDNA puts a script before its own that
provides:

- `codna.data(name)`: a dataset, as the page has it, a fresh copy each time. `undefined` for a
  name the page does not have.
- `codna.datasets`: the names of the page's datasets, in its order.
- `codna.page`: the page's `title`, `address`, `version` and `updated_at`, and `editable`: whether
  a change this drawing asks for, for this person, will be taken.
- `codna.theme`: `light` or `dark`, as the page around it is shown.
- `codna.problems`: datasets whose block is not JSON, by name, with why.
- `codna.state`, `codna.changed`, `codna.remember` and `codna.add`: what people change in the
  dashboard, and how a drawing keeps it. See [What it keeps](#what-it-keeps).
- `codna.copy(text)` and `codna.open(href)`: text to the clipboard, and a link opened by the page.
  See [Handing off](#handing-off).
- `codna.sources`, `codna.stateOf(name)`, `codna.changedOf(name)` and `codna.href(address)`: the
  data pages the page names. See [Data pages](#data-pages).

and CSS variables in CoDNA's colours for that theme, as plain values a chart drawn on a canvas can
read: `--codna-fg`, `--codna-muted`, `--codna-bg`, `--codna-panel`, `--codna-border`,
`--codna-accent`, `--codna-ok`, `--codna-warn`, `--codna-bad`, `--codna-series-1` to
`--codna-series-8`, `--codna-font` and `--codna-font-mono`. The page's text colour and font are its
defaults, and its background is the page's.

What it may load and do is in [Serving the drawing](#serving-the-drawing). In short: scripts and
styles inline or from cdnjs, jsDelivr's npm packages or unpkg at an exact version, fonts from
Google Fonts, images as `data:` URLs, and nothing else from the network. Draw to the width it is
given, which is the page's column and narrow on a phone, and let its height follow what it draws: a
drawing sized to the window's height has nothing to grow into. A link opens in a new tab, opened by
the page; `window.open`, downloads, forms, storage and dialogs do nothing.

## What it keeps

A dashboard can be worked in, not only read: a task ticked as done, a note, a deadline moved. What
people change is the page's **state**, a JSON value under each key, kept by CoDNA beside the page
([adr/0042](adr/0042-a-dashboard-keeps-what-people-change-in-it.md)).

```js
const done = codna.state['done.' + task.id] === true
box.addEventListener('change', () => {
  codna.remember('done.' + task.id, box.checked ? true : null)   // null takes the key out
    .catch((err) => { box.checked = !box.checked; say(err.message) })
})
window.addEventListener('codna:state', draw)   // changed here, in another tab, or by someone else
```

- `codna.state`: what the page keeps now, a fresh copy each time. `codna.changed[key]` is who had
  the dashboard open when that key was last changed (`by`, a name) and when (`at`).
- `codna.remember(key, value)` sets one key to any JSON value; `null` takes it out.
  `codna.add(key, number)` adds to a number, starting from 0, and answers with the new number. Both
  answer with a promise, and a change that is refused rejects it with why.
- A `codna:state` event on `window` says the state changed; `event.detail.keys` names the keys. It
  is said for a drawing's own changes too, once they are kept.

**The datasets are what the sources say. The state is what people changed.** A drawing lays the
second over the first, and an automation refreshing the numbers never writes over a tick. CoDNA
gives neither a shape: the keys and values are whatever the drawing chooses.

- **Whoever can edit the page changes its state; whoever can read it sees it.** `codna.page.editable`
  says which, so a drawing can show a tick box as read-only.
- **A drawing changes it only while whoever published the drawing can edit the page too.** A drawing
  is its publisher's code, running in front of someone else. Anyone who can edit the page can
  publish the drawing again as their own.
- **It is no version of the page.** A tick adds nothing to the history, and reverting the page does
  not change it.
- **Each change starts the automations that hear of it** (`state.changed`, scoped to the page),
  once for each request, however many keys it changed, and for keys forgotten under the page too.
  They are told which keys changed, their values now, who changed them and which drawing asked
  ([automations.md](automations.md#event-driven), [adr/0055](adr/0055-an-outside-service-works-as-an-app.md)).
  That is how a click starts work: the drawing remembers a request, and its owner's automation
  decides what to call.
- **The name on a key is who was looking, not who decided.** The drawing's code made the change
  while they had it open.
- **Limits:** 256 KB and 2,000 keys for a page, 16 KB for a value, 128 characters for a key, 100
  changes in one request, and 60 requests a minute for one person on one page. A value is measured
  as it is kept: a number is written out in full, so `1e300` counts as three hundred digits. A key
  cannot be `__proto__`.
- **Publishing a drawing again makes it yours,** with the same HTML too: the page then shows a file
  of its own that you published. That is how a drawing changes hands when whoever published it has
  left or can no longer edit the page.
- **A drawing is run only while whoever published it can read the page.** Left by someone who has
  gone, or lost the page, it would go on being handed the page's numbers and what people change in
  it. In its place the page says it is not drawn, and whoever can edit the page is offered
  **Publish it as mine**: the same drawing, from then on their code, run on this page and on the
  data pages its publisher had named that they can read
  (`POST /api/documents/{id}/drawing/adopt`, with `drawing`, its file's name). Links in the page
  that its publisher had not named are not named by taking it. The code then runs with the taker's
  rights: where its publisher could only read a data page it had named and the taker can edit it,
  it can now change what that page keeps. The page says which data pages came with it.
- **An imported dashboard draws no data page** until its drawing is published again with
  `sources`: an export does not carry what its publisher named.

The drawing has no way to CoDNA's API. It asks the page around it, and the page asks the API as the
person looking. The request names a key and a value and nothing else, so a drawing cannot reach
any page but the one it is on.

Under the page, **What it keeps** lists each key, its value, and who changed it when, once there is
anything kept. Whoever can edit the page can forget a key there, or all of them.

Over the API: `GET /api/documents/{id}/state`, `POST` to it with `{"changes": [{"key", "value"}]}`
or `{"key", "add"}`, and `DELETE` with `?key=` for one key or without for all. A page passing on a
drawing's request adds `drawing`, its file's name, and `on` for a [data page](#data-pages).

## Handing off

A drawing cannot send anything. It can hand text to the person, who sends it themselves
([adr/0042](adr/0042-a-dashboard-keeps-what-people-change-in-it.md)):

- **`codna.copy(text)`** puts text on the clipboard, at most 64 KB, and the page says "Copied from
  the dashboard". It answers with a promise. A drawing never reads the clipboard.
- **A `mailto:` link opens the mail app,** clicked like any link or given to `codna.open(href)`. The
  page keeps of it who it is to, the subject, the body, cc and bcc, and drops anything else. A link
  longer than 8,000 characters is not opened: copy the text instead.
- **A web address opens in a new tab,** as before: a chat opened with a draft in it, or a message
  in web mail, is a web address. `codna.open(href)` opens one from script. No other kind of link is
  opened: it would start a program on the person's computer with text a drawing wrote.

Copying, opening mail and opening a web address happen only while the browser says the person has
just clicked or pressed a key, so a drawing does none of them by itself: one that could open a site
whenever it was looked at could put a false sign-in page in front of the reader. A click inside the
drawing counts for the page around it in Chromium and WebKit (tried 2026-11-11). A click on the page's own controls does not count for
a drawing: the browser cannot tell the two apart, so within five seconds of one the page asks
instead. Where the page cannot tell that the person clicked in the drawing, it asks them once, for
each drawing and each of the three, and remembers the answer while the tab is open. A no is final for
that tab.

**A drawing is put back where it was.** It is unloaded while someone types in the page, and loaded
again at each new version. The page keeps the `#…` the drawing was at and loads it there, so a
person looking at `#issue-42` still is. Anything else it wants back, it keeps in the state.

## Data pages

The data can be one page and each view of it another. A **data page** is a page with datasets and
no drawing. A dashboard names the data pages it draws from, and several dashboards can name the
same one: a team's tasks are kept once, and each person publishes their own view.

```markdown
## Data

[issues](../pm/issues.md)
[projects](../pm/projects.md)
```

- **A link on a line of its own under `## Data` names a data page.** Its text is the name the
  drawing uses: `codna.data('issues/tasks')` is the dataset `tasks` of that page. They are ordinary
  links, so the data page's backlinks list the dashboards that draw from it.
- **`codna.sources.issues`** is that page's `title`, `address`, `version` and `editable`.
  `codna.href(address)` is a page's web address, for a link to it, such as from a row to the raw
  page it came from.
- **Whoever publishes the drawing names what it draws, as `sources`.** The names are kept with the
  drawing: those given as `sources` when publishing, and those its publisher had named before where
  the link still leads to the same page. A link that is only in the page names nothing: not one
  someone else added or pointed at another page, and not one in a description, on a new page
  either. Anyone who edits the page can change a link, the drawing is somebody else's code, and a
  page's text is read and sent back by AI tools and scripts, links and all. Publishing says which
  linked data pages the drawing was not published to draw (`unnamed`), and refuses `sources` for a
  drawing someone else published. What a publisher named for an older drawing of the page is taken
  back when they name for a new one.
- **A publisher can name one from the page.** Under their own drawing, they are shown each link it
  was not published to draw, with the title and address of the page it leads to, and **Draw it**
  names that one after asking. Only the drawing's publisher is shown it, and the name is given for
  the page the link led to when they looked: pointed elsewhere in between, it names nothing
  (`POST /api/documents/{id}/drawing/sources` with `drawing`, `name` and `document`, the page's id).
  To stop drawing a page, take its name out with `sources` and
  `null`: deleting the link in the editor hides it, but the name is kept until the next publish.
  A script's write with a `drawing` draws the data pages its owner named for the drawing it
  copies, where its content links to them by the same names.
- **Both must be able to read it.** A data page is handed to a drawing only if the person looking
  and whoever published the drawing can both read it now. Otherwise it is left out and
  `codna.problems[name]` says it was not given, in the same words whatever the reason: the page
  is not there, the person looking cannot read it, the drawing's publisher cannot, or they did not
  name it. A drawing is
  its publisher's code, and it can send what it is handed outside, so it is handed nothing its
  publisher could not read, and is not told which pages those are.
- **What a data page keeps is shared by every view of it.** `codna.stateOf('issues')` and
  `codna.changedOf('issues')` read it, and `codna.remember(key, value, { on: 'issues' })` and
  `codna.add(key, n, { on: 'issues' })` change it, when the person looking and the drawing's
  publisher can both edit the data page. The `codna:state` event's `detail.on` names it.
- **It stays current while open.** A new version of a data page loads the drawings that draw from
  it again, and a change to what it keeps reaches them as it is.
- **Limits:** eight data pages for one dashboard, and 2 MB handed to a drawing altogether: its own
  datasets and state, and theirs. A data page that would pass that is left out whole.

`publish_dashboard` and `POST /api/dashboards` make a data page when given `data` and no `html`,
and write the links for a dashboard given `sources`: `{"issues": "output:pm/issues"}`, with `null`
to take one out. A page named must be one the publisher can read. Publishing a new description
keeps the data pages the page names, as it keeps its datasets. A Data section written by hand in a
way the links cannot be put into is refused, saying so: under `## Data`, each data page is a link
on a line of its own, with a blank line before any prose. An automation keeps a data page
current as it does a dashboard, with `actions.write({ into, data })`.

## Sheets

A **sheet** is a dataset of rows drawn as a grid: an array of at least one object, every value text,
a number, `true`, `false` or `null` ([adr/0044](adr/0044-a-sheet-is-a-data-page-drawn-as-a-grid.md)).
It is not a kind of page. Any page's dataset of that shape is drawn this way when the page is read,
and anything else stays as its JSON. A page that is only sheets is a data page, so a dashboard can
draw one too.

````markdown
Sales by region for Q3, from the finance team's workbook.

## Data

```json regions
[
{"region":"Tbilisi","sales":1200},
{"region":"Batumi","sales":640}
]
```
````

- **The columns** are every key, in the order they first appear. A row without one has an empty
  cell there. A column of numbers is aligned right and sorted as numbers.
- **Sheets side by side share tabs,** as a workbook's worksheets do: datasets of rows with nothing
  but space between them.
- **The grid is for reading.** Clicking a column's name sorts by it (up, down, then as the page has
  it), the filter keeps the rows with a cell containing what is typed, and 200 rows show at a time.
  None of that is kept. Selecting cells and copying them pastes as a table. **JSON** shows the
  dataset as the page holds it.
- **It changes as any data page does:** an AI tool writes it again, an automation with
  `actions.write({ into, data })`, or a person in the editor, where it is the JSON.
- **On a page that shows a drawing,** each dataset still folds away under its name; opened, a
  dataset of rows is a grid.

`write_sheet` writes one from an AI tool: `sheets`, a name to an array of rows, does what `data`
does for `publish_dashboard` without `html`. A sheet given replaces the one of its name, `null`
takes one out, and one not given stays. Every sheet given must be rows. To add a spreadsheet, the AI
tool reads the file itself and gives each worksheet as a sheet, the first row as the keys, and
values rather than formulas. A page written with `write_sheet` is at most 1 MB with at most 50
sheets, and a sheet has at most 500 columns. `get_document`'s header names each sheet with its
rows and columns.

## Keeping it current

An automation writes a dashboard's datasets with `actions.write` and `data` in place of `content`
([automations.md](automations.md#writing-a-page)):

```js
export function inputs() {
  return {
    stats: source('campaign-db', {
      sql: "select day, campaign, sum(spend) as spend from daily_stats where day > now() - interval '30 days' group by 1, 2 order by 1, 2",
    }),
  }
}

export default function ({ inputs, actions }) {
  if (inputs.stats.error) return actions.log(inputs.stats.error)
  actions.write({ into: 'output:dashboards/campaigns', data: { stats: inputs.stats.rows } })
}
```

Run on a schedule, it keeps the numbers current. It changes the datasets it names and nothing else,
in a page that must be there and in `output`. Data the page already holds makes no version, and the
run says so.

The page says what keeps it current. Under the dashboard, everyone who can read the page sees when
it was last refreshed and by which automation: the later of the last version the automation wrote
and its last run that went through. **The automation's owner** also sees:

- **Refresh now**, on a scheduled automation, which runs it as a tick. The new numbers are drawn
  when its version arrives.
- When its last run failed, that it did and why, with a link to the automation.

Automations are their owner's, so nobody else is offered either. The numbers come through the
owner's connections, so everyone who can read the page sees the same ones.

**Who sees it.** A dashboard holding a connection's data is read only by those who may see that
data ([adr/0038](adr/0038-a-connections-data-is-seen-by-whom-its-owner-shares-it-with.md)), whoever
the page is shared with:

- the connection's owner;
- whoever the owner shares it with, to see its data or to use it;
- every person, for the instance's connections.

So to show a dashboard on the campaign database to the board, its owner shares the page with them,
and whoever owns the database's connection shares that with them to see. Sharing the page warns
when someone would not see it, and says whose connection is missing.
[automations.md](automations.md#whose-data-a-page-holds) says which pages are marked.

**A dashboard for every page a script writes.** A script that writes a page each day, or one for each
campaign, can draw every one of them like a dashboard its owner published, by naming that page as
the write's `drawing`. Each page gets its own copy of the drawing and its own data, so last
Tuesday's page still draws last Tuesday ([automations.md](automations.md#writing-a-page)).

## Serving the drawing

A drawing is HTML and script someone else wrote, shown to people signed in to CoDNA. It is served
from `GET /api/dashboards/<space>/<path>/<slug>.files/<name>.html`, with its page's datasets put
in, to whoever can read its page; to anyone else it is the same 404 as a page that is not there.
`?theme=dark` serves it in dark colours. Its file's own route, `/api/files/…`, downloads it, inert.

It is served under this policy:

```
sandbox allow-scripts;
default-src 'none';
script-src 'unsafe-inline' 'unsafe-eval' https://cdnjs.cloudflare.com/ajax/libs/ https://cdn.jsdelivr.net/npm/ https://unpkg.com/;
style-src 'unsafe-inline' https://fonts.googleapis.com https://cdnjs.cloudflare.com/ajax/libs/ https://cdn.jsdelivr.net/npm/ https://unpkg.com/;
font-src https://fonts.gstatic.com data:;
img-src data: blob:;
connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'
```

with `Referrer-Policy: no-referrer`, and shown in an `<iframe>` with the same sandbox:

- **An origin of its own.** Sandboxed without `allow-same-origin`, it matches no site. It cannot
  read CoDNA's cookies or storage, its requests to CoDNA's API carry no session, and it cannot
  reach into the page around it. It opens no window, downloads nothing and shows no dialog. That
  holds whatever opens its address, because the policy comes with the response.
- **Its links are opened by the page.** A click on a link in a drawing goes to the page around it,
  which opens a web address in a new tab the drawing holds nothing of.
- **Only in its page.** A browser that says it is opening the address as a page of its own
  (`Sec-Fetch-Dest: document`) is refused, and so is a signed-in browser that does not say (Safari
  before 16.4). Otherwise a drawing could be made to look like anything, a sign-in form for one, at
  an address on the instance, with nothing of CoDNA around it.
- **Only the drawing the page shows now.** An older drawing of the page is not served, and a page
  frames only its own drawing: not another page's, and not a figure written into its HTML.
- **Hidden while you type.** A drawing can take the keyboard focus whenever it likes, and no browser
  stops it. While a field of the page has focus, the page's drawings are hidden, their place kept,
  so what is typed cannot reach them.
- **No network but libraries, except WebRTC.** It cannot fetch, show an outside image or submit a
  form. Libraries come from the three CDNs, by their npm and cdnjs paths, and the CDN is not told
  which page asked. WebRTC is outside what any browser policy governs yet, so a drawing can still
  tell a server of its choosing that it was opened, and send what it was handed: its own page's
  data, which whoever wrote it could already read. An ordinary page can do as much with an image
  from a web address.
- **As tall as it draws.** The script CoDNA adds tells the page its height as it changes, and the
  page sizes the frame to it, between 120 and 20,000 pixels. A framed drawing does not scroll.

## Agents

- `publish_dashboard` publishes ([reference](reference/tools.md)). Its
  description is the contract above, for the model.
- `write_sheet` writes a page of sheets: a data page whose rows the web draws as grids.
- `get_document` returns the page with its datasets, and lists its drawing among its files. When
  the page keeps anything, its header says so, and `state: true` returns what it keeps in place of
  the page: each key's value, who changed it and when.
- `publish_dashboard` with `remember` sets keys in what the page keeps, as the person. Given alone,
  nothing of the page is published again.
- `publish_dashboard` with `data` and no `html` makes a data page, and with `sources` names the data
  pages a dashboard draws from.
- `get_file` hands an agent a drawing as its HTML, to change and publish again.
- A script reads it with the page: `codna.get(address).state`. It does not change it.

Claude rebuilding a dashboard it made in claude.ai turns each live query into a dataset, and each
attached file into a dataset of its rows. A claude.ai dashboard's queries run with each reader's own
access; a CoDNA dashboard's data is the page's, the same for everyone who can read it, kept current
by an automation.

## Not yet

- Numbers that depend on who is looking.
- A drawing that asks a model, or that searches and reads pages that are not data pages: proposed
  in [adr/0042](adr/0042-a-dashboard-keeps-what-people-change-in-it.md).
- What a page keeps is not in an export, and has no history.
- Public links: nobody who is not signed in sees a dashboard, as nobody sees a page.
- Uploading a drawing, or drawing one, in the web UI.
