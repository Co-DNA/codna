# 0046 · The links between pages are drawn as a graph, of the pages a person can read

**Status:** Accepted · 2026-11-14, the day it was proposed; built, and the same day given its tree
(below). It draws what
[0006](0006-inline-markdown-links.md) (links are inline markdown, stored as edges) already keeps,
and adds no way to make or change a link.

## Context

Every link between pages is an edge in `document_links`, kept current on each save
([linking.md](../linking.md)). The edges already do work: backlinks, share suggestions, related
pages, and the question an author is asked when a page they link to moves. All of that is seen one
page at a time. Nobody can see the shape of the whole: which pages everything leads to, which groups
of pages only refer to each other, which pages nothing links to.

On 2026-11-14 the request was a three-dimensional view of the linked pages.

## Decision

**CoDNA draws the pages a person can read, and the links between them, as a graph in three
dimensions.** It is a way of looking. Finding a page stays with search, the folder tree and the
command palette.

### What is in the graph

- **A node is a page the person can read**, by the rule the page lists use: what they made, and what
  is shared with them or a group of theirs, less any page holding a connection's data they may not
  see ([0038](0038-a-connections-data-is-seen-by-whom-its-owner-shares-it-with.md)). Deleted pages
  are left out.
- **An edge is a link whose two ends are both such pages.** A link to or from a page the person
  cannot read is not drawn, and is not counted anywhere. Writing a link to an address creates an edge
  whether or not its author can read the target, so an edge with a hidden end would say that the page
  exists.
- **Several links between the same two pages are one edge**, one each way. Where they disagree on
  state, the one that needs a person wins, as it does in a page's backlinks.
- **A link is drawn only where it leads to a page.** One to a page that does not exist yet has no
  second end, and one to a deleted page leads nowhere a reader can go. A link whose page has moved
  is drawn, and marked.
- **A page viewed as an agent's is the agent's graph**, as its page lists are.

### Two views, one request

`GET /api/graph` answers both.

- **Everything.** The most linked pages first, up to 2,000, and the links between those. The answer
  says how many pages there are in all, so the view can say it is showing part of them.
- **Around one page.** `around` names a page and `depth` how many links away to go, one to three,
  two unless asked. A walk goes only through pages the person can read: two pages joined only by a
  hidden one are not neighbours.

The cap is on what is sent and laid out, not on what a person may see. Past it, the view around a
page is the way to look at the rest.

### The wiki is also drawn as a tree

The first picture was a web of links for every space, in the app's own colours. Shown it, the
request the same day was for something less plain, of the wiki alone, that also shows which pages are
read most. So the graph page got a tree, and for a few hours opened on it. Once the web was redrawn
flat (below), that was asked for as what the page opens on, and the tree is one switch away
(`?view=tree`).

- **The pictures of the whole are of the wiki.** `space=wiki` on the request leaves out Raw and
  Output and every link to them. The pages around one page are still drawn from every space: what a
  page stands on is the point of that view.
- **A folder is a branch and a page is a leaf.** Each page has a strand of its own, which runs up the
  trunk with all the others, leaves it where its top folder does, forks again at each folder beneath,
  and ends in the page's leaf. The shape of the tree is the shape of the wiki, worked out from the
  pages' addresses alone, and the same wiki is always the same tree.
- **A leaf burns brighter the more AI tools read its page.** The request carries, for each page, how
  often AI tools and agent accounts opened it in the last 30 days: the number the page's own Reads
  tab already shows anyone who can read it ([0033](0033-reads-and-edits-name-the-ai-tool.md)),
  added up, with nobody's name. CoDNA does not count people opening a page, so this is not "most
  viewed", and the page says "read by AI tools".
- **Links are arcs from leaf to leaf.** Those that cross from one top folder to another are always
  there, faintly, up to a few hundred; a chosen page shows every link it has.
- **Only folders are named on the tree.** A page's name shows when the pointer is on its leaf or it
  is chosen. Names that stayed on the picture were asked off it.
- **The picture is light on darkness, in a light theme too.** The stage is dark whatever the app's
  theme, for both pictures; the page around it keeps the theme.
- **"Links" is the web of the same pages**, drawn as below.

### How the web is drawn

The web was first drawn in three dimensions, with `3d-force-graph`. Used, it was hard to move
through: scrolling zoomed toward the middle of the picture and not where the pointer was, and the
camera ended up inside clusters. Three ways of zooming a 3D view were tried as prototypes the same
day, and then a flat one modelled on the graph of a notes app, which is what was asked for. So the
web is flat, and the tree is the page's one picture in three dimensions.

- **Dots and lines on the dark stage, moved through like a map.** Scrolling zooms into the point
  under the pointer, dragging the ground slides it, and dragging a page pulls it and lets the layout
  spring back.
- **A page under the pointer lights what it is joined to.** It, its links and the pages at their
  other ends stay bright; everything else steps back. A chosen page stays lit the same way.
- **Names fade in as you zoom**, the better linked pages first, so the whole graph is not a wall of
  text. A lit page and its neighbours are named at any zoom. A name is cut to a few words, and none
  is written over another: the lit page's goes first, then its neighbours', then the better linked,
  and a name with no room is left out until there is.
- **Size says how many pages a page is joined to, colour which top folder it is in**, for the eight
  biggest folders; around a page, where sources and reports are drawn too, colour says which space.
  A link whose page has moved is drawn in the warning colour.
- **A glow under the pages AI tools read most**, from the same count the tree's brightness uses.
- **Settings on the picture**: pages with no links, colour by folder, the glow, the zoom names show
  from, the size of pages and thickness of links, and the three forces of the layout. They last as
  long as the page is open. The layout opens spread out, pages pushed well apart on long links with
  nothing pulling them to the middle, which is how it was set by hand the day it shipped. A page
  outside the main body of linked pages, with no links or in a small group apart, would be flung
  out of sight by that, so it pushes less and is always drawn in a little; the first view frames
  the main body, and the loose pages lie around it.
- **With d3** (`d3-force` for the layout, `d3-zoom` and `d3-drag` for the gestures) on a 2D canvas,
  at the versions mermaid already brings, in a chunk only the graph page fetches. Names are drawn
  with the canvas's own text call, so a title is never markup.
- **On its own page, `/graph`**, reached from the sidebar. A page's menu has "Graph around this
  page", which opens the flat graph of the pages within a few links of it.
- **Choosing a page shows it over the picture's corner**: its title, where it is, how often AI
  tools read it, a link that opens it, and the pages it links to and from as a list, each of which
  chooses that page in turn. Until a page is chosen there is only a box that finds one by name,
  which, focused and empty, offers the most linked pages; the picture has the page's whole width.
  (A column beside the picture came first, and mostly stood empty.) The box and the list are what a
  keyboard and a screen reader use; the canvas is not reachable by either.
- **For someone who asked for less motion**, the layout is worked out before it is shown, and the
  view moves without gliding.

## Consequences

- One read route and four queries; no migration, no new table, nothing new stored.
- The tree brings three.js, about 140 kB gzipped, that only the graph page fetches; the web brings
  no library the app did not already ship, since mermaid has d3.
- A wiki with few folders is a bush: one branch with a ball of leaves. The tree is as good as the
  folders people made.
- A graph cut at 2,000 pages keeps the most linked, so on a very large wiki the tree loses the pages
  nothing links to first.
- The whole graph is one request with a self-join over the readable pages. On an instance with tens
  of thousands of pages it will want its own index or a cached answer; none is built until an
  instance needs it.
- The graph a person sees is theirs. Two people looking at the same instance see different graphs,
  and a hub of private pages is invisible to everyone else.

## What this does not decide

- **A tool for AI agents.** `backlinks` and `related_documents` already let an agent walk the links;
  nothing here gives it the whole graph at once.
- **Other edges.** Suggested links, pages cited together and tags are not drawn.
- **Counting people's views.** Brightness is AI reads because that is what is counted. Counting who
  opens a page in the browser is a decision about people's privacy, and is not made here.
- **Saving a layout, or filtering by folder or tag.**

## Alternatives rejected

- **Space, a city, mountains.** Sketched beside the tree: folders as constellations, pages as
  buildings whose height is their reads, a terrain with the most read as peaks. Space is the web
  with a pull toward each folder and may yet replace it; a city and mountains put links last.
- **A double helix**, one strand for what people wrote and one for what AI wrote. Most pages are
  written by AI, so the two strands would say little.
- **The web in three dimensions.** Built first, and replaced: see "How the web is drawn".
- **Our own renderer on a 2D canvas.** No dependency, but picking, camera control and performance
  past a thousand nodes would each be ours to write and keep.
- **Showing a hidden page as an unnamed dot.** It would keep the shape honest, and tell everyone how
  many pages they cannot see and what they are linked to.
- **Working the graph out in the browser from the page lists and each page's backlinks.** Hundreds of
  requests for what one query answers.
