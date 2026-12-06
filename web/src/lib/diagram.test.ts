import { beforeEach, describe, expect, it, vi } from 'vitest';
import { drawDiagrams, isDiagramFence } from './diagram';
import { cleanSvg, configFor, drawFigure, errorLine, fitScale, mix, scopedCss, stepZoom, themeVariables, toHex } from './diagram-draw';
import { renderMarkdown } from './markdown';

/* Mermaid itself is drawn in a real browser (e2e/diagrams.spec.ts); here it
 * is a stand-in that answers with whatever SVG, or error, a test needs. */
const mermaid = vi.hoisted(() => ({
  initialize: vi.fn(),
  render: vi.fn(async (id: string, source: string) => ({ svg: svgFor(id, source) })),
}));
vi.mock('mermaid', () => ({ default: mermaid }));

/* happy-dom cannot sanitise SVG: DOMPurify finds its <svg> in the wrong
 * namespace and drops the lot. Here the SVG passes as it is, and what
 * DOMPurify takes out of a hostile diagram is checked in Chrome
 * (e2e/diagrams.spec.ts). Markdown is sanitised as ever. */
vi.mock('dompurify', async (importOriginal) => {
  const real = (await importOriginal<typeof import('dompurify')>()).default;
  return {
    default: {
      sanitize: (input: string, config: { RETURN_DOM_FRAGMENT?: boolean }) => {
        if (!config?.RETURN_DOM_FRAGMENT) return real.sanitize(input, config);
        // As XML: happy-dom also empties a <style> it parses inside <svg>.
        const svg = new DOMParser().parseFromString(input, 'image/svg+xml').documentElement;
        const fragment = document.createDocumentFragment();
        fragment.append(document.importNode(svg, true));
        return fragment;
      },
    },
  };
});

function svgFor(id: string, source: string, width = 120) {
  // Its stylesheet last, unlike mermaid's: happy-dom's parser loses what
  // follows a <style> inside <svg>.
  return `<svg id="${id}" width="100%" style="max-width: ${width}px;" viewBox="0 0 ${width} 40" xmlns="http://www.w3.org/2000/svg">` +
    `<g class="node"><rect width="10" height="10"></rect><text>${source}</text></g>` +
    `<path marker-end="url(#${id}_end)"></path>` +
    `<style>#${id}{fill:#333;}#${id} .node rect{fill:#fff;}</style></svg>`;
}

const fence = (source: string, info = 'mermaid') => `\`\`\`${info}\n${source}\n\`\`\``;

describe('isDiagramFence', () => {
  it('is a fence whose first word is mermaid', () => {
    expect(isDiagramFence('mermaid')).toBe(true);
    expect(isDiagramFence('Mermaid')).toBe(true);
    expect(isDiagramFence('  mermaid  title="x"')).toBe(true);
    expect(isDiagramFence('mermaidjs')).toBe(false);
    expect(isDiagramFence('js mermaid')).toBe(false);
    expect(isDiagramFence('')).toBe(false);
  });
});

describe('renderMarkdown with diagrams', () => {
  it('turns a mermaid block into a figure that keeps its text and its place', () => {
    const body = `Before.\n\n${fence('flowchart LR\n  A --> B')}\n\nAfter.`;
    const out = renderMarkdown(body, 'wiki:diagrams');
    expect(out.diagrams).toBe(1);
    expect(out.codeLanguages).toEqual([]);
    const host = document.createElement('div');
    host.innerHTML = out.html;
    const figure = host.querySelector<HTMLElement>('.diagram')!;
    expect(figure.querySelector('.diagram-source code')!.textContent).toBe('flowchart LR\n  A --> B');
    expect(body.slice(Number(figure.dataset.mdFrom), Number(figure.dataset.mdTo))).toBe(fence('flowchart LR\n  A --> B'));
    // Not coloured as code, and not drawn until something draws it.
    expect(host.querySelector('[class*="language-"]')).toBeNull();
    expect(figure.dataset.diagram).toBeUndefined();
  });

  it('leaves other code as code, and finds a diagram in a list', () => {
    const body = `Code.\n\n${fence('const a = 1;', 'js')}\n\n- An item\n\n  ${fence('pie\n  "a" : 1').replace(/\n/g, '\n  ')}`;
    const out = renderMarkdown(body, 'wiki:diagrams');
    expect(out.codeLanguages).toEqual(['js']);
    expect(out.diagrams).toBe(1);
  });

  it('keeps markup in a diagram as its text, never as HTML', () => {
    const out = renderMarkdown(`Markup.\n\n${fence('flowchart LR\n  A["<img src=x onerror=alert(1)>"]')}`, 'wiki:diagrams');
    const host = document.createElement('div');
    host.innerHTML = out.html;
    expect(host.querySelector('img')).toBeNull();
    expect(host.querySelector('.diagram-source')!.textContent).toContain('<img src=x onerror=alert(1)>');
  });
});

describe('drawing', () => {
  beforeEach(() => {
    mermaid.render.mockClear();
    mermaid.initialize.mockClear();
    document.body.replaceChildren();
  });

  function page(markdown: string): HTMLElement {
    const root = document.createElement('div');
    // Led by a paragraph: happy-dom drops a <pre> that opens a document.
    root.innerHTML = renderMarkdown(`A page.\n\n${markdown}`, 'wiki:diagrams').html;
    document.body.append(root);
    return root;
  }

  it('draws with securityLevel strict, no HTML labels, and the safety keys out of reach', () => {
    const config = configFor({ dark: false, font: 'system-ui', vars: {} });
    expect(config.securityLevel).toBe('strict');
    expect(config.htmlLabels).toBe(false);
    expect(config.flowchart.htmlLabels).toBe(false);
    expect(config.startOnLoad).toBe(false);
    expect(config.secure).toEqual(expect.arrayContaining([
      'secure', 'securityLevel', 'startOnLoad', 'maxTextSize', 'suppressErrorRendering', 'maxEdges',
      'htmlLabels', 'themeCSS', 'dompurifyConfig',
    ]));
  });

  it('shows the picture with its size as drawn, its source hidden, and its ids its own', async () => {
    const root = page(`${fence('flowchart LR\n  wide', 'mermaid')}\n\n${fence('flowchart LR\n  wide')}`);
    await drawDiagrams(root);
    const figures = root.querySelectorAll<HTMLElement>('.diagram');
    expect([...figures].map((f) => f.dataset.diagram)).toEqual(['drawn', 'drawn']);
    const [a, b] = [...figures].map((f) => f.querySelector('svg')!);
    expect(a.getAttribute('width')).toBe('120');
    expect(a.getAttribute('height')).toBe('40');
    expect(a.style.maxWidth).toBe('');
    // The same text twice is drawn once, and shown twice with ids apart, so
    // each one's stylesheet and arrows are its own.
    expect(mermaid.render).toHaveBeenCalledTimes(1);
    expect(a.id).not.toBe(b.id);
    expect(b.outerHTML).not.toContain(a.id);
    expect(b.outerHTML).toContain(`url(#${b.id}_end)`);
    // Each opens full size, from a button, or a click while reading.
    for (const f of figures) {
      expect(f.querySelector('button.diagram-expand')?.getAttribute('aria-label')).toBe('View full size');
      expect(f.querySelector('.diagram-canvas')!.classList.contains('diagram-opens')).toBe(true);
    }
  });

  it('opens on a click only where it is asked to: not in the editor', async () => {
    const root = page(fence('flowchart LR\n  editor'));
    const figure = root.querySelector<HTMLElement>('.diagram')!;
    await drawFigure(figure);
    expect(figure.querySelector('.diagram-canvas')!.classList.contains('diagram-opens')).toBe(false);
    expect(figure.querySelector('button.diagram-expand')).not.toBeNull();
  });

  it('shows the text and one line on what was wrong when it does not parse', async () => {
    mermaid.render.mockRejectedValueOnce(new Error("Parse error on line 3:\n...hart LR  A --> B--\n-----^\nExpecting 'STR', 'MD_STR', got '1'"));
    const root = page(`${fence('flowchart LR\n  A --> B--')}\n\nAfter.`);
    await drawDiagrams(root);
    const figure = root.querySelector<HTMLElement>('.diagram')!;
    expect(figure.dataset.diagram).toBe('error');
    expect(figure.querySelector('.diagram-source')!.textContent).toBe('flowchart LR\n  A --> B--');
    expect(figure.querySelector('.diagram-error')!.textContent).toBe('Parse error on line 3: the text ends too soon');
    expect(figure.querySelector('svg')).toBeNull();
    expect(root.textContent).toContain('After.');
  });

  it('keeps the last picture under text being written that does not parse yet', async () => {
    const root = page(fence('flowchart LR\n  good'));
    const figure = root.querySelector<HTMLElement>('.diagram')!;
    await drawFigure(figure, { keepPicture: true });
    mermaid.render.mockRejectedValueOnce(new Error('Lexical error on line 2. Unrecognized text.'));
    figure.querySelector('.diagram-source code')!.textContent = 'flowchart LR\n  good}';
    figure.dataset.drawnFor = '';
    await drawFigure(figure, { keepPicture: true });
    expect(figure.dataset.diagram).toBe('drawn');
    expect(figure.querySelector('svg')).not.toBeNull();
    expect(figure.querySelector('.diagram-error')!.textContent).toBe('Lexical error on line 2. Unrecognized text');
  });

  it('keeps its stylesheet to rules about the diagram', () => {
    const svg = '<svg id="dgm9x" viewBox="0 0 10 10" xmlns="http://www.w3.org/2000/svg">' +
      '<style>#dgm9x .a{fill:red} body{display:none} #dgm9xy .b{fill:blue} @keyframes dash{to{stroke-dashoffset:0}}</style>' +
      '<text>x</text></svg>';
    const out = cleanSvg(svg, 'dgm9x');
    expect(out).toContain('#dgm9x .a');
    expect(out).not.toContain('body');
    expect(out).not.toContain('#dgm9xy');
    expect(out).toContain('@keyframes dash');
    expect(cleanSvg('<p>not a picture</p>', 'dgm9x')).toBe('');
  });

  it('draws a link as what it shows, leading nowhere', () => {
    const svg = '<svg id="dgm8x" xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink">' +
      '<a xlink:href="https://example.com"><g class="node clickable"><text>Out</text></g></a></svg>';
    const out = cleanSvg(svg, 'dgm8x');
    expect(out).not.toContain('<a');
    expect(out).not.toContain('example.com');
    expect(out).not.toContain('clickable');
    expect(out).toContain('<text>Out</text>');
  });
});

describe('scopedCss', () => {
  it('keeps rules about the diagram and drops the rest', () => {
    const css = '#d .a, #d > .b { fill: red; } #d { color: red; } .c, #d .d { fill: red; } #dx .e { fill: red; } @font-face { font-family: x; src: url(x.woff); } :root { --x: 1; }';
    const out = scopedCss(css, '#d');
    expect(out).toContain('#d .a');
    expect(out).toContain('#d {');
    expect(out).not.toContain('.c');
    expect(out).not.toContain('#dx');
    expect(out).not.toContain('font-face');
    expect(out).not.toContain(':root');
  });
});

describe('colours', () => {
  it('reads colours as the browser computes them', () => {
    expect(toHex('rgb(253, 253, 252)')).toBe('#fdfdfc');
    expect(toHex('rgba(23, 23, 26, 1)')).toBe('#17171a');
    expect(toHex('rgb(23 23 26 / 0.5)')).toBe('#17171a');
    expect(toHex('color(srgb 1 0.5 0)')).toBe('#ff8000');
    expect(toHex('#0D6E6E')).toBe('#0d6e6e');
    expect(toHex('light-dark(#fff, #000)')).toBeNull();
  });

  it('mixes a colour into the background', () => {
    expect(mix('#ffffff', '#000000', 0.5)).toBe('#808080');
    expect(mix('#0d6e6e', '#fdfdfc', 1)).toBe('#0d6e6e');
  });

  it('draws in the page tokens, dark on a dark background', () => {
    const light = {
      bg: '#ffffff', 'bg-raised': '#ffffff', 'bg-code': '#f7f6f3', border: '#e6e5e3', 'border-strong': '#84837e',
      text: '#2c2c2b', 'text-muted': '#5f5e59', accent: '#0d6e6e', danger: '#a33a2a', 'danger-bg': '#fbecea',
      warn: '#8a6410', 'warn-bg': '#fdf3e0', success: '#197532', 'code-keyword': '#7a3e9d', 'code-number': '#a35a00',
      'code-string': '#1e6b3a',
    };
    const l = themeVariables(light, 'system-ui');
    expect(l.dark).toBe(false);
    expect(l.vars.primaryColor).toBe('#ffffff');
    expect(l.vars.primaryTextColor).toBe('#2c2c2b');
    expect(l.vars.lineColor).toBe('#5f5e59');
    expect(l.vars.fontFamily).toBe('system-ui');
    expect(themeVariables({ ...light, bg: '#191919' }, 'system-ui').dark).toBe(true);
  });
});

describe('full size', () => {
  it('opens as wide as the window, up to half as large again as drawn', () => {
    expect(fitScale(2000, 1000)).toBe(0.5);
    expect(fitScale(400, 1000)).toBe(1.5);
    expect(fitScale(0, 1000)).toBe(1);
  });

  it('zooms in steps', () => {
    expect(stepZoom(1, 1)).toBe(1.25);
    expect(stepZoom(1, -1)).toBe(0.9);
    expect(stepZoom(0.62, 1)).toBe(0.67);
    expect(stepZoom(0.62, -1)).toBe(0.5);
    expect(stepZoom(3, 1)).toBe(3);
    expect(stepZoom(0.25, -1)).toBe(0.25);
  });
});

describe('errorLine', () => {
  it('says where, on one line', () => {
    expect(errorLine(new Error('No diagram type detected matching given configuration for text: nonsense'))).toBe(
      'No diagram type detected matching given configuration for text: nonsense',
    );
    expect(errorLine(new Error("Parse error on line 2:\n...\nExpecting 'AMP', got 'NODE_STRING'"))).toBe('Parse error on line 2');
    expect(errorLine('')).toBe('This diagram could not be drawn.');
    expect(errorLine(new Error('x'.repeat(500))).length).toBe(200);
  });
});
