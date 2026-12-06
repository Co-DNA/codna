import { drag } from 'd3-drag';
import { forceLink, forceManyBody, forceSimulation, forceX, forceY, type SimulationLinkDatum, type SimulationNodeDatum } from 'd3-force';
import { select } from 'd3-selection';
import 'd3-transition';
import { zoom, zoomIdentity, type ZoomTransform } from 'd3-zoom';
import { FLAT_DEFAULTS, groupsOf, weight, type Drawn, type DrawOptions, type FlatOptions, type Page, type Shaped } from './graph';

/* The links between pages as a flat graph, the way a notes app draws one
 * (docs/adr/0046): dots and lines on a dark ground, moved through like a
 * map. Scrolling zooms into where the pointer is, dragging the ground slides
 * it, and a page under the pointer lights the pages it is joined to while
 * the rest step back. d3 lays it out and takes the gestures; the drawing is
 * a 2D canvas. Its own chunk, fetched by the graph page.
 *
 * Names are drawn with fillText, so a title is never markup. */

/** The picture's own colours: it is light on darkness in either theme. */
const PLAIN = '#b3b9cf';
const LINE = '#3a4160';
const MOVED = '#d9a441';
const LIT = '#a78bfa';
const NAME = '#c9cee0';
const SPACE: Record<string, string> = { wiki: '#7aa2ff', raw: '#ffa56b', output: '#c69bff' };

/** A name on the picture is a few words: a long title is cut, and the page
 *  under the pointer is given room for more of its own. */
const NAME_LENGTH = 26;
const LIT_NAME_LENGTH = 56;
const cut = (title: string, to: number) => {
  const letters = [...title];
  return letters.length > to ? `${letters.slice(0, to - 1).join('').trimEnd()}…` : title;
};

type Node = SimulationNodeDatum & {
  page: Page;
  near: Set<string>;
  shade: number;
  tint: string;
  /** Not part of the main body of linked pages: on its own, or in a small
   *  group apart. */
  loose: boolean;
  /** Its name as drawn, and as drawn when it is the lit page, each with its
   *  width at the size names are set in. */
  name: string;
  wide: number;
  full: string;
  fullWide: number;
};
type Edge = SimulationLinkDatum<Node> & { source: Node; target: Node; moved: boolean };

export function drawFlat(el: HTMLElement, graph: Shaped, options: DrawOptions): Drawn {
  const opt: FlatOptions = { ...FLAT_DEFAULTS, ...options.flat };
  const still = options.still;
  const folderTint = new Map(groupsOf(graph.pages).map((g) => [g.name, g.colour]));
  const tintOf = (p: Page) =>
    options.by === 'space' ? (SPACE[p.space] ?? PLAIN) : opt.groups ? (folderTint.get(p.folders[0] ?? '') ?? PLAIN) : PLAIN;

  const nodes: Node[] = graph.pages.map((page) => ({
    page,
    near: new Set([...page.to, ...page.from]),
    shade: 1,
    tint: tintOf(page),
    loose: page.links === 0,
    name: cut(page.title, NAME_LENGTH),
    wide: 0,
    full: cut(page.title, LIT_NAME_LENGTH),
    fullWide: 0,
  }));
  const byId = new Map(nodes.map((n) => [n.page.id, n]));
  const edges: Edge[] = graph.links.map((l) => ({ source: byId.get(l.source)!, target: byId.get(l.target)!, moved: l.moved }));
  const mostRead = Math.max(1, ...graph.pages.map((p) => p.reads));

  // The pages that hang together by their links, group by group. Where one
  // group is a real body of pages, every page outside it is loose.
  const groupOf = new Map<Node, number>();
  const groupSize: number[] = [];
  for (const start of nodes) {
    if (groupOf.has(start)) continue;
    const id = groupSize.length;
    const queue = [start];
    groupOf.set(start, id);
    let count = 0;
    while (queue.length > 0) {
      const n = queue.pop()!;
      count++;
      for (const other of n.near) {
        const m = byId.get(other);
        if (m && !groupOf.has(m)) {
          groupOf.set(m, id);
          queue.push(m);
        }
      }
    }
    groupSize.push(count);
  }
  const biggest = groupSize.indexOf(Math.max(0, ...groupSize));
  if (biggest >= 0 && groupSize[biggest] >= 8) for (const n of nodes) n.loose = groupOf.get(n) !== biggest;
  const anyHeld = nodes.some((n) => !n.loose);

  const canvas = document.createElement('canvas');
  canvas.style.cssText = 'display:block;width:100%;height:100%;cursor:grab';
  canvas.setAttribute('role', 'img');
  canvas.setAttribute('aria-label', `A graph of ${nodes.length} pages and the links between them`);
  el.append(canvas);
  const ctx = canvas.getContext('2d');
  if (!ctx) throw new Error('no 2D canvas');
  // How wide each name is, measured once: what keeps one name off another.
  const family = getComputedStyle(el).fontFamily || 'sans-serif';
  ctx.font = `500 12px ${family}`;
  for (const n of nodes) {
    n.wide = ctx.measureText(n.name).width;
    n.fullWide = n.full === n.name ? n.wide : ctx.measureText(n.full).width;
  }

  let w = 0;
  let h = 0;
  let dpr = 1;
  let t: ZoomTransform = zoomIdentity;
  let hovered: Node | null = null;
  let chosen: Node | null = options.selected ? (byId.get(options.selected) ?? null) : null;
  let dirty = true;

  /* --- Layout ------------------------------------------------------------- */
  // A loose page has nothing to hold it to the rest, so pushed as hard as
  // they are it would be flung out of sight, and a graph framed with it would
  // be a speck. It pushes a little and is always drawn in a little, which
  // keeps the loose pages as dust close around the body of linked ones.
  const push = (n: Node) => -opt.repel * (n.loose ? 0.1 : 1);
  const pull = (n: Node) => (n.loose ? Math.max(opt.centre, 0.05) : opt.centre);
  const sim = forceSimulation(nodes)
    .force('link', forceLink<Node, Edge>(edges).distance(opt.length).strength(0.55))
    .force('charge', forceManyBody<Node>().strength(push).distanceMax(700))
    .force('x', forceX<Node>().strength(pull))
    .force('y', forceY<Node>().strength(pull))
    .stop();
  // Laid out before it is shown, so the first thing seen is the graph near
  // rest and not a knot coming apart; a large one finishes on screen.
  const ahead = nodes.length > 1200 ? 90 : nodes.length > 500 ? 160 : 300;
  for (let i = 0; i < ahead; i++) sim.tick();
  sim.on('tick', () => (dirty = true));
  // A layout that goes on spreading after it is shown is framed again once
  // it rests, unless the reader has moved the picture themselves by then.
  let moved = false;
  sim.on('end', () => {
    if (!moved) fit(400);
  });
  if (!still) sim.alpha(nodes.length > 500 ? 0.3 : 0.05).restart();
  const reheat = () => {
    if (still) for (let i = 0; i < 120; i++) sim.tick();
    else sim.alpha(0.5).restart();
    dirty = true;
  };

  const shown = (n: Node) => opt.unlinked || n.page.links > 0 || n === chosen;
  // A page grows as you zoom in, but more slowly than the picture does, so
  // close up there is room for the names.
  // The best linked page is a landmark, not a moon: its size stops growing.
  const radius = (n: Node) => (Math.min(15, 1.5 + weight(n.page.links) * 0.85) * opt.size) / Math.pow(Math.max(1, t.k), 0.45);

  /* --- A frame ------------------------------------------------------------- */
  let frame = 0;
  function draw() {
    frame = requestAnimationFrame(draw);
    // What is lit: the page under the pointer, else the chosen one, with
    // the pages it is joined to. The rest fade over a few frames.
    const focus = hovered ?? chosen;
    let fading = false;
    for (const n of nodes) {
      const want = !focus || n === focus || focus.near.has(n.page.id) ? 1 : 0.1;
      if (Math.abs(want - n.shade) > 0.01) {
        n.shade = still ? want : n.shade + (want - n.shade) * 0.18;
        fading = true;
      } else n.shade = want;
    }
    if (!dirty && !fading) return;
    dirty = false;

    ctx!.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx!.clearRect(0, 0, w, h);
    ctx!.translate(t.x, t.y);
    ctx!.scale(t.k, t.k);
    // What of the layout is on screen, with a margin: the rest is not drawn.
    const pad = 60 / t.k;
    const x0 = t.invertX(0) - pad;
    const x1 = t.invertX(w) + pad;
    const y0 = t.invertY(0) - pad;
    const y1 = t.invertY(h) + pad;
    const inView = (n: Node) => n.x! > x0 && n.x! < x1 && n.y! > y0 && n.y! < y1;

    // Links: thin and quiet; the lit page's in the accent.
    const thin = opt.thick / Math.max(0.6, Math.sqrt(t.k));
    for (const l of edges) {
      const a = l.source;
      const b = l.target;
      if (!shown(a) || !shown(b) || (!inView(a) && !inView(b))) continue;
      const lit = focus !== null && (a === focus || b === focus);
      ctx!.globalAlpha = lit ? 0.9 : Math.min(a.shade, b.shade) * (l.moved ? 0.8 : 0.55);
      ctx!.strokeStyle = lit ? LIT : l.moved ? MOVED : LINE;
      ctx!.lineWidth = lit ? thin * 1.6 : thin;
      ctx!.beginPath();
      ctx!.moveTo(a.x!, a.y!);
      ctx!.lineTo(b.x!, b.y!);
      ctx!.stroke();
    }

    // A soft glow under the pages AI tools read most.
    if (opt.glow) {
      for (const n of nodes) {
        if (n.page.reads < mostRead * 0.12 || !shown(n) || !inView(n)) continue;
        const heat = Math.sqrt(n.page.reads / mostRead);
        const r = radius(n);
        const reach = r * (2.2 + heat * 3.2);
        const g = ctx!.createRadialGradient(n.x!, n.y!, r * 0.6, n.x!, n.y!, reach);
        g.addColorStop(0, n.tint);
        g.addColorStop(1, 'rgba(0,0,0,0)');
        ctx!.globalAlpha = n.shade * (0.1 + heat * 0.28);
        ctx!.fillStyle = g;
        ctx!.beginPath();
        ctx!.arc(n.x!, n.y!, reach, 0, Math.PI * 2);
        ctx!.fill();
      }
    }

    for (const n of nodes) {
      if (!shown(n) || !inView(n)) continue;
      const r = radius(n);
      ctx!.globalAlpha = n.shade;
      ctx!.fillStyle = n === focus ? LIT : n.tint;
      ctx!.beginPath();
      ctx!.arc(n.x!, n.y!, r, 0, Math.PI * 2);
      ctx!.fill();
      if (n === chosen) {
        ctx!.lineWidth = 1.5 / t.k;
        ctx!.strokeStyle = '#ffffff';
        ctx!.beginPath();
        ctx!.arc(n.x!, n.y!, r + 2.5 / t.k, 0, Math.PI * 2);
        ctx!.stroke();
      }
    }

    // Names fade in as you zoom, the better linked pages first; a lit page
    // and the pages it is joined to are named at any zoom.
    ctx!.textAlign = 'center';
    ctx!.textBaseline = 'top';
    ctx!.font = `500 ${12 / t.k}px ${family}`;
    const named: { n: Node; a: number; rank: number }[] = [];
    for (const n of nodes) {
      if (!shown(n) || !inView(n)) continue;
      const lit = focus !== null && (n === focus || focus.near.has(n.page.id));
      const byZoom = Math.max(0, Math.min(1, (t.k * (1 + Math.sqrt(n.page.links) * 0.16) - opt.names) / 0.35));
      // A page that has stepped back is not named: its name would be noise.
      const a = lit ? 1 : byZoom * Math.max(0, (n.shade - 0.1) / 0.9);
      if (a < 0.03) continue;
      named.push({ n, a, rank: (n === focus ? 2e6 : lit ? 1e6 : 0) + n.page.links });
    }
    // No name is written over another: the lit page's is written first, then
    // its neighbours', then the rest, the better linked before the less, and
    // a name with no room left is left out until there is.
    named.sort((p, q) => q.rank - p.rank || (p.n.page.id < q.n.page.id ? -1 : 1));
    const taken: number[] = [];
    const high = 15 / t.k;
    const gap = 4 / t.k;
    for (const { n, a } of named) {
      const own = n === focus;
      const half = (own ? n.fullWide : n.wide) / t.k / 2 + gap;
      const top = n.y! + radius(n) + 3 / t.k;
      const left = n.x! - half;
      const right = n.x! + half;
      let free = true;
      for (let i = 0; i < taken.length; i += 4) {
        if (left < taken[i + 2] && right > taken[i] && top < taken[i + 3] && top + high > taken[i + 1]) {
          free = false;
          break;
        }
      }
      if (!free) continue;
      taken.push(left, top, right, top + high);
      ctx!.globalAlpha = a;
      ctx!.fillStyle = own ? '#ffffff' : NAME;
      ctx!.fillText(own ? n.full : n.name, n.x!, top);
    }
    ctx!.globalAlpha = 1;
  }

  /* --- Moving through it --------------------------------------------------- */
  function at(event: MouseEvent): Node | null {
    const box = canvas.getBoundingClientRect();
    const x = t.invertX(event.clientX - box.left);
    const y = t.invertY(event.clientY - box.top);
    let best: Node | null = null;
    let bestD = Infinity;
    for (const n of nodes) {
      if (!shown(n)) continue;
      const d = Math.hypot(n.x! - x, n.y! - y);
      if (d < radius(n) + 6 / t.k && d < bestD) {
        bestD = d;
        best = n;
      }
    }
    return best;
  }
  const surface = select(canvas);
  const zooming = zoom<HTMLCanvasElement, unknown>()
    .scaleExtent([0.05, 8])
    .on('zoom', (e) => {
      t = e.transform;
      if (e.sourceEvent) moved = true;
      dirty = true;
    });
  const dragging = drag<HTMLCanvasElement, unknown>()
    .container(canvas)
    // A page under the pointer is what is dragged; with none, the gesture
    // is the ground's, and slides the picture.
    .subject((e) => at(e.sourceEvent as MouseEvent) ?? undefined)
    .on('start', (e) => {
      moved = true;
      canvas.style.cursor = 'grabbing';
      if (!e.active && !still) sim.alphaTarget(0.25).restart();
    })
    .on('drag', (e) => {
      const n = e.subject as Node;
      const box = canvas.getBoundingClientRect();
      const src = e.sourceEvent as MouseEvent | TouchEvent;
      const point = 'touches' in src ? (src.touches[0] ?? src.changedTouches[0]) : src;
      n.fx = t.invertX(point.clientX - box.left);
      n.fy = t.invertY(point.clientY - box.top);
      if (still) {
        n.x = n.fx;
        n.y = n.fy;
      }
      dirty = true;
    })
    .on('end', (e) => {
      const n = e.subject as Node;
      canvas.style.cursor = hovered ? 'pointer' : 'grab';
      if (!e.active) sim.alphaTarget(0);
      n.fx = null;
      n.fy = null;
    });
  surface.call(dragging).call(zooming).on('dblclick.zoom', null);

  const onmove = (e: PointerEvent) => {
    const n = at(e);
    if (n === hovered) return;
    hovered = n;
    canvas.style.cursor = n ? 'pointer' : 'grab';
    dirty = true;
  };
  const onleave = () => {
    if (!hovered) return;
    hovered = null;
    dirty = true;
  };
  // d3 swallows the click that ends a drag or a slide, so this is a click.
  const onclick = (e: MouseEvent) => options.onpick(at(e)?.page.id ?? null);
  canvas.addEventListener('pointermove', onmove);
  canvas.addEventListener('pointerleave', onleave);
  canvas.addEventListener('click', onclick);

  const move = (to: ZoomTransform, ms: number) => {
    if (still || ms === 0) surface.call(zooming.transform, to);
    else surface.transition().duration(ms).call(zooming.transform, to);
  };
  function fit(ms = 500) {
    let x0 = Infinity;
    let x1 = -Infinity;
    let y0 = Infinity;
    let y1 = -Infinity;
    // What is framed is the body of linked pages, where there is one: the
    // loose pages lie around it, and a wiki with many would frame mostly dust.
    for (const n of nodes) {
      if (!shown(n) || (anyHeld && n.loose && n !== chosen)) continue;
      x0 = Math.min(x0, n.x!);
      x1 = Math.max(x1, n.x!);
      y0 = Math.min(y0, n.y!);
      y1 = Math.max(y1, n.y!);
    }
    if (!Number.isFinite(x0) || !w || !h) return;
    const k = Math.min(2, 0.9 * Math.min(w / (x1 - x0 + 60), h / (y1 - y0 + 60)));
    move(zoomIdentity.translate(w / 2 - (k * (x0 + x1)) / 2, h / 2 - (k * (y0 + y1)) / 2).scale(k), ms);
  }
  function centreOn(n: Node) {
    const k = Math.max(t.k, 1.6);
    move(zoomIdentity.translate(w / 2 - k * n.x!, h / 2 - k * n.y!).scale(k), 450);
  }

  /* --- Size ---------------------------------------------------------------- */
  let first = true;
  function size() {
    w = el.clientWidth;
    h = el.clientHeight;
    if (!w || !h) return;
    dpr = Math.min(window.devicePixelRatio || 1, 2);
    canvas.width = Math.round(w * dpr);
    canvas.height = Math.round(h * dpr);
    dirty = true;
    if (first) {
      first = false;
      fit(0);
    }
  }
  const resized = new ResizeObserver(size);
  resized.observe(el);
  size();
  draw();

  return {
    select(id) {
      chosen = id ? (byId.get(id) ?? null) : null;
      dirty = true;
      if (chosen) centreOn(chosen);
    },
    tune(next) {
      const forces = next.centre !== opt.centre || next.repel !== opt.repel || next.length !== opt.length;
      const regroup = next.groups !== opt.groups;
      Object.assign(opt, next);
      if (regroup) for (const n of nodes) n.tint = tintOf(n.page);
      if (forces) {
        (sim.force('link') as ReturnType<typeof forceLink<Node, Edge>>).distance(opt.length);
        (sim.force('charge') as ReturnType<typeof forceManyBody<Node>>).strength(push);
        (sim.force('x') as ReturnType<typeof forceX<Node>>).strength(pull);
        (sim.force('y') as ReturnType<typeof forceY<Node>>).strength(pull);
        reheat();
      }
      dirty = true;
    },
    // Drawn in its own colours, the same in a light theme and a dark.
    recolour() {},
    fit() {
      fit();
    },
    destroy() {
      cancelAnimationFrame(frame);
      sim.stop();
      resized.disconnect();
      surface.interrupt();
      surface.on('.zoom', null).on('.drag', null);
      canvas.removeEventListener('pointermove', onmove);
      canvas.removeEventListener('pointerleave', onleave);
      canvas.removeEventListener('click', onclick);
      el.replaceChildren();
    },
  };
}
