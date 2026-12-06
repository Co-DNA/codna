/* The slash menu's icons: Lucide's (https://lucide.dev, ISC licence, the set
 * the app uses through @lucide/svelte 1.48), drawn as plain SVG because the
 * menu is CodeMirror's own list, not a Svelte component. Each is its icon's
 * shapes, as lucide's files give them. */

type Shape = [tag: 'path' | 'rect' | 'circle', attrs: Record<string, string>];

const ICONS: Record<string, Shape[]> = {
  'heading-1': [['path', { d: 'M4 12h8' }], ['path', { d: 'M4 18V6' }], ['path', { d: 'M12 18V6' }], ['path', { d: 'm17 12 3-2v8' }]],
  'heading-2': [['path', { d: 'M4 12h8' }], ['path', { d: 'M4 18V6' }], ['path', { d: 'M12 18V6' }], ['path', { d: 'M21 18h-4c0-4 4-3 4-6 0-1.5-2-2.5-4-1' }]],
  'heading-3': [
    ['path', { d: 'M4 12h8' }], ['path', { d: 'M4 18V6' }], ['path', { d: 'M12 18V6' }],
    ['path', { d: 'M17.5 10.5c1.7-1 3.5 0 3.5 1.5a2 2 0 0 1-2 2' }], ['path', { d: 'M17 17.5c2 1.5 4 .3 4-1.5a2 2 0 0 0-2-2' }],
  ],
  list: [['path', { d: 'M3 5h.01' }], ['path', { d: 'M3 12h.01' }], ['path', { d: 'M3 19h.01' }], ['path', { d: 'M8 5h13' }], ['path', { d: 'M8 12h13' }], ['path', { d: 'M8 19h13' }]],
  'list-ordered': [
    ['path', { d: 'M11 5h10' }], ['path', { d: 'M11 12h10' }], ['path', { d: 'M11 19h10' }], ['path', { d: 'M4 4h1v5' }], ['path', { d: 'M4 9h2' }],
    ['path', { d: 'M6.5 20H3.4c0-1 2.6-1.925 2.6-3.5a1.5 1.5 0 0 0-2.6-1.02' }],
  ],
  'list-todo': [['path', { d: 'M13 5h8' }], ['path', { d: 'M13 12h8' }], ['path', { d: 'M13 19h8' }], ['path', { d: 'm3 17 2 2 4-4' }], ['rect', { x: '3', y: '4', width: '6', height: '6', rx: '1' }]],
  'text-quote': [['path', { d: 'M17 5H3' }], ['path', { d: 'M21 12H8' }], ['path', { d: 'M21 19H8' }], ['path', { d: 'M3 12v7' }]],
  'square-code': [['path', { d: 'm10 9-3 3 3 3' }], ['path', { d: 'm14 15 3-3-3-3' }], ['rect', { x: '3', y: '3', width: '18', height: '18', rx: '2' }]],
  table: [['path', { d: 'M12 3v18' }], ['rect', { width: '18', height: '18', x: '3', y: '3', rx: '2' }], ['path', { d: 'M3 9h18' }], ['path', { d: 'M3 15h18' }]],
  minus: [['path', { d: 'M5 12h14' }]],
  image: [['rect', { width: '18', height: '18', x: '3', y: '3', rx: '2', ry: '2' }], ['circle', { cx: '9', cy: '9', r: '2' }], ['path', { d: 'm21 15-3.086-3.086a2 2 0 0 0-2.828 0L6 21' }]],
  'file-symlink': [
    ['path', { d: 'M4 11V4a2 2 0 0 1 2-2h8a2.4 2.4 0 0 1 1.706.706l3.588 3.588A2.4 2.4 0 0 1 20 8v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-3a2 2 0 0 1 2-2h7' }],
    ['path', { d: 'M14 2v5a1 1 0 0 0 1 1h5' }], ['path', { d: 'm10 18 3-3-3-3' }],
  ],
};

export type SlashIcon = keyof typeof ICONS;

const NS = 'http://www.w3.org/2000/svg';

/** The icon as an <svg> drawn in currentColor, as the app's Lucide icons are. */
export function slashIcon(name: string): SVGSVGElement {
  const svg = document.createElementNS(NS, 'svg');
  for (const [k, v] of Object.entries({
    viewBox: '0 0 24 24', width: '20', height: '20', fill: 'none', stroke: 'currentColor',
    'stroke-width': '2', 'stroke-linecap': 'round', 'stroke-linejoin': 'round', 'aria-hidden': 'true',
  })) svg.setAttribute(k, v);
  svg.setAttribute('class', 'lucide');
  for (const [tag, attrs] of ICONS[name] ?? []) {
    const shape = document.createElementNS(NS, tag);
    for (const [k, v] of Object.entries(attrs)) shape.setAttribute(k, v);
    svg.append(shape);
  }
  return svg;
}
