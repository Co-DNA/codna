import {
  AdditiveBlending, BufferGeometry, CatmullRomCurve3, Color, Float32BufferAttribute, Line, LineBasicMaterial,
  LineSegments, PerspectiveCamera, Points, PointsMaterial, QuadraticBezierCurve3, Scene, ShaderMaterial, Vector3, WebGLRenderer,
} from 'three';
import { OrbitControls } from 'three/examples/jsm/controls/OrbitControls.js';
import { layoutTree, neighbours, type Drawn, type DrawOptions, type Shaped, type Vec3 } from './graph';

/* The wiki drawn as a tree of light (graph.ts lays it out, docs/adr/0046):
 * a fibre a page, running together up the trunk and parting where the
 * folders part, with a leaf at its end that burns brighter the more AI tools
 * read the page. three.js alone; its own chunk, fetched by the graph page.
 *
 * A page's and a folder's name reach the screen through textContent only. */

/** The picture's own colours. It is light on darkness whatever the app's
 *  theme, so these are not the page's tokens. */
const SKY = 0x05070f;
const ARC = 0xb7a6ff;
const DUST = 0x8fa6ff;

/** A top folder's colour: the branches run from cyan round to violet. */
function branchColour(branch: number, branches: number): Color {
  const share = branches <= 1 ? 0.35 : branch / (branches - 1);
  return new Color().setHSL((182 + share * 100) / 360, 0.9, 0.64);
}
const LOOSE = new Color().setHSL(215 / 360, 0.55, 0.7);

const vec = (p: Vec3) => new Vector3(p[0], p[1], p[2]);

export function drawTree(el: HTMLElement, graph: Shaped, options: DrawOptions): Drawn {
  const tree = layoutTree(graph.pages);
  const R = tree.radius;
  const u = R / 107;
  const pages = graph.pages;
  const index = new Map(pages.map((p, i) => [p.id, i]));
  const leaf = pages.map((p) => vec(tree.leaves.get(p.id)!));
  const tint = pages.map((p) => {
    const b = tree.branchOf.get(p.id) ?? -1;
    return b < 0 ? LOOSE : branchColour(b, tree.branches);
  });
  const mostRead = Math.max(1, ...pages.map((p) => p.reads));
  const heat = pages.map((p) => (p.reads > 0 ? Math.sqrt(p.reads / mostRead) : 0));

  let selected: string | null = options.selected ?? null;
  let hovered: string | null = null;

  const renderer = new WebGLRenderer({ antialias: true, alpha: false, powerPreference: 'default' });
  renderer.setPixelRatio(Math.min(window.devicePixelRatio || 1, 2));
  renderer.setClearColor(SKY, 1);
  renderer.domElement.style.cssText = 'display:block;width:100%;height:100%';
  el.append(renderer.domElement);

  const scene = new Scene();
  const camera = new PerspectiveCamera(45, 1, 1, R * 40);
  const controls = new OrbitControls(camera, renderer.domElement);
  controls.enableDamping = true;
  controls.dampingFactor = 0.08;
  controls.autoRotateSpeed = 0.4;
  controls.autoRotate = !options.still;
  controls.minDistance = R * 0.25;
  controls.maxDistance = R * 9;

  /* --- Fibres: every page's, in one set of lines --------------------------- */
  const steps = pages.length > 800 ? 26 : 44;
  const fibre = pages.map((p) => new CatmullRomCurve3(tree.fibres.get(p.id)!.map(vec)).getPoints(steps));
  {
    const at: number[] = [];
    const colour: number[] = [];
    fibre.forEach((points, i) => {
      const c = tint[i];
      for (let k = 1; k < points.length; k++) {
        at.push(points[k - 1].x, points[k - 1].y, points[k - 1].z, points[k].x, points[k].y, points[k].z);
        colour.push(c.r, c.g, c.b, c.r, c.g, c.b);
      }
    });
    const g = new BufferGeometry();
    g.setAttribute('position', new Float32BufferAttribute(at, 3));
    g.setAttribute('color', new Float32BufferAttribute(colour, 3));
    // Additive light: where a thousand fibres share the trunk it burns out
    // to white, so each is fainter the more of them there are.
    const opacity = Math.min(0.45, 4.5 / Math.sqrt(Math.max(1, pages.length)));
    scene.add(new LineSegments(g, new LineBasicMaterial({ vertexColors: true, transparent: true, opacity, blending: AdditiveBlending, depthWrite: false })));
  }

  /* --- Leaves: every page's, as points of light --------------------------- */
  const leafGeometry = new BufferGeometry();
  leafGeometry.setAttribute('position', new Float32BufferAttribute(leaf.flatMap((v) => [v.x, v.y, v.z]), 3));
  leafGeometry.setAttribute('size', new Float32BufferAttribute(new Float32Array(pages.length), 1));
  leafGeometry.setAttribute('tint', new Float32BufferAttribute(new Float32Array(pages.length * 3), 3));
  const leafMaterial = new ShaderMaterial({
    uniforms: { scale: { value: 1 } },
    vertexShader: `
      attribute float size;
      attribute vec3 tint;
      varying vec3 vTint;
      uniform float scale;
      void main() {
        vTint = tint;
        vec4 mv = modelViewMatrix * vec4(position, 1.0);
        gl_PointSize = size * scale / -mv.z;
        gl_Position = projectionMatrix * mv;
      }`,
    fragmentShader: `
      varying vec3 vTint;
      void main() {
        float d = length(gl_PointCoord - 0.5) * 2.0;
        if (d > 1.0) discard;
        float halo = pow(1.0 - d, 2.4) * 0.6;
        float core = smoothstep(0.3, 0.0, d);
        gl_FragColor = vec4(vTint * halo + mix(vTint, vec3(1.0), 0.65) * core, 1.0);
      }`,
    transparent: true,
    blending: AdditiveBlending,
    depthWrite: false,
  });
  scene.add(new Points(leafGeometry, leafMaterial));

  /** Paints the leaves: brighter and larger the more a page is read, and,
   *  with one chosen, everything it is not joined to turned down. */
  function paint() {
    const size = leafGeometry.getAttribute('size') as Float32BufferAttribute;
    const colour = leafGeometry.getAttribute('tint') as Float32BufferAttribute;
    const page = selected ? graph.byId.get(selected) : undefined;
    const lit = page ? neighbours(page) : null;
    const white = new Color(0xffffff);
    const c = new Color();
    pages.forEach((p, i) => {
      const h = heat[i];
      const chosen = p.id === selected;
      const near = !lit || chosen || lit.has(p.id);
      c.copy(tint[i]).lerp(white, chosen ? 0.8 : h * 0.55).multiplyScalar(near ? 0.6 + 0.4 * h : 0.2);
      colour.setXYZ(i, c.r, c.g, c.b);
      size.setX(i, u * (chosen ? 26 : near ? 7 + h * 20 : 5));
    });
    size.needsUpdate = true;
    colour.needsUpdate = true;
  }

  /* --- Links: arcs from leaf to leaf --------------------------------------- */
  function arc(a: Vector3, b: Vector3, n: number): Vector3[] {
    const mid = a.clone().add(b).multiplyScalar(0.5);
    mid.y += a.distanceTo(b) * 0.35 + 6 * u;
    return new QuadraticBezierCurve3(a, mid, b).getPoints(n);
  }
  function arcs(pairs: [number, number][], opacity: number, n: number): LineSegments {
    const at: number[] = [];
    for (const [a, b] of pairs) {
      const points = arc(leaf[a], leaf[b], n);
      for (let k = 1; k < points.length; k++) at.push(points[k - 1].x, points[k - 1].y, points[k - 1].z, points[k].x, points[k].y, points[k].z);
    }
    const g = new BufferGeometry();
    g.setAttribute('position', new Float32BufferAttribute(at, 3));
    return new LineSegments(g, new LineBasicMaterial({ color: ARC, transparent: true, opacity, blending: AdditiveBlending, depthWrite: false }));
  }
  // Always there, faintly: the links that cross from one top folder to
  // another, which the branches alone cannot show. Up to a few hundred; the
  // rest show when their page is chosen.
  {
    const crossing: [number, number][] = [];
    for (const l of graph.links) {
      if (crossing.length >= 300) break;
      if (tree.branchOf.get(l.source) !== tree.branchOf.get(l.target)) crossing.push([index.get(l.source)!, index.get(l.target)!]);
    }
    if (crossing.length) scene.add(arcs(crossing, 0.16, 20));
  }
  // The chosen page: its own fibre lit, and every link it has.
  let chosenLines: (Line | LineSegments)[] = [];
  function lightChosen() {
    for (const o of chosenLines) {
      scene.remove(o);
      o.geometry.dispose();
      (o.material as LineBasicMaterial).dispose();
    }
    chosenLines = [];
    const page = selected ? graph.byId.get(selected) : undefined;
    if (!page) return;
    const i = index.get(page.id)!;
    const own = new Line(new BufferGeometry().setFromPoints(fibre[i]), new LineBasicMaterial({ color: 0xffffff, transparent: true, opacity: 0.9, blending: AdditiveBlending, depthWrite: false }));
    const pairs = [...neighbours(page)].map((id): [number, number] => [i, index.get(id)!]);
    chosenLines = pairs.length ? [own, arcs(pairs, 0.95, 32)] : [own];
    for (const o of chosenLines) scene.add(o);
  }

  /* --- The ground, and the air --------------------------------------------- */
  {
    const at: number[] = [];
    for (const r of [0.7, 1.15, 1.65]) {
      for (let i = 0; i < 120; i++) {
        const a = (i / 120) * Math.PI * 2;
        const b = ((i + 1) / 120) * Math.PI * 2;
        at.push(Math.cos(a) * R * r, tree.ground, Math.sin(a) * R * r, Math.cos(b) * R * r, tree.ground, Math.sin(b) * R * r);
      }
    }
    const g = new BufferGeometry();
    g.setAttribute('position', new Float32BufferAttribute(at, 3));
    scene.add(new LineSegments(g, new LineBasicMaterial({ color: 0x4f7dff, transparent: true, opacity: 0.13, blending: AdditiveBlending, depthWrite: false })));

    // Motes, placed by a fixed sequence so the same wiki is the same picture.
    const motes: number[] = [];
    let s = 12345;
    const next = () => ((s = (Math.imul(s, 1103515245) + 12345) & 0x7fffffff) / 0x7fffffff);
    for (let i = 0; i < 900; i++) motes.push((next() - 0.5) * R * 8, tree.ground + next() * R * 5, (next() - 0.5) * R * 8);
    const mg = new BufferGeometry();
    mg.setAttribute('position', new Float32BufferAttribute(motes, 3));
    scene.add(new Points(mg, new PointsMaterial({ color: DUST, size: 1.5 * u, transparent: true, opacity: 0.5, blending: AdditiveBlending, depthWrite: false })));
  }

  /* --- Names: the top folders, and the page under the pointer or chosen ---- */
  const layer = document.createElement('div');
  layer.className = 'graph-labels';
  layer.setAttribute('aria-hidden', 'true');
  el.append(layer);
  type Named = { at: Vector3; el: HTMLElement; width?: number };
  const folderNames: Named[] = tree.folders
    .filter((f) => f.depth === 1)
    .sort((a, b) => b.count - a.count)
    .slice(0, 16)
    .map((f) => {
      const span = document.createElement('span');
      span.textContent = f.name.replace(/-/g, ' ');
      span.dataset.folder = '';
      layer.append(span);
      // Over the middle of its leaves, just above the highest of them.
      const at = new Vector3();
      let n = 0;
      let high = f.at[1];
      pages.forEach((p, i) => {
        if (tree.branchOf.get(p.id) !== f.branch) return;
        at.add(leaf[i]);
        high = Math.max(high, leaf[i].y);
        n++;
      });
      if (n) at.divideScalar(n);
      else at.copy(vec(f.at));
      at.y = high + R * 0.07;
      return { at, el: span, width: span.offsetWidth };
    });
  let pageNames: Named[] = [];
  function name() {
    for (const n of pageNames) n.el.remove();
    pageNames = [];
    for (const id of new Set([selected, hovered])) {
      const i = id ? index.get(id) : undefined;
      if (i === undefined) continue;
      const span = document.createElement('span');
      span.textContent = pages[i].title;
      if (id === selected) span.dataset.chosen = '';
      layer.append(span);
      pageNames.push({ at: leaf[i], el: span });
    }
  }

  /* --- The camera ---------------------------------------------------------- */
  // Home is the whole tree in view: from the ground to its highest leaf,
  // and as wide as its crown or its roots, whichever reaches further.
  let top = 0;
  let wide = R * 0.9;
  for (const v of leaf) {
    top = Math.max(top, v.y);
    wide = Math.max(wide, Math.hypot(v.x, v.z));
  }
  const middle = (top + tree.ground) / 2;
  // A third over, for the parts of the crown that are nearer than its middle.
  const half = Math.max((top - tree.ground) / 2, wide) * 1.32;
  const home = () => {
    const narrow = Math.min(1, camera.aspect || 1);
    const distance = half / Math.tan((camera.fov * Math.PI) / 360) / narrow;
    return { from: new Vector3(0, middle + half * 0.15, distance), to: new Vector3(0, middle, 0) };
  };
  let glide: { from: Vector3; to: Vector3 } | null = null;
  function go(goal: { from: Vector3; to: Vector3 }) {
    if (options.still) {
      camera.position.copy(goal.from);
      controls.target.copy(goal.to);
      glide = null;
    } else {
      glide = goal;
    }
  }
  function fly(id: string) {
    const i = index.get(id);
    if (i === undefined) return;
    // Towards the leaf, from the side the camera is already on.
    const away = camera.position.clone().sub(leaf[i]).normalize();
    go({ from: leaf[i].clone().add(away.multiplyScalar(R * 1.1)), to: leaf[i].clone() });
  }
  controls.addEventListener('start', () => {
    controls.autoRotate = false;
    glide = null;
  });

  /* --- The pointer: the nearest leaf, by where it is on screen ------------- */
  const probe = new Vector3();
  function nearest(x: number, y: number): string | null {
    const w = el.clientWidth;
    const h = el.clientHeight;
    let best = -1;
    let bestD = 16 * 16;
    for (let i = 0; i < leaf.length; i++) {
      probe.copy(leaf[i]).project(camera);
      if (probe.z < -1 || probe.z > 1) continue;
      const dx = ((probe.x + 1) / 2) * w - x;
      const dy = ((1 - probe.y) / 2) * h - y;
      const d = dx * dx + dy * dy;
      if (d < bestD) {
        bestD = d;
        best = i;
      }
    }
    return best < 0 ? null : pages[best].id;
  }
  const canvas = renderer.domElement;
  let down: { x: number; y: number } | null = null;
  const local = (e: PointerEvent) => {
    const r = canvas.getBoundingClientRect();
    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };
  const onmove = (e: PointerEvent) => {
    const p = local(e);
    const id = nearest(p.x, p.y);
    if (id === hovered) return;
    hovered = id;
    canvas.style.cursor = id ? 'pointer' : '';
    name();
  };
  const ondown = (e: PointerEvent) => (down = local(e));
  const onup = (e: PointerEvent) => {
    const p = local(e);
    // A click, not the end of a drag that turned the picture.
    if (down && Math.hypot(p.x - down.x, p.y - down.y) < 5) options.onpick(nearest(p.x, p.y));
    down = null;
  };
  const onleave = () => {
    if (!hovered) return;
    hovered = null;
    name();
  };
  canvas.addEventListener('pointermove', onmove);
  canvas.addEventListener('pointerdown', ondown);
  canvas.addEventListener('pointerup', onup);
  canvas.addEventListener('pointerleave', onleave);

  /* --- Size, and every frame ----------------------------------------------- */
  function size() {
    const w = el.clientWidth;
    const h = el.clientHeight;
    if (!w || !h) return;
    renderer.setSize(w, h, false);
    camera.aspect = w / h;
    camera.updateProjectionMatrix();
    // A leaf's size is in the tree's own units; this turns it into pixels.
    leafMaterial.uniforms.scale.value = (h * renderer.getPixelRatio()) / (2 * Math.tan((camera.fov * Math.PI) / 360));
  }
  const resized = new ResizeObserver(size);
  resized.observe(el);

  let frame = 0;
  function draw() {
    frame = requestAnimationFrame(draw);
    if (glide) {
      camera.position.lerp(glide.from, 0.07);
      controls.target.lerp(glide.to, 0.07);
      if (camera.position.distanceTo(glide.from) < R * 0.01) glide = null;
    }
    controls.update();
    renderer.render(scene, camera);
    const w = el.clientWidth;
    const h = el.clientHeight;
    // Folders are named biggest first, and one whose name would sit on a
    // name already there goes without; a page's name is always shown.
    const taken: { x: number; y: number; w: number }[] = [];
    for (const n of [...pageNames, ...folderNames]) {
      probe.copy(n.at).project(camera);
      const x = ((probe.x + 1) / 2) * w;
      const y = ((1 - probe.y) / 2) * h;
      let show = probe.z > -1 && probe.z < 1;
      if (show && n.width !== undefined) {
        const half = n.width / 2 + 10;
        show = !taken.some((t) => Math.abs(t.y - y) < 18 && Math.abs(t.x - x) < t.w + half);
        if (show) taken.push({ x, y, w: half });
      }
      if (!show) {
        n.el.style.display = 'none';
        continue;
      }
      n.el.style.display = '';
      n.el.style.transform = `translate(${x.toFixed(1)}px, ${y.toFixed(1)}px)`;
    }
  }

  size();
  const start = home();
  camera.position.copy(start.from);
  controls.target.copy(start.to);
  paint();
  lightChosen();
  name();
  draw();

  return {
    select(id) {
      selected = id && graph.byId.has(id) ? id : null;
      paint();
      lightChosen();
      name();
      if (selected) {
        controls.autoRotate = false;
        fly(selected);
      }
    },
    // It is drawn in its own colours, the same in a light theme and a dark.
    recolour() {},
    fit() {
      go(home());
    },
    destroy() {
      cancelAnimationFrame(frame);
      resized.disconnect();
      canvas.removeEventListener('pointermove', onmove);
      canvas.removeEventListener('pointerdown', ondown);
      canvas.removeEventListener('pointerup', onup);
      canvas.removeEventListener('pointerleave', onleave);
      controls.dispose();
      scene.traverse((o) => {
        const m = o as { geometry?: BufferGeometry; material?: { dispose(): void } };
        m.geometry?.dispose();
        m.material?.dispose();
      });
      renderer.dispose();
      el.replaceChildren();
    },
  };
}
