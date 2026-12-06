import { parseAddress } from './address';
import type { GraphData, Space } from './types';

/* The links between pages as a graph (docs/adr/0046): what the server sent,
 * worked into what the views ask of it. Drawing is graph-flat.ts (the links,
 * on a 2D canvas with d3) and graph-tree.ts (the tree, with three.js), each
 * its own chunk; nothing here needs a browser. */

/** A page in the graph, with what is known of it from its links. */
export interface Page {
  id: string;
  address: string;
  title: string;
  space: Space;
  /** The folders it sits in, outermost first; none for a page at the top of
   *  its space. */
  folders: string[];
  /** Links away from the page the graph is around; 0 in a graph of everything. */
  depth: number;
  /** How often AI tools and agent accounts opened it in the last 30 days. */
  reads: number;
  /** The pages it links to, and the pages that link to it, by id. A page
   *  linked both ways is in both. */
  to: string[];
  from: string[];
  /** How many pages it is joined to, either way: what its size is drawn from. */
  links: number;
}

/** A link from one page to another. `moved` when the page it leads to has
 *  moved since it was written (a stale link, in linking.md's words). */
export interface Link {
  source: string;
  target: string;
  moved: boolean;
}

export interface Shaped {
  pages: Page[];
  links: Link[];
  byId: Map<string, Page>;
  /** How many pages there were to draw; more than pages.length when cut. */
  total: number;
}

/** The graph as the view reads it. Links naming a page that was not sent are
 *  dropped: the server sends none, and the renderer would throw on one. */
export function shape(data: GraphData): Shaped {
  const byId = new Map<string, Page>();
  const pages = data.nodes.map((n): Page => {
    const address = parseAddress(n.address);
    const page: Page = {
      id: n.id,
      address: n.address,
      title: n.title,
      space: address?.space ?? 'wiki',
      folders: (address?.path ?? '').split('/').filter(Boolean),
      depth: n.depth,
      reads: n.reads ?? 0,
      to: [],
      from: [],
      links: 0,
    };
    byId.set(n.id, page);
    return page;
  });

  const links: Link[] = [];
  for (const e of data.edges) {
    const source = byId.get(e.source);
    const target = byId.get(e.target);
    if (!source || !target || source === target) continue;
    source.to.push(target.id);
    target.from.push(source.id);
    links.push({ source: source.id, target: target.id, moved: e.state === 'stale_text' });
  }
  for (const p of pages) p.links = new Set([...p.to, ...p.from]).size;

  return { pages, links, byId, total: Math.max(data.total, pages.length) };
}

/* --- What a picture of the graph can be asked ------------------------------ */

/** A picture, drawn: what the page can ask of it afterwards. */
export interface Drawn {
  /** Chooses a page, or none: it and the pages it is joined to stay lit, the
   *  rest step back, and the view goes to it. */
  select(id: string | null): void;
  /** Changes how the flat graph is drawn and laid out. The tree has none. */
  tune?(options: FlatOptions): void;
  /** Reads the colours again, after the theme changed. */
  recolour(): void;
  /** The whole graph in view. */
  fit(): void;
  destroy(): void;
}

export interface DrawOptions {
  /** The page chosen to begin with: the one a graph is around. */
  selected?: string | null;
  /** No gliding and no settling on screen, for someone who asked for less
   *  motion. */
  still: boolean;
  /** A page was clicked, or the background (null). */
  onpick: (id: string | null) => void;
  /** The flat graph: what a page's colour says. Its top folder, for a
   *  picture of the wiki; its space, around a page, where sources and
   *  reports are drawn too. */
  by?: 'folder' | 'space';
  flat?: FlatOptions;
}

/** How the flat graph is drawn and laid out; each is a control on the page. */
export interface FlatOptions {
  /** Pages no page links to or from are drawn. */
  unlinked: boolean;
  /** A page takes its top folder's colour. */
  groups: boolean;
  /** The pages AI tools read most have a glow under them. */
  glow: boolean;
  /** The zoom at which names begin to show. */
  names: number;
  size: number;
  thick: number;
  /** The three forces of the layout: toward the middle, apart, and how long
   *  a link wants to be. */
  centre: number;
  repel: number;
  length: number;
}

export const FLAT_DEFAULTS: FlatOptions = {
  // Spread out to begin with: pages pushed well apart on long links, and
  // nothing drawing them to the middle.
  unlinked: true, groups: true, glow: true, names: 1.35, size: 1, thick: 1, centre: 0, repel: 400, length: 160,
};

/** The colours top folders are told apart by, on the picture's dark ground:
 *  the biggest folders take them in turn, and the rest share a grey. */
const GROUP_COLOURS = ['#7aa2ff', '#ffc670', '#c69bff', '#ff9ec4', '#8fd97a', '#6fd3c5', '#ff8f70', '#e3e08a'];

/** The top folders of a set of pages, the biggest first, each with the
 *  colour its pages are drawn in; `colour` is undefined past the eighth. */
export function groupsOf(pages: Page[]): { name: string; count: number; colour: string | undefined }[] {
  const count = new Map<string, number>();
  for (const p of pages) if (p.folders[0]) count.set(p.folders[0], (count.get(p.folders[0]) ?? 0) + 1);
  return [...count.entries()]
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([name, n], i) => ({ name, count: n, colour: GROUP_COLOURS[i] }));
}

/** The pages joined to one, either way, each once. */
export function neighbours(page: Page): Set<string> {
  return new Set([...page.to, ...page.from]);
}

/** How big a page is drawn: one for a page with no links, growing with them
 *  but ever more slowly, so a page with two hundred links is a landmark and
 *  not the whole view. */
export function weight(links: number): number {
  return 1 + 1.5 * Math.sqrt(Math.max(0, links));
}

/** The pages most joined to others, the most first; by title where equal. */
export function mostLinked(pages: Page[], count: number): Page[] {
  return pages
    .filter((p) => p.links > 0)
    .sort((a, b) => b.links - a.links || a.title.localeCompare(b.title))
    .slice(0, count);
}

/** The pages AI tools read most, the most first; by title where equal. */
export function mostRead(pages: Page[], count: number): Page[] {
  return pages
    .filter((p) => p.reads > 0)
    .sort((a, b) => b.reads - a.reads || a.title.localeCompare(b.title))
    .slice(0, count);
}

/** The pages whose title or address holds every word of `query`, those whose
 *  title starts with it first. Nothing for an empty query. */
export function find(pages: Page[], query: string, count: number): Page[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return [];
  const whole = words.join(' ');
  return pages
    .filter((p) => {
      const text = `${p.title} ${p.address}`.toLowerCase();
      return words.every((w) => text.includes(w));
    })
    .sort((a, b) => {
      const starts = (p: Page) => (p.title.toLowerCase().startsWith(whole) ? 0 : 1);
      return starts(a) - starts(b) || b.links - a.links || a.title.localeCompare(b.title);
    })
    .slice(0, count);
}

/** "1 page", "12 pages": a count with its noun. */
export function counted(n: number, one: string, many: string): string {
  return `${n.toLocaleString('en')} ${n === 1 ? one : many}`;
}

/** The address of the graph's own page: the links, the tree (`view`), or
 *  the pages around one. */
export function graphHref(around?: string, depth?: number, view?: 'tree' | 'links'): string {
  const q = new URLSearchParams();
  if (around) {
    q.set('around', around);
    if (depth && depth !== 2) q.set('depth', String(depth));
  } else if (view === 'tree') {
    q.set('view', 'tree');
  }
  const s = q.toString();
  return s ? `/graph?${s}` : '/graph';
}

/* --- The tree -------------------------------------------------------------
 *
 * The wiki as a tree: its folders are the branches, forking where a folder
 * has folders of its own, and each page is a leaf at the end of a fibre that
 * runs from the ground up the trunk and along its folders. Where things go
 * is worked out here, from the pages' addresses alone, and the same wiki is
 * always the same tree: what looks random is seeded by each page's id. */

export type Vec3 = [number, number, number];

/** A folder as the tree places it. */
export interface TreeFolder {
  /** "engineering/runbooks". */
  path: string;
  /** Its last segment, as the address has it. */
  name: string;
  /** 1 for a folder at the top of the wiki. */
  depth: number;
  /** The pages in it and beneath it. */
  count: number;
  at: Vec3;
  /** Which of the top folders it belongs to, by that folder's place among
   *  them: what its colour is taken from. */
  branch: number;
}

export interface TreeLayout {
  /** Where each page's leaf is. */
  leaves: Map<string, Vec3>;
  /** The points each page's fibre passes through, ground first, leaf last. */
  fibres: Map<string, Vec3[]>;
  /** Which top folder each page hangs from; -1 for a page in none. */
  branchOf: Map<string, number>;
  folders: TreeFolder[];
  /** How many top folders there are. */
  branches: number;
  /** About how far the crown reaches from the middle; the ground is this far
   *  below it. Everything else is in proportion. */
  radius: number;
  ground: number;
}

interface FolderNode {
  name: string;
  path: string;
  depth: number;
  children: Map<string, FolderNode>;
  pages: Page[];
  count: number;
  at: Vec3;
  dir: Vec3;
  branch: number;
}

/** A stream of numbers in [0, 1) that is the same for the same text. */
function seeded(text: string): () => number {
  let h = 2166136261;
  for (let i = 0; i < text.length; i++) h = Math.imul(h ^ text.charCodeAt(i), 16777619);
  return () => {
    h = (h + 0x6d2b79f5) | 0;
    let t = Math.imul(h ^ (h >>> 15), 1 | h);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

const add = (a: Vec3, b: Vec3, k = 1): Vec3 => [a[0] + b[0] * k, a[1] + b[1] * k, a[2] + b[2] * k];
const unit = (a: Vec3): Vec3 => {
  const n = Math.hypot(a[0], a[1], a[2]) || 1;
  return [a[0] / n, a[1] / n, a[2] / n];
};
const cross = (a: Vec3, b: Vec3): Vec3 => [a[1] * b[2] - a[2] * b[1], a[2] * b[0] - a[0] * b[2], a[0] * b[1] - a[1] * b[0]];

/** Where every page and folder of `pages` goes in the tree. */
export function layoutTree(pages: Page[]): TreeLayout {
  const total = Math.max(1, pages.length);
  const radius = 40 + 5 * Math.sqrt(total);
  const ground = -radius;
  const trunk = 1.2 + 0.45 * Math.sqrt(total);

  const folder = (name: string, path: string, depth: number): FolderNode => ({
    name, path, depth, children: new Map(), pages: [], count: 0, at: [0, 0, 0], dir: [0, 1, 0], branch: -1,
  });
  const root = folder('', '', 0);
  for (const p of pages) {
    let node = root;
    node.count++;
    p.folders.forEach((name, i) => {
      let next = node.children.get(name);
      if (!next) {
        next = folder(name, p.folders.slice(0, i + 1).join('/'), i + 1);
        node.children.set(name, next);
      }
      next.count++;
      node = next;
    });
    node.pages.push(p);
  }

  const folders: TreeFolder[] = [];
  const leaves = new Map<string, Vec3>();
  const fibres = new Map<string, Vec3[]>();
  const branchOf = new Map<string, number>();
  let branches = 0;

  // Branches: a folder's folders fan out from it, the bigger ones reaching
  // further, each at an angle of its own that its share of the pages decides.
  function place(node: FolderNode, reach: number, chain: FolderNode[]) {
    const kids = [...node.children.values()].sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));
    const weights = kids.map((k) => Math.sqrt(k.count));
    const sum = weights.reduce((a, b) => a + b, 0) || 1;
    const biggest = kids[0]?.count ?? 1;
    let acc = 0;
    kids.forEach((kid, i) => {
      const turn = ((acc + weights[i] / 2) / sum) * Math.PI * 2;
      acc += weights[i];
      let dir: Vec3;
      if (node === root) {
        // From the top of the trunk: outwards all round, and the more of
        // the wiki a folder holds the nearer it grows to straight up, so a
        // tree with one great branch still stands.
        const share = weights[i] / sum;
        const tilt = kids.length === 1 ? 0.2 : 0.95 * (1 - 0.8 * Math.pow(share, 1.2));
        dir = [Math.sin(tilt) * Math.cos(turn + 0.4), Math.cos(tilt), Math.sin(tilt) * Math.sin(turn + 0.4)];
        kid.branch = branches++;
      } else {
        const u = unit(cross(node.dir, Math.abs(node.dir[1]) > 0.9 ? [1, 0, 0] : [0, 1, 0]));
        const v = cross(node.dir, u);
        const cone = kids.length === 1 ? 0.18 : 0.62;
        const a = turn + node.depth * 2.4;
        dir = unit([
          node.dir[0] * Math.cos(cone) + (u[0] * Math.cos(a) + v[0] * Math.sin(a)) * Math.sin(cone),
          node.dir[1] * Math.cos(cone) + (u[1] * Math.cos(a) + v[1] * Math.sin(a)) * Math.sin(cone) + 0.22,
          node.dir[2] * Math.cos(cone) + (u[2] * Math.cos(a) + v[2] * Math.sin(a)) * Math.sin(cone),
        ]);
        kid.branch = node.branch;
      }
      kid.dir = dir;
      kid.at = add(node.at, dir, reach * (0.55 + 0.45 * Math.sqrt(kid.count / biggest)));
      folders.push({ path: kid.path, name: kid.name, depth: kid.depth, count: kid.count, at: kid.at, branch: kid.branch });
      place(kid, reach * 0.6, [...chain, kid]);
    });

    // Leaves: a folder's own pages, in a ball just past where it forks.
    const n = node.pages.length;
    if (n === 0) return;
    const spread = Math.min(radius * 0.4, radius * (0.05 + 0.03 * Math.sqrt(n)));
    const centre = add(node.at, node.dir, spread * 0.8);
    const own = [...node.pages].sort((a, b) => a.id.localeCompare(b.id));
    own.forEach((p, i) => {
      const r = seeded(p.id);
      const y = 1 - (2 * (i + 0.5)) / n;
      const ring = Math.sqrt(1 - y * y);
      const a = i * 2.39996 + r() * 0.6;
      const out = spread * (0.35 + 0.65 * Math.sqrt((i + 0.5) / n));
      const leaf: Vec3 = [centre[0] + Math.cos(a) * ring * out, Math.max(ground + radius * 0.25, centre[1] + y * out * 0.85), centre[2] + Math.sin(a) * ring * out];
      leaves.set(p.id, leaf);
      const top = chain[0];
      branchOf.set(p.id, top ? top.branch : -1);

      // Its fibre: in along the ground as a root, up the trunk among the
      // others, then through each folder it is in, to the leaf.
      const jitter = (k: number): Vec3 => [(r() - 0.5) * 2 * k, (r() - 0.5) * 2 * k, (r() - 0.5) * 2 * k];
      // Its root spreads on the side its top folder grows to, across as
      // much of the circle as that folder has of the wiki: one great folder
      // roots all the way round, and the tree does not lean on one foot.
      const heading = top ? Math.atan2(top.dir[2], top.dir[0]) : r() * Math.PI * 2;
      const wedge = top ? Math.max(1.1, (top.count / total) * Math.PI * 2) : 0;
      const ra = heading + (r() - 0.5) * wedge;
      const far = radius * (0.45 + r() * 0.75);
      const lean: Vec3 = top ? [top.dir[0] * trunk * 0.8, 0, top.dir[2] * trunk * 0.8] : [0, 0, 0];
      const points: Vec3[] = [
        [Math.cos(ra) * far, ground, Math.sin(ra) * far],
        [Math.cos(ra) * trunk * 3.2, ground + radius * 0.02, Math.sin(ra) * trunk * 3.2],
        add([0, ground + radius * 0.28, 0], jitter(trunk)),
        add([0, ground + radius * 0.6, 0], jitter(trunk * 0.7)),
        add(add([0, ground + radius * 0.9, 0], lean), jitter(trunk * 0.8)),
      ];
      for (const f of chain) points.push(add(f.at, jitter(0.6 + trunk * 0.9 * Math.sqrt(f.count / total))));
      points.push(leaf);
      fibres.set(p.id, points);
    });
  }
  place(root, radius * 0.62, []);

  return { leaves, fibres, branchOf, folders, branches, radius, ground };
}
