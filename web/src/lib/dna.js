// @ts-nocheck -- the engine as the design system builds it (codna-design-system dna/final/dna.js), unchanged below this line; it is plain JS, not written to this project's strict types.
/* The CoDNA helix: the one DNA moment in the app, and the codna.me hero.
 * One ES module, no dependencies, Apache-2.0.
 *
 *   import { start, signin } from './dna.js';      // or hero
 *   const dna = start(canvas, { scene: signin });
 *   dna.pause(); dna.resume(); dna.replay(); dna.stop();
 *
 * Scenes are passed as functions, not names, so a bundler keeps only the
 * one a placement uses: the sign-in ships without the hero, and the other
 * way round.
 *
 * Scenes
 *   signin  "Condense and meet", for the core and console sign-in. Every
 *           bead of both strands is a particle: a loose, linked cloud that
 *           spirals into a helix as large as its pane (level in a band, on
 *           a diagonal in a tall pane), then a person's read and an AI's
 *           meet at the middle rung, which lights. 4.7 s, so it needs no
 *           pause control (WCAG 2.2.2); once ended it turns only as the
 *           pointer moves. Described in full above the function.
 *   gather  "Gather and read", the sign-in until November 2026, and the
 *           scene still() draws the stills from. Loose dust
 *           drifts in and each dot glides onto its own strand end; a pair
 *           forms where its two dots land, the link between them firming
 *           into its rung, so the particles build the helix from the left.
 *           A few specks never land and come to rest around it. Then a
 *           person's read runs along the people strand, slowing to a stop
 *           at the middle rung, with a reading window that parts the
 *           strands around it and brightens each pair it passes, and lights
 *           that rung; then an AI's read does the same along the AI strand
 *           and lights it in the strand colour. The turning eases to rest
 *           with that rung lit. It is drawn level: no tilt and no
 *           perspective in the positions (depth still sets each dot's size
 *           and colour), so both strands end on the same pair and every rung
 *           stands on the axis normal. 4.6 s, so it needs no pause control
 *           (WCAG 2.2.2). Stage A, the line drawing without dust, is no
 *           longer here: leaving it out keeps this under 5 KB gzip.
 *   hero    "Unzip", for the codna.me home page. The beads gather into
 *           the helix as the sign-in's do; then, in each beat, one card's question
 *           runs down to it, it opens at the page's rung, the rung lights,
 *           and the answer runs back up. 2 beats take 10.2 s and 4 take
 *           18.6 s, so the page shows a pause button; onstate says what the
 *           button should say. Play again starts at the first beat, with
 *           the helix already formed.
 *
 * Colour, in every scene and at rest: strand 0 is the people's (muted ink)
 * and strand 1 the AI's (the strand teal), always. A rung turns teal only
 * where an AI has read it; a person's read lights it in ink. Dust is the
 * neutral dust token until it lands and takes its strand's colour.
 *
 * The page owns layout: give the canvas a CSS width and height (nothing here
 * changes them) in a place that may stay empty until the script runs.
 * This module owns time:
 *   - prefers-reduced-motion draws the finished frame and nothing else, and
 *     turning it on mid-play jumps to that frame;
 *   - it starts once 60% of the canvas is on screen (60% of the screen, for
 *     a canvas taller than that), so no one arrives mid-story; a hidden
 *     tab, or a canvas scrolled wholly out of view, stops the clock;
 *   - motion follows elapsed time (a frame longer than 50 ms counts as 50),
 *     so it plays the same at 60 and 120 Hz;
 *   - the backing store is the CSS size times devicePixelRatio, at most 2;
 *   - colours come from CSS custom properties (light-dark() resolves), read
 *     again whenever the theme changes;
 *   - a scene with `idle` follows the pointer once it has ended (never a
 *     finger, never under reduced motion), and only while the pointer moves;
 *   - the canvas is aria-hidden: the art says nothing a reader needs.
 * Each scene is a function of time alone, so any frame can be drawn on its
 * own: seek(t) for tests, and the finished frame for reduced motion.
 *
 * options
 *   scene    signin or hero, from this module (required)
 *   beats    hero: 2 (default) or 4
 *   anchors  hero: the card elements the reads go to, in order. During its
 *            beat a card has data-dna="asking", then data-dna="answered";
 *            once its answer is in, data-dna="read", which stays; the card
 *            whose beat it is (the last one, at rest) has data-now. A card
 *            with another card under it (one column) has its read come in
 *            down the band's left edge.
 *   below    hero: the element under the canvas that the lit rung stands for;
 *            it has data-dna="read" from the first time the rung lights
 *   inset    hero: px kept clear at each end of the helix (for a button on
 *            its axis, which lies at 58% of the canvas height)
 *   tokens   the colour custom properties, as { people, ai, rung, dust, ink,
 *            bg }; bg (the surface under the canvas) is best named, else it
 *            is read from the first opaque background behind the canvas
 *   onstate  called with 'playing', 'paused', 'waiting' (hidden or off
 *            screen), 'ended' or 'still' (reduced motion)
 * returns    { pause, resume, replay, seek(seconds), stop }; stop() removes
 *            every listener and observer and cancels the frame.
 */

const PI = Math.PI, TAU = 2 * PI, TWIST = TAU / 10.5, NL = 12;
const clamp = (v, a, b) => (v < a ? a : v > b ? b : v);
const sm = (u) => ((u = clamp(u, 0, 1)), u * u * (3 - 2 * u));
const eio = (u) => ((u = clamp(u, 0, 1)), u < 0.5 ? 4 * u * u * u : 1 - (2 - 2 * u) ** 3 / 2);
const eout = (u) => ((u = clamp(u, 0, 1)), 1 - (1 - u) ** 3);
const q4 = (w) => Math.round(w * 4) / 4;
const depth = (d) => 0.38 + 0.62 * sm(d); /* back of the helix at 38% */
/* a rung of projected length L fades as it turns edge-on, the way printed
   helix drawings let short rungs dissolve, so none shows as a slanted tick */
const edge = (L, R) => sm((L / (2 * R) - 0.25) / 0.3);

function rng(seed) {
  return () => {
    seed = (seed + 0x6d2b79f5) | 0;
    let x = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    x = (x + Math.imul(x ^ (x >>> 7), 61 | x)) ^ x;
    return ((x ^ (x >>> 14)) >>> 0) / 4294967296;
  };
}
const pt = () => ({ x: 0, y: 0, d: 0, s: 1 });
const A = pt(), B = pt(), C2 = pt(), D2 = pt();

/* A double helix with B-DNA's 10.5 base pairs a turn, lying in the screen
   plane at angle ang and tipped out of it by tilt. Pair k has the people
   strand (0) at angle k*TWIST + ph and the AI strand (1) opposite it.
   open(k) in 0..1 parts the strands there: the one on top at the middle
   rises by lift, the other falls, and both flatten toward the viewer. */
class Helix {
  constructor(n, step, R, cx, cy, ang, tilt) {
    Object.assign(this, { n, step, R, cx, cy, ph: 0, open: null, top: 0, lift: 0 });
    this.ca = Math.cos(ang); this.sa = Math.sin(ang);
    this.cb = Math.cos(tilt); this.sb = Math.sin(tilt);
    this.D = Math.max(900, n * step * 3.2);
  }
  at(k, s, o) {
    const R = this.R, th = k * TWIST + this.ph + (s ? PI : 0);
    let y = R * Math.cos(th), z = R * Math.sin(th);
    const w = this.open ? this.open(k) : 0;
    if (w > 0) { y += (s === this.top ? -1 : 1) * this.lift * w; z *= 1 - 0.6 * w; }
    const a = (k - (this.n - 1) / 2) * this.step;
    const xr = a * this.cb + z * this.sb, zr = z * this.cb - a * this.sb, sc = this.D / (this.D - zr);
    o.x = this.cx + (xr * this.ca - y * this.sa) * sc;
    o.y = this.cy + (xr * this.sa + y * this.ca) * sc;
    o.d = clamp(0.5 + z / (2 * R), 0, 1);
    o.s = sc;
    return o;
  }
}

/* Collects lines and dots by pass, colour and width, and draws each group as
   one path (about 40 a frame). Passes, back to front: 0 guides and dust links, 1 back strands,
   2 rungs, 3 back dots, 4 front strands, 5 front dots, 6 dust, 7 sparks. */
class Paint {
  constructor() { this.m = Array.from({ length: 8 }, () => new Map()); }
  e(p, c, w, dash) {
    const m = this.m[p], key = c + w + dash;
    let e = m.get(key);
    if (!e) m.set(key, (e = { c, w, dash, v: [] }));
    return e.v;
  }
  seg(p, c, w, x1, y1, x2, y2) { this.e(p, c, w, 0).push(x1, y1, x2, y2); }
  dash(c, w, x1, y1, x2, y2) { this.e(0, c, w, 1).push(x1, y1, x2, y2); }
  dot(p, c, x, y, r) { this.e(p, c, 0, 0).push(x, y, r); }
  flush(ctx) {
    ctx.lineCap = ctx.lineJoin = 'round';
    for (const m of this.m) {
      for (const e of m.values()) {
        const v = e.v;
        if (!v.length) continue;
        ctx.beginPath();
        if (e.w) {
          let lx = NaN, ly = NaN;
          for (let i = 0; i < v.length; i += 4) {
            if (v[i] !== lx || v[i + 1] !== ly) ctx.moveTo(v[i], v[i + 1]);
            ctx.lineTo((lx = v[i + 2]), (ly = v[i + 3]));
          }
          ctx.setLineDash(e.dash ? [0.01, e.w * 3.4] : []);
          ctx.lineWidth = e.w;
          ctx.strokeStyle = e.c;
          ctx.stroke();
        } else {
          for (let i = 0; i < v.length; i += 3) {
            ctx.moveTo(v[i] + v[i + 2], v[i + 1]);
            ctx.arc(v[i], v[i + 1], v[i + 2], 0, TAU);
          }
          ctx.fillStyle = e.c;
          ctx.fill();
        }
      }
      /* emptied each frame, so the draw order (first use) depends only on
         the frame itself: the same t always gives the same pixels */
      m.clear();
    }
    ctx.setLineDash([]);
  }
}

/* Colours. Each token is resolved through the canvas's own `color` (so
   light-dark(), var() and color-mix() all work), with transitions off while
   it reads: the core's reduced-motion rule gives every element a 0.01 ms
   transition on `all`, which would otherwise return the old colour. The
   background is tokens.bg when given, else the first opaque background
   behind the canvas. col(a, b, t, al, c, v) is a mixed from a to b by t,
   then toward c by v, at opacity al: depth is a step toward the background,
   not transparency, so where two lines overlap nothing darkens. */
const TOKENS = {
  people: '--dna-people, var(--text-muted, #5f5e59)',
  ai: '--dna-ai, var(--strand, #0d6e6e)',
  rung: '--dna-rung, #c9c8c3',
  dust: '--dna-dust, #b5b4ae',
  ink: '--text, #2c2c2b'
};
function parse(s) {
  const m = s.match(/[\d.]+/g) || [0, 0, 0], f = s.startsWith('color(') ? 255 : 1;
  return [m[0] * f, m[1] * f, m[2] * f, m[3] == null ? 1 : +m[3]];
}
function colours(el, names) {
  const rgb = {}, cache = new Map();
  const probe = (v) => {
    el.style.color = v;
    return parse(getComputedStyle(el).color);
  };
  const q = (v) => Math.round(clamp(v, 0, 1) * NL);
  return {
    read() {
      const st = el.style, keep = [st.transition, st.color];
      cache.clear();
      st.transition = 'none';
      for (const k in names) rgb[k] = probe('var(' + names[k] + ')');
      if (!names.bg) {
        let e = el.parentElement, b;
        while (e && (b = parse(getComputedStyle(e).backgroundColor))[3] < 0.98) e = e.parentElement;
        rgb.bg = e ? b : probe('Canvas');
      }
      st.color = keep[1];
      getComputedStyle(el).color;
      st.transition = keep[0];
    },
    col(a, b, t, al = 1, c, v = 0) {
      const qt = q(t), qa = q(al), qv = c ? q(v) : 0, key = a + b + qt + ' ' + qa + (qv ? c + qv : '');
      let s = cache.get(key);
      if (!s) {
        const x = rgb[a], y = rgb[b], z = rgb[c];
        s = 'rgb(' + [0, 1, 2].map((i) => {
          const m = x[i] + ((y[i] - x[i]) * qt) / NL;
          return Math.round(qv ? m + ((z[i] - m) * qv) / NL : m);
        }).join(' ') + (qa < NL ? ' / ' + qa / NL : '') + ')';
        cache.set(key, s);
      }
      return s;
    }
  };
}

/* The helix itself, into painter P. Strands are smooth curves sampled sp
   times a pair (8: 84 a turn) that taper to nothing at the ends; a rung is
   two halves that meet with a small gap, the base pair; a dot sits at each
   base pair and nowhere else. g(k) is how far pair k has formed: its dust
   brought the dot and the rung whole at 0, and the dot settles from 1.15
   times its size by 1 as the gap opens. kf is the zip front in pairs, lit
   the rung that was read: { k, b, l, w }, and glow(k) a pair that a read is
   passing, brightening toward glow.b. */
function body(P, C, H, g, kf, lit, base, glow, sp = 8) {
  const n = H.n;
  const fade = (k) => sm((k + 0.5) / 0.7) * sm((n - 0.5 - k) / 0.7) * sm((kf - k) / 1.2);
  for (let s = 0; s < 2; s++) {
    const name = s ? 'ai' : 'people';
    H.at(-0.5, s, A);
    for (let i = 1; i <= n * sp; i++) {
      const k = -0.5 + i / sp;
      H.at(k, s, B);
      const d = (A.d + B.d) / 2, al = depth(d) * fade(k - 0.5 / sp);
      if (al > 0.04) P.seg(d < 0.5 ? 1 : 4, C.col('bg', name, al), q4(base * (0.72 + 0.28 * sm(d))), A.x, A.y, B.x, B.y);
      A.x = B.x; A.y = B.y; A.d = B.d;
    }
  }
  const op = H.open;
  for (let k = 0; k < n; k++) {
    const gk = g(k);
    if (gk < 0) continue;
    H.at(k, 0, A); H.at(k, 1, B);
    const dx = B.x - A.x, dy = B.y - A.y, L = Math.hypot(dx, dy) || 1, gl = glow ? glow(k) : 0;
    let half = L / 2, tk = gl ? glow.b : 'rung', tl = 0.55 * gl, w = base * 0.62 * (1 + 0.4 * gl), gap = H.step > 18 ? base * 0.9 : 0;
    if (lit && lit.k === k) {
      if (lit.l >= tl) { tk = lit.b; tl = lit.l; }
      w = Math.max(w, lit.w);
      gap *= 1 - lit.l;
    }
    const wk = op ? op(k) : 0;
    if (wk > 0) {
      /* parted: each half keeps most of its closed length, shortening
         evenly toward the middle of the bubble */
      H.open = null;
      H.at(k, 0, C2); H.at(k, 1, D2);
      H.open = op;
      half = (Math.hypot(D2.x - C2.x, D2.y - C2.y) / 2) * (1 - 0.35 * wk);
    }
    half = Math.max(0, half - (gap * sm(gk)) / 2);
    const ux = dx / L, uy = dy / L, wq = q4(w), fr = edge(L, H.R), c = C.col('rung', tk, tl, fr);
    if (half > 0.3 && fr > 0.04) {
      P.seg(2, c, wq, A.x, A.y, A.x + ux * half, A.y + uy * half);
      P.seg(2, c, wq, B.x, B.y, B.x - ux * half, B.y - uy * half);
    }
    const r = base * 1.05 * (1.15 - 0.15 * sm(gk)) * (1 + 0.45 * gl);
    if (r > 0.15) for (const [Q, nm] of [[A, 'people'], [B, 'ai']]) P.dot(Q.d < 0.5 ? 3 : 5, C.col('bg', nm, depth(Q.d) + (1 - depth(Q.d)) * gl), Q.x, Q.y, r * (0.78 + 0.22 * Q.d) * Q.s);
  }
}

/* Dust, the particles.js look: loose dots that drift, with faint links only
   between near neighbours (three at most each, so it never becomes a mesh).
   Each strand end has one dot. It starts within 2R of its end (and no
   further than 230 px for each second it has, so none ever races) and
   glides onto it, riding with it as the helix turns, taking that strand's
   colour; it lands at the moment its pair forms, so it becomes the pair's
   dot, and the link between a pair's two dots firms into the rung. pose(t)
   turns the helix to time t. */
function makeDust(r, H, pose, n, tz, box) {
  const out = [], rho = Math.min(2 * H.R, 250);
  for (let j = 0; j < 2 * n; j++) {
    const k = j >> 1, s = j & 1, ts = r() * 0.15, ta = tz(k), T = ta - ts, a = r() * TAU;
    const D = Math.min(rho, 230 * T) * (0.5 + 0.5 * r());
    pose(ts);
    H.at(k, s, A);
    const x = clamp(A.x + Math.cos(a) * D, box[0], box[0] + box[2]), y = clamp(A.y + Math.sin(a) * D, box[1], box[1] + box[3]);
    out.push({ k, s, ox: x - A.x, oy: y - A.y, ts, ta, T });
  }
  return out;
}
/* Ten specks (fewer on a small canvas) that never land: they drift ever
   slower to rest points above and below the helix, never on it, in three
   linked pairs and then alone (a short canvas squeezes them toward its
   edges), and fade to a third or so, so the finished frame, the still and
   reduced motion keep the texture. */
function makeSpecks(r, H, box, end, reach) {
  const out = [], g = Math.max(0, Math.min(H.R, (box[3] / 2 - 1.3 * H.R) / 1.3));
  for (let i = 0; i < Math.min(10, box[2] / 60); i++) {
    const p = i % 2 && i < 6 && out[i - 1], ts = r() * 0.2, a = r() * TAU, D = ((20 + 40 * r()) * box[2]) / 700;
    out.push({
      k: -1, s: 2, rx: p ? p.rx + (p.rx > H.cx ? -0.45 : 0.45) * reach : box[0] + box[2] * r(), ry: p ? p.ry + (0.12 * Math.sign(p.ry - H.cy) * reach * g) / H.R : H.cy + (r() < 0.5 ? -1 : 1) * (1.3 * H.R + 1.3 * g * r()),
      l: 0.25 + 0.15 * r(), ox: Math.cos(a) * D, oy: Math.sin(a) * D, ts, ta: Infinity, T: end - ts
    });
  }
  return out;
}
function drawDust(P, C, H, dust, t, base, reach) {
  const live = [];
  let p0 = null, x0 = 0, y0 = 0, ex = 0, ey = 0, u0 = 0;
  for (const p of dust) {
    if (t < p.ts || t >= p.ta) { p0 = null; continue; }
    const u = sm((t - p.ts) / p.T), q = 1 - u, e = t - p.ts, a = sm(e / Math.min(0.3, 0.8 * p.T)), rest = p.k < 0;
    if (rest) Object.assign(A, { x: p.rx, y: p.ry, d: 0.5, s: 1 }); else H.at(p.k, p.s, A);
    const x = A.x + p.ox * q, y = A.y + p.oy * q;
    live.push(x, y, a * (rest ? p.l + (1 - p.l) * q : q));
    /* it arrives as the pair's dot: that dot's colour, size and pass */
    P.dot(u > 0.5 ? (A.d < 0.5 ? 3 : 5) : 6, C.col('bg', ['people', 'ai', 'dust'][p.s], rest ? p.l : depth(A.d), a, 'dust', q), x, y, base * 1.21 * (1 + u * ((0.78 + 0.22 * A.d) * A.s - 1)));
    if (!p.s) { p0 = p; x0 = x; y0 = y; ex = A.x; ey = A.y; u0 = u; }
    else if (p0 && p0.k === p.k) {
      const al = sm((Math.min(u, u0) - 0.45) / 0.55) * a * edge(Math.hypot(A.x - ex, A.y - ey), H.R);
      if (al > 0.04) P.seg(2, C.col('rung', 'rung', 0, al), q4(base * 0.62), x0, y0, x, y);
    }
  }
  const m = live.length / 3, links = new Uint8Array(m);
  for (let i = 0; i < m; i++) {
    for (let j = i + 1; j < m && links[i] < 3; j++) {
      if (links[j] > 2) continue;
      const dx = live[3 * i] - live[3 * j], dy = live[3 * i + 1] - live[3 * j + 1], d = Math.hypot(dx, dy);
      if (d > reach) continue;
      const al = (1 - d / reach) * 0.9 * Math.min(live[3 * i + 2], live[3 * j + 2]);
      if (al < 0.04) continue;
      links[i]++; links[j]++;
      P.seg(0, C.col('bg', 'dust', al), q4(base * 0.5), live[3 * i], live[3 * i + 1], live[3 * j], live[3 * j + 1]);
    }
  }
}

/* A read: a bright bead running along strand s from pair `from` to pair
   `to` between t0 and t0 + d, eased out so it slows evenly to a stop there;
   its tail shortens as it slows. */
function spark(P, C, H, t, t0, d, s, from, to, name, base) {
  if (t < t0 || t > t0 + d + 0.2) return;
  const v = 1 - clamp((t - t0) / d, 0, 1), k = from + (to - from) * (1 - v * v), dir = Math.sign(to - from), tail = 0.25 + 0.8 * v;
  const env = sm((t - t0) / 0.15) * (1 - sm((t - t0 - d + 0.02) / 0.2));
  H.at(k, s, A);
  const hx = A.x, hy = A.y;
  for (let i = 1; i <= 8; i++) {
    const kk = k - dir * tail * (i / 8);
    if ((kk - from) * dir < 0) break;
    H.at(kk, s, B);
    P.seg(7, C.col('bg', name, 1, env * (1 - i / 9) ** 1.6), q4(base * 1.45 * (1 - i / 12)), A.x, A.y, B.x, B.y);
    A.x = B.x; A.y = B.y;
  }
  P.dot(7, C.col('bg', name, 1, 0.16 * env), hx, hy, base * 3.6);
  P.dot(7, C.col('bg', name, 1, env), hx, hy, base * 1.6);
}

/* "Gather and read", the sign-in until November 2026, and still the scene
   the stills are drawn from. Times in seconds: the pairs form from z0 over zd, the
   person's read from p0 for pd, the AI's read from a0 for ad, rest from r0
   for rd. */
export function gather(o) {
  const n = (o.pairs || 13) | 1, kc = (n - 1) / 2; /* odd, so one rung is the middle */
  const [z0, zd, p0, pd, a0, ad, r0, rd] = [0.45, 1.35, 1.6, 1, 2.6, 1, 3.6, 1];
  const end = r0 + rd, zs = zd - 0.4, tz = (k) => z0 + (zs * k) / (n - 1);
  /* Spin, as the angle still to turn: the turning speed is 1 until the
     pairs are nearly formed, easing to 0.2 by the first read, then to 0
     over the rest; integrated back from the end (S is smoothstep's
     integral), so the helix comes to rest exactly at its resting angle
     however the timeline is tuned. */
  const zipEnd = z0 + 0.55 * zd, D1 = p0 - zipEnd, S = (u) => (u < 0 ? 0 : u > 1 ? u - 0.5 : u ** 3 - u ** 4 / 2);
  const F = (t) => (t < r0 ? t - 0.8 * D1 * S((t - zipEnd) / D1) : F(r0 - 1e-9) + 0.2 * (t - r0 - rd * S((t - r0) / rd)));
  const spin = (t) => F(end) - F(clamp(t, 0, end));
  const reads = [[p0, pd, 0, -0.5, 'people'], [a0, ad, 1, n - 0.5, 'ai']];
  let H, base = 1, dots = [], reach = 80, amt = 0, kw = 0, now = 0;
  const pose = (t) => { H.ph = PI - kc * TWIST - spin(t); };
  /* how lit pair k is, by the read passing it at time now: from 60 ms
     before the bead reaches it (at tk) to 150 ms after; the middle rung
     holds until it lights */
  const glow = (k) => {
    let g = 0;
    for (const R of reads) {
      const u = (k - R[3]) / (kc - R[3]), tk = R[0] + R[1] * (1 - Math.sqrt(1 - u));
      const v = u < 0 || u > 1 ? 0 : now < tk ? sm(1 - (tk - now) / 0.06) : 1 - sm((now - tk - (k === kc) * 0.2) / 0.15);
      if (v > g) { g = v; glow.b = R[4]; }
    }
    return g;
  };
  return {
    end,
    layout(W, Hh) {
      const len = Math.min(W * 0.8, Math.max(600, W * 0.52), 1040), step = len / n;
      const R = Math.min(step * 10.5 * 0.2, Hh * 0.3);
      H = new Helix(n, step, R, W / 2, Hh / 2, o.ang ?? -0.05, o.tilt ?? 0);
      H.D = 1e9; /* level: no perspective in the positions */
      /* the reading window: about three pairs around the bead, parted */
      H.open = (k) => {
        const x = (k - kw) / 1.5;
        return amt > 0 && x > -1 && x < 1 ? amt * Math.cos((PI / 2) * x) ** 2 : 0;
      };
      base = o.base || clamp(step / 22, 1.25, 3);
      reach = clamp(Math.min(W, Hh) * 0.22, 56, 120);
      {
        const r = rng(o.seed || 7), bw = Math.min(W * 0.96, len * 1.3), bh = Math.min(Hh * 0.84, R * 6);
        amt = 0;
        const box = [(W - bw) / 2, (Hh - bh) / 2, bw, bh];
        dots = makeDust(r, H, pose, n, tz, box).concat(makeSpecks(r, H, box, end, reach));
      }
    },
    frame(P, C, t) {
      pose(t);
      now = t;
      /* the window rides with the current read's bead; it parts the strands
         apart from each other however the helix has turned there (so it
         closes, rather than tears, where they cross), and it has closed
         again by the time the bead stops and the rung lights */
      const R = t < a0 ? reads[0] : reads[1], v = 1 - clamp((t - R[0]) / R[1], 0, 1);
      kw = R[3] + (kc - R[3]) * (1 - v * v);
      amt = 0.35 * sm((t - R[0]) / 0.2) * (1 - sm((t - R[0] - R[1] + 0.25) / 0.25));
      const c = Math.cos(kw * TWIST + H.ph);
      H.top = c < 0 ? 0 : 1;
      H.lift = 0.72 * H.R * Math.abs(c);
      const kf = ((t - z0) / zs) * (n - 1) + 0.6;
      const pl = sm((t - p0 - pd) / 0.2) * (1 - sm((t - p0 - pd - 0.35) / 0.5)), al = sm((t - a0 - ad) / 0.25), l = Math.max(pl, al);
      const lit = { k: kc, l: al > 0 ? al : pl, b: al > 0 ? 'ai' : 'people', w: base * (0.62 + 0.78 * l) };
      body(P, C, H, (k) => (t - tz(k)) / 0.12, kf, lit, base, glow, o.sp);
      drawDust(P, C, H, dots, t, base, reach);
      spark(P, C, H, t, p0, pd, 0, -0.5, kc, 'ink', base);
      spark(P, C, H, t, a0, ad, 1, n - 0.5, kc, 'ai', base);
    }
  };
}

/* Beads: both strands as particles, SP to a pair, the first of each pair
   its own dot. A bead starts loose, up to `spread` from its place, and
   spirals onto it between its ts and ta (ta(k) is when pair k forms; t0
   and jit spread the starts and the landings), riding with the helix as
   it turns or parts. They are kept strand 0 then strand 1 for each place
   along the helix, so a bead's neighbour on its strand is two on, and a
   pair's two dots sit side by side. */
function makeBeads(r, H, n, SP, spread, ta, t0 = 0.25, jit = 0.3) {
  const out = [];
  for (let i = 0; i < n * SP; i++) for (let s = 0; s < 2; s++) {
    const a = r() * TAU, D = spread * (0.25 + 0.75 * Math.sqrt(r()));
    out.push({
      kk: i / SP, s, node: i % SP === 0, ox: Math.cos(a) * D, oy: Math.sin(a) * D, ts: t0 * r(),
      ta: ta(i / SP) + jit * (r() - 0.5), w: (r() < 0.5 ? -1.4 : 1.4) * (0.5 + r()),
      x: 0, y: 0, d: 0, sc: 1, q: 1, a: 0
    });
  }
  return out;
}
/* Where each bead is at t; those still on their way are added to `loose`
   (x, y, weight), which link() joins. */
function moveBeads(parts, H, t, loose) {
  for (const p of parts) {
    const u = clamp((t - p.ts) / (p.ta - p.ts), 0, 1), q = 1 - eio(u), c = Math.cos(p.w * q), s = Math.sin(p.w * q);
    H.at(p.kk, p.s, A);
    p.x = A.x + (p.ox * c - p.oy * s) * q;
    p.y = A.y + (p.ox * s + p.oy * c) * q;
    p.d = A.d; p.sc = A.s; p.q = q;
    p.a = sm((t - p.ts) / 0.35);
    if (q > 0.03 && p.a > 0) loose.push(p.x, p.y, p.a * Math.min(1, q * 3));
  }
}
/* Loose dots link to near neighbours, three at most each: the particles.js
   look, never a mesh. */
function link(P, C, loose, reach, base) {
  const ln = loose.length / 3, links = new Uint8Array(ln);
  for (let i = 0; i < ln; i++) {
    for (let j = i + 1; j < ln && links[i] < 3; j++) {
      if (links[j] > 2) continue;
      const dd = Math.hypot(loose[3 * i] - loose[3 * j], loose[3 * i + 1] - loose[3 * j + 1]);
      if (dd > reach) continue;
      const al = (1 - dd / reach) * 0.8 * Math.min(loose[3 * i + 2], loose[3 * j + 2]);
      if (al < 0.04) continue;
      links[i]++; links[j]++;
      P.seg(0, C.col('bg', 'dust', al), q4(base * 0.45), loose[3 * i], loose[3 * i + 1], loose[3 * j], loose[3 * j + 1]);
    }
  }
}
/* The helix the beads make: the line between two neighbours on a strand
   firms once both have landed, and so does the rung between a pair's two
   dots, in two halves that meet with a small gap. far(scale) is how firm a
   slice is by its size (null: all of it), glow(bead) how lit a pair's dot
   is by a passing read, and rung(k) sets RUNG for pair k: the colour it
   leans to and how far, its width in strokes, and how far its gap has
   closed. Where the strands are parted (H.open), each half keeps most of
   its closed length. */
const RUNG = { b: 'rung', t: 0, w: 0.6, c: 0 };
function drawBeads(P, C, H, parts, n, base, far, glow, rung) {
  const op = H.open;
  for (let j = 0; j < parts.length; j++) {
    const p = parts[j], nx = parts[j + 2], name = p.s ? 'ai' : 'people', f = far ? far(p.sc) : 1;
    if (nx) {
      const al = sm((0.1 - Math.max(p.q, nx.q)) / 0.1) * sm((p.kk + 0.5) / 1.2) * sm((n - 0.5 - nx.kk) / 1.2), dm = (p.d + nx.d) / 2;
      if (al > 0.04) P.seg(dm < 0.5 ? 1 : 4, C.col('bg', name, depth(dm) * f * al), q4(base * (0.42 + 0.36 * sm(dm)) * p.sc), p.x, p.y, nx.x, nx.y);
    }
    const g = glow && p.node ? glow(p) : 0;
    P.dot(p.q > 0.5 ? 6 : p.d < 0.5 ? 3 : 5, C.col('bg', name, (depth(p.d) + (1 - depth(p.d)) * g) * f, p.a, 'dust', p.q),
      p.x, p.y, base * ((p.node ? 1.25 : 0.8) * (0.72 + 0.28 * p.d) * p.sc * (1 - p.q) + 0.8 * p.q) * (1 + 0.5 * g));
    if (p.node && !p.s) {
      const b = parts[j + 1], k = p.kk, al = sm((0.1 - Math.max(p.q, b.q)) / 0.1) * (far ? far((p.sc + b.sc) / 2) : 1);
      const dx = b.x - p.x, dy = b.y - p.y, L = Math.hypot(dx, dy) || 1, fr = edge(L, H.R * p.sc) * al, wk = op ? op(k) : 0;
      RUNG.b = 'rung'; RUNG.t = 0; RUNG.w = 0.6; RUNG.c = 0;
      rung(k);
      let half = L / 2;
      if (wk > 0) {
        H.open = null;
        H.at(k, 0, C2); H.at(k, 1, D2);
        H.open = op;
        half = (Math.hypot(D2.x - C2.x, D2.y - C2.y) / 2) * (1 - 0.35 * wk);
      }
      half -= (base * 0.9 * (1 - RUNG.c)) / 2;
      const ux = dx / L, uy = dy / L, c = C.col('rung', RUNG.b, RUNG.t, fr), w = q4(base * RUNG.w * p.sc);
      if (half > 0.3 && fr > 0.04) {
        P.seg(2, c, w, p.x, p.y, p.x + ux * half, p.y + uy * half);
        P.seg(2, c, w, b.x, b.y, b.x - ux * half, b.y - uy * half);
      }
    }
  }
}

/* "Condense and meet", the sign-in. Every bead of both strands is a
   particle: SP to a pair, the first of them the pair's own dot. They start
   as a loose cloud around the axis, linked to near neighbours as loose
   dust is, and spiral onto their places in a wave that runs down the
   helix; where two neighbours on a strand have landed the line between
   them firms, and where a pair's two dots have, its rung. Then a person's
   read comes down the people strand and an AI's up the AI strand, at once,
   and they meet at the middle rung, which lights in the strand colour:
   both read the same page. The turning eases to rest as they meet.

   It is as large as its pane: it runs off both ends of the canvas, level
   in a wide band and on a diagonal in a tall pane, where it also grows
   toward its lower end, as if that end were nearer: larger and firmer. A few
   specks never land. It ends in 4.7 s, so it needs no pause control (WCAG
   2.2.2); after that it moves only as the pointer does (px and py, -1 to
   1 across the window): the helix turns on its axis and the specks shift. */
export function signin(o) {
  const SP = 3, z0 = 0.9, zd = 1.6, m0 = 2.5, md = 1.3, end = m0 + md + 0.9;
  let H, n = 1, kc = 0, base = 1, reach = 80, span = 8, tip = 0, parts = [], specks = [];
  const pose = (t, turn) => { H.ph = PI - kc * TWIST - 2.4 * (1 - eout(t / end)) + turn; };
  /* how far along its strand a read's bead is: eased out, so it slows to a stop */
  const bead = (t, from) => from + (kc - from) * (1 - (1 - clamp((t - m0) / md, 0, 1)) ** 2);
  return {
    end,
    idle: true,
    layout(W, Hh) {
      const d = sm((Hh / W - 0.5) / 0.4); /* 0 in a band, 1 in a tall pane */
      const R = o.R || clamp(Math.min(W * 0.105, Hh * 0.26), 22, 120), step = R / 2.15, ang = o.ang ?? 0.32 * d;
      n = Math.ceil((W / Math.cos(ang) + 2 * R) / step + 8) | 1;
      kc = (n - 1) / 2;
      /* Level in depth, and drawn without perspective in the positions
         (as "Gather and read" is), so the strands stay true curves; what
         a tall pane adds is that each slice is drawn larger toward the
         lower end, as if that end were nearer. */
      tip = o.tip ?? 0.24 * d;
      H = new Helix(n, step, R, W / 2, Hh * (0.5 - 0.04 * d), ang, 0);
      H.D = 1e9;
      const flat = H.at;
      H.at = (k, s, q) => {
        flat.call(H, k, s, q);
        const f = 1 + (tip * (k - kc)) / kc;
        q.x = H.cx + (q.x - H.cx) * f;
        q.y = H.cy + (q.y - H.cy) * f;
        q.s = f;
        return q;
      };
      base = o.base || clamp(R / 34, 1.2, 3);
      reach = clamp(Math.min(W, Hh) * 0.11, 40, 100);
      span = Math.min(kc - 3, 9);
      const r = rng(o.seed || 7);
      parts = makeBeads(r, H, n, SP, Math.min(W, Hh) * 0.42, (k) => z0 + zd * clamp((k - 3) / (n - 7), 0, 1));
      /* the specks rest clear of the helix, and of the words at the foot
         of a tall pane */
      specks = [];
      for (let i = 0, tries = 0; i < clamp((W * Hh) / 55000, 5, 16) && tries < 99; tries++) {
        const x = W * r(), y = Hh * r(), a = r() * TAU, D = 20 + 50 * r();
        if (Math.abs((y - H.cy) * H.ca - (x - H.cx) * H.sa) < 1.7 * R || (d > 0.5 && x < W * 0.62 && y > Hh - 130)) continue;
        specks.push({ x, y, ox: Math.cos(a) * D, oy: Math.sin(a) * D, l: 0.3 + 0.25 * r(), z: 0.3 + 0.7 * r(), ts: 0.3 * r() });
        i++;
      }
    },
    frame(P, C, t, px = 0, py = 0) {
      pose(t, 0.7 * px);
      const loose = [];
      moveBeads(parts, H, t, loose);
      for (const p of specks) {
        const q = 1 - sm((t - p.ts) / (end - p.ts)), a = sm((t - p.ts) / 0.35), x = p.x + p.ox * q + px * p.z * 14, y = p.y + p.oy * q + py * p.z * 8;
        P.dot(6, C.col('bg', 'dust', p.l + (0.9 - p.l) * q, a), x, y, base * (0.55 + 0.55 * p.z));
        loose.push(x, y, a * p.l * 1.4);
      }
      link(P, C, loose, reach, base);
      /* the reads: where each bead is, and how lit a pair near one is */
      const on = sm((t - m0) / 0.15) * (1 - sm((t - m0 - md) / 0.3)), k0 = bead(t, kc - span), k1 = bead(t, kc + span);
      const lit = sm((t - m0 - md + 0.08) / 0.3), near = (k, kb) => Math.exp(-(((k - kb) / 1.3) ** 2));
      drawBeads(P, C, H, parts, n, base,
        /* nearer along the growing axis is firmer; level, all of it is */
        tip ? (s) => 0.45 + 0.55 * sm((s - 1 + tip) / (1.2 * tip)) : null,
        (p) => on * near(p.kk, p.s ? k1 : k0),
        (k) => {
          const gl = on * Math.max(near(k, k0), near(k, k1)), mid = k === kc ? lit : 0;
          RUNG.b = mid ? 'ai' : k < kc ? 'people' : 'ai';
          RUNG.t = Math.max(mid, 0.5 * gl);
          RUNG.w = 0.6 + 0.3 * gl + 0.9 * mid;
          RUNG.c = mid;
        });
      spark(P, C, H, t, m0, md, 0, kc - span, kc, 'ink', base);
      spark(P, C, H, t, m0, md, 1, kc + span, kc, 'ai', base);
    }
  };
}

/* "Unzip". The beats start at B0 and come every BEAT seconds; within one
   (tau from its start) the question runs down from 0, the helix parts at
   0.5 to 1.1, the answer runs up from 1.15, and it closes by 2.6. Between
   reads it turns half a turn, so the read rung always faces the viewer,
   with the strands parting in the plane of the page. */
export function hero(o) {
  const beats = clamp(Math.round((o.beats || 2) / 2) * 2, 2, 4), anchors = o.anchors || [], below = o.below;
  const B0 = 1.3, BEAT = 4.2, z0 = 0.45, zs = 0.6, end = B0 + (beats - 1) * BEAT + 4.7;
  const hw = 10.5 / 4; /* half the bubble: a quarter turn, from one crossing to the next */
  let H, n = 9, kc = 4, base = 1, parts = [], reach = 70, ax = [], bx = 0, Hh = 0, amt = 0;
  /* a card's state is data-dna; the card whose beat it is has data-now */
  const marks = { dna: new Map(), now: new Map() };
  const mark = (el, v, key = 'dna') => {
    const m = marks[key];
    if (el && (m.get(el) || '') !== v) {
      m.set(el, v);
      if (v) el.dataset[key] = v; else delete el.dataset[key];
    }
  };
  /* the read rung's angle: a quarter turn into place by B0, then half a
     turn after each read */
  const pose = (t) => {
    let th = PI - (PI / 2) * (1 - eout(t / B0));
    for (let b = 0; b < beats; b++) th += PI * eio((t - B0 - b * BEAT - 2.6) / 2.1);
    H.ph = th - kc * TWIST;
    H.top = Math.cos(th) < 0 ? 0 : 1;
    return th;
  };
  /* the path from card i (u = 0) down to the read point (u = 1) */
  const path = (i, u, px, py, j, out) => {
    const x0 = ax[i] ?? px, v = 1 - u;
    out.x = v * v * (v + 3 * u) * x0 + u * u * (3 * v + u) * px + Math.sin(u * PI) * j;
    out.y = 3 * v * v * u * py * 0.62 + 3 * v * u * u * py * 0.4 + u * u * u * py;
    return out;
  };
  return {
    end,
    replay: B0,
    stop() { [...anchors, below].forEach((el) => { mark(el, ''); mark(el, '', 'now'); }); },
    layout(W, h, canvas) {
      Hh = h;
      const len = Math.min(W * 0.94, W - 2 * (o.inset || 0));
      n = Math.max(9, Math.round(len / (W < 520 ? 22 : 27)) | 1);
      kc = (n - 1) / 2;
      const step = len / n, R = clamp(Math.min(h * 0.23, step * 2.3), 14, 48);
      H = new Helix(n, step, R, W / 2, h * 0.58, o.ang ?? -0.03, o.tilt ?? 0.08);
      H.lift = 0.72 * R;
      H.open = (k) => {
        const x = (k - kc) / hw;
        return amt > 0 && x > -1 && x < 1 ? amt * Math.cos((PI / 2) * x) ** 2 : 0;
      };
      base = clamp(R / 19, 1.2, 2.4);
      reach = clamp(W * 0.12, 48, 90);
      const cr = canvas.getBoundingClientRect(), rs = anchors.map((el) => el.getBoundingClientRect());
      /* a card straight above another card (one column) is not over the
         band: its read comes in down the band's left edge instead */
      ax = rs.map((r, i) => (rs.some((q, j) => j !== i && q.top >= r.bottom - 1 && q.left < r.right && r.left < q.right) ? 8 : r.left + r.width / 2 - cr.left));
      bx = below ? ((r) => r.left + r.width / 2 - cr.left)(below.getBoundingClientRect()) : W / 2;
      amt = 0;
      parts = makeBeads(rng(o.seed || 11), H, n, 3, Math.min(h * 0.5, 110), (k) => z0 + 0.1 + (zs * k) / (n - 1), 0.12, 0.1);
    },
    frame(P, C, t) {
      /* where it is: the beat, and the angle of the read rung */
      const i = clamp(Math.floor((t - B0) / BEAT), 0, beats - 1), tau = t - B0 - i * BEAT, th = pose(t);
      amt = t < B0 ? 0 : sm((tau - 0.5) / 0.6) * (1 - sm((tau - 2.0) / 0.6));
      const lit = sm((t - B0 - 0.9) / 0.3);
      const loose = [];
      moveBeads(parts, H, t, loose);
      link(P, C, loose, reach, base);
      drawBeads(P, C, H, parts, n, base, null, null, (k) => {
        if (k === kc) { RUNG.b = 'ai'; RUNG.t = RUNG.c = lit; RUNG.w = 0.62 + 0.9 * lit + 0.25 * amt; }
      });
      /* guides from the cards to the read rung, and from it to the page;
         as the rung turns edge-on their ends slide across to the other
         strand rather than jump */
      const g = sm((t - 0.8) / 0.5), card = i % Math.max(1, anchors.length), wv = sm((Math.cos(th) + 0.4) / 0.8);
      H.at(kc, 0, A); H.at(kc, 1, B);
      const px = A.x + (B.x - A.x) * wv, py = A.y + (B.y - A.y) * wv - base * 2.2, qx = B.x + (A.x - B.x) * wv, qy = B.y + (A.y - B.y) * wv + base * 2.2;
      for (let a = 0; a < ax.length; a++) {
        const on = a === card && t >= B0 && t < end - 1.6 ? amt : 0;
        const c = C.col('rung', 'people', 0.55 * on, g);
        path(a, 0, px, py, 0, C2);
        for (let u = 0.04; u < 1.001; u += 0.04) {
          path(a, u, px, py, 0, D2);
          P.dash(c, q4(base * 1.05), C2.x, C2.y, D2.x, D2.y);
          C2.x = D2.x; C2.y = D2.y;
        }
      }
      P.dash(C.col('rung', 'rung', 0, g), q4(base * 1.05), qx, qy, bx, Hh);
      /* the question down and the answer up, as particles */
      if (t >= B0 && t < end - 1.6) {
        const r = rng(i * 977 + 3);
        for (let j = 0; j < 16; j++) {
          const up = j >= 6, t0 = up ? 1.15 + (j - 6) * 0.06 : 0.05 + j * 0.07, d = up ? 0.92 : 0.72, jit = (r() - 0.5) * 12, rr = base * (up ? 0.85 + 0.6 * r() : 1.1);
          const u = eio((tau - t0) / d);
          if (tau < t0 || u >= 1) continue;
          const v = up ? 1 - u : u, f = sm(u / 0.12) * (1 - sm((u - 0.85) / 0.15)), name = up ? 'ai' : 'people';
          path(card, v, px, py, jit, C2);
          path(card, clamp(v + (up ? 0.05 : -0.05), 0, 1), px, py, jit, D2);
          P.seg(7, C.col('bg', name, 1, f * 0.5), q4(rr * 1.1), D2.x, D2.y, C2.x, C2.y);
          P.dot(7, C.col('bg', name, 1, f), C2.x, C2.y, rr);
        }
      }
      /* each card: asking, then answered for 2 s, then read, which stays */
      for (let a = 0; a < anchors.length; a++) {
        let v = '';
        for (let b = a; b < beats; b += anchors.length) {
          const s = t - B0 - b * BEAT;
          if (s >= 0) v = s < 1.1 ? 'asking' : s < 1.8 ? (v && 'read') : s < 3.8 ? 'answered' : 'read';
        }
        mark(anchors[a], v);
        mark(anchors[a], a === card ? '1' : '', 'now');
      }
      mark(below, t > B0 + 1 ? 'read' : '');
    }
  };
}

export function start(canvas, o = {}) {
  /* o.scene is the scene function itself (signin or hero), so a bundle
     keeps only the one it names; without it, this throws a TypeError */
  const ctx = canvas.getContext('2d'), P = new Paint(), scene = o.scene(o);
  const C = colours(canvas, { ...TOKENS, ...o.tokens });
  const mqR = matchMedia('(prefers-reduced-motion: reduce)'), mqD = matchMedia('(prefers-color-scheme: dark)');
  let W = 0, Hh = 0, dpr = 1, t = 0, last = 0, raf = 0, user = false, frozen = false, seen = false, begun = false, dead = false, state = '', mqP;
  let ended = mqR.matches;
  let px = 0, py = 0, tx = 0, ty = 0, lead = 0, led = 0;
  canvas.setAttribute('aria-hidden', 'true');

  const draw = () => {
    if (!W || !Hh) return;
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, W, Hh);
    scene.frame(P, C, ended ? scene.end : t, px, py);
    P.flush(ctx);
  };
  const sync = () => {
    const run = !dead && !ended && !user && !frozen && seen && !document.hidden;
    if (run && !raf) raf = requestAnimationFrame(tick);
    if (!run) {
      if (raf) cancelAnimationFrame(raf);
      raf = last = 0;
    }
    const s = mqR.matches ? 'still' : ended ? 'ended' : user ? 'paused' : run ? 'playing' : 'waiting';
    if (s !== state && !dead) {
      state = s;
      if (o.onstate) o.onstate(s);
    }
  };
  const tick = (now) => {
    raf = 0;
    t += last ? Math.min(0.05, (now - last) / 1000) : 0;
    last = now;
    /* Read every frame, not only on 'change': Chrome skips the change event
       when .matches was read after the setting changed, which sync() does. */
    if (t >= scene.end || mqR.matches) ended = true;
    draw();
    sync();
  };
  /* After the end, a scene with `idle` follows the pointer: toward where it
     is, at the same pace at any frame rate, and only while it has somewhere
     to go. Nothing moves that the person did not move. */
  const follow = (now) => {
    lead = 0;
    if (dead || !ended || mqR.matches) return;
    const f = 1 - Math.exp(-(led ? Math.min(0.05, (now - led) / 1000) : 0.016) * 7);
    led = now;
    px += (tx - px) * f;
    py += (ty - py) * f;
    draw();
    if (Math.abs(tx - px) + Math.abs(ty - py) > 0.002) lead = requestAnimationFrame(follow);
    else led = 0;
  };
  const onMove = (e) => {
    if (e.pointerType === 'touch' || !ended || mqR.matches) return;
    tx = clamp((e.clientX / innerWidth) * 2 - 1, -1, 1);
    ty = clamp((e.clientY / innerHeight) * 2 - 1, -1, 1);
    if (!lead) lead = requestAnimationFrame(follow);
  };
  const size = () => {
    const r = canvas.getBoundingClientRect();
    dpr = Math.min(2, window.devicePixelRatio || 1);
    W = r.width;
    Hh = r.height;
    if (!W || !Hh) return;
    canvas.width = Math.round(W * dpr);
    canvas.height = Math.round(Hh * dpr);
    scene.layout(W, Hh, canvas);
    draw();
  };
  const onDpr = () => { watch(); size(); };
  const watch = () => {
    if (mqP) mqP.removeEventListener('change', onDpr);
    mqP = matchMedia('(resolution: ' + (window.devicePixelRatio || 1) + 'dppx)');
    mqP.addEventListener('change', onDpr);
  };
  let later = 0;
  const recolour = () => {
    C.read();
    draw();
    clearTimeout(later);
    later = setTimeout(() => { C.read(); draw(); }, 400);
  };
  const onReduce = () => { if (mqR.matches) ended = true; draw(); sync(); };
  const ro = new ResizeObserver(size);
  /* the clock starts once 60% of the canvas (or of the screen, if the
     canvas is taller) is in view, and from then on runs whenever any of it
     is */
  const io = new IntersectionObserver((es) => {
    const e = es[es.length - 1], h = e.boundingClientRect.height;
    if (e.isIntersecting && h && e.intersectionRect.height >= 0.6 * Math.min(h, innerHeight) - 1) begun = true;
    seen = begun && e.isIntersecting;
    sync();
  }, { threshold: [0, 0.2, 0.4, 0.6, 0.8, 1] });
  const mo = new MutationObserver(recolour);

  C.read();
  size();
  ro.observe(canvas);
  io.observe(canvas);
  mo.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme', 'class', 'style'] });
  if (document.body) mo.observe(document.body, { attributes: true, attributeFilter: ['data-theme', 'class'] });
  mqR.addEventListener('change', onReduce);
  mqD.addEventListener('change', recolour);
  document.addEventListener('visibilitychange', sync);
  if (scene.idle) addEventListener('pointermove', onMove);
  watch();
  sync();

  return {
    pause() { user = true; sync(); },
    resume() { user = frozen = false; sync(); },
    /* from the scene's replay point (the hero's first beat, with the helix
       formed), not from the empty first frame */
    replay() {
      if (mqR.matches) return;
      t = scene.replay || 0;
      ended = user = frozen = false;
      draw();
      sync();
    },
    /* for tests and stills: hold the frame at time T (at the end, it has
       ended, so a page's button offers Play again) */
    seek(T) {
      frozen = true;
      t = clamp(T, 0, scene.end);
      ended = t >= scene.end;
      draw();
      sync();
    },
    stop() {
      if (dead) return;
      dead = true;
      clearTimeout(later);
      sync();
      ro.disconnect();
      io.disconnect();
      mo.disconnect();
      mqR.removeEventListener('change', onReduce);
      mqD.removeEventListener('change', recolour);
      mqP.removeEventListener('change', onDpr);
      document.removeEventListener('visibilitychange', sync);
      removeEventListener('pointermove', onMove);
      if (lead) cancelAnimationFrame(lead);
      if (scene.stop) scene.stop();
    }
  };
}

/* The finished sign-in frame as inline SVG, for places with no script: the
   core's empty states, and still images (Keycloak, og images). It is drawn
   by the same code as the canvas, with its resting specks, sampled 3 times
   a pair and in 6 steps of depth (enough at these sizes). Without colors it
   uses classes, and the page's stylesheet gives them colour (see
   empty.html):
     dna-people, dna-ai, dna-rung, dna-dust  the colour token
     dna-l0, dna-l2 .. dna-l12               the step from --dna-bg to it
   With colors ({ people, ai, rung, dust, bg } as hex) the file stands
   alone. */
export function still(width, height, o = {}) {
  const sc = gather({ pairs: o.pairs || 13, ang: o.ang, base: o.base || clamp(width / 168, 0.9, 2.1), sp: 3 }), groups = new Map();
  const hex = o.colors, rgb = hex && Object.fromEntries(Object.entries(hex).map(([k, v]) => [k, [1, 3, 5].map((i) => parseInt(v.slice(i, i + 2), 16))]));
  const C = {
    col(a, b, t, al, c, v) {
      const name = a === 'rung' && t < 0.5 ? 'rung' : b, l = Math.round(clamp((a === 'bg' ? t : 1) * (al ?? 1) * (c ? 1 - v : 1), 0, 1) * 6) * 2;
      if (!rgb) return 'dna-' + name + ' dna-l' + l;
      const x = rgb.bg, y = rgb[name];
      return '#' + [0, 1, 2].map((i) => Math.round(x[i] + ((y[i] - x[i]) * l) / NL).toString(16).padStart(2, '0')).join('');
    }
  };
  const f = (v) => +v.toFixed(1);
  /* a dot is a zero-length line with a round cap, as wide as the dot */
  const add = (p, c, w, v, dot) => {
    const key = p + c + w + dot;
    if (!groups.has(key)) groups.set(key, { p, c, w, dot, d: '', lx: NaN, ly: NaN });
    const g = groups.get(key);
    if (dot) g.d += 'M' + f(v[0]) + ' ' + f(v[1]) + 'h0';
    else {
      if (f(v[0]) !== g.lx || f(v[1]) !== g.ly) g.d += 'M' + f(v[0]) + ' ' + f(v[1]);
      g.d += 'L' + (g.lx = f(v[2])) + ' ' + (g.ly = f(v[3]));
    }
  };
  const P = {
    seg: (p, c, w, ...v) => add(p, c, w, v, 0),
    dash() {},
    dot: (p, c, x, y, r) => add(p, c, q4(2 * r), [x, y], 1)
  };
  sc.layout(width, height);
  sc.frame(P, C, sc.end);
  const paint = (g) => (rgb ? 'stroke="' + g.c + '"' : 'class="' + g.c + '"');
  const body = [...groups.values()].filter((g) => !g.c.endsWith(' dna-l0') && g.c !== (rgb && C.col('bg', 'bg', 0))).sort((a, b) => a.p - b.p).map((g) => '<path ' + paint(g) + ' stroke-width="' + g.w + '" d="' + g.d + '"/>').join('');
  return '<svg class="dna-still" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ' + width + ' ' + height + '" width="' + width + '" height="' + height +
    '" aria-hidden="true" focusable="false" fill="none" stroke-linecap="round" stroke-linejoin="round">' + body + '</svg>';
}
