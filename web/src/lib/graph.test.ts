import { describe, expect, it } from 'vitest';
import { counted, find, graphHref, groupsOf, layoutTree, mostLinked, mostRead, neighbours, shape, weight } from './graph';
import type { GraphData } from './types';

const node = (id: string, title = id, space = 'wiki', depth = 0) => ({ id, address: `${space}:g/${id}`, title, depth });
const edge = (source: string, target: string, state: 'resolved' | 'stale_text' = 'resolved') => ({ source, target, state });

const data: GraphData = {
  nodes: [node('hub', 'Hub'), node('a', 'Alpha'), node('b', 'Beta', 'raw'), node('lonely', 'Lonely', 'output')],
  edges: [edge('a', 'hub'), edge('hub', 'a'), edge('b', 'hub', 'stale_text'), edge('b', 'gone'), edge('a', 'a')],
  total: 9,
};

describe('shape', () => {
  const g = shape(data);

  it('keeps each page with its space and the pages it is joined to', () => {
    const hub = g.byId.get('hub')!;
    expect(hub.to).toEqual(['a']);
    expect(hub.from.sort()).toEqual(['a', 'b']);
    expect(g.byId.get('b')!.space).toBe('raw');
    expect(g.byId.get('lonely')!.space).toBe('output');
  });

  it('counts a page linked both ways once', () => {
    expect(g.byId.get('hub')!.links).toBe(2);
    expect(g.byId.get('a')!.links).toBe(1);
    expect(g.byId.get('lonely')!.links).toBe(0);
    expect([...neighbours(g.byId.get('hub')!)].sort()).toEqual(['a', 'b']);
  });

  it('drops a link to a page that was not sent, and a page to itself', () => {
    expect(g.links.map((l) => `${l.source}>${l.target}`)).toEqual(['a>hub', 'hub>a', 'b>hub']);
  });

  it('marks a link whose page has moved', () => {
    expect(g.links.filter((l) => l.moved).map((l) => l.source)).toEqual(['b']);
  });

  it('says how many pages there were, never fewer than it holds', () => {
    expect(g.total).toBe(9);
    expect(shape({ ...data, total: 0 }).total).toBe(4);
  });
});

describe('weight', () => {
  it('grows with links, ever more slowly', () => {
    expect(weight(0)).toBe(1);
    expect(weight(4)).toBeGreaterThan(weight(1));
    expect(weight(400) / weight(100)).toBeLessThan(2.1);
    expect(weight(-3)).toBe(1);
  });
});

describe('mostLinked', () => {
  it('lists linked pages, the most first, and leaves out the unlinked', () => {
    expect(mostLinked(shape(data).pages, 10).map((p) => p.id)).toEqual(['hub', 'a', 'b']);
    expect(mostLinked(shape(data).pages, 1).map((p) => p.id)).toEqual(['hub']);
  });
});

describe('find', () => {
  const pages = shape({
    nodes: [node('1', 'Deploy runbook'), node('2', 'Runbook index'), node('3', 'How we deploy')],
    edges: [],
    total: 3,
  }).pages;

  it('finds by every word, in the title or the address', () => {
    expect(find(pages, 'runbook', 10).map((p) => p.id).sort()).toEqual(['1', '2']);
    expect(find(pages, 'deploy runbook', 10).map((p) => p.id)).toEqual(['1']);
    expect(find(pages, 'wiki:g/3', 10).map((p) => p.id)).toEqual(['3']);
  });

  it('puts a title that starts with the query first', () => {
    expect(find(pages, 'run', 10).map((p) => p.id)).toEqual(['2', '1']);
  });

  it('finds nothing for nothing', () => {
    expect(find(pages, '  ', 10)).toEqual([]);
  });
});

describe('words and addresses', () => {
  it('counts with the right noun', () => {
    expect(counted(1, 'page', 'pages')).toBe('1 page');
    expect(counted(2000, 'page', 'pages')).toBe('2,000 pages');
  });

  it('addresses the graph of everything and around a page', () => {
    expect(graphHref()).toBe('/graph');
    expect(graphHref('wiki:eng/deploy')).toBe('/graph?around=wiki%3Aeng%2Fdeploy');
    expect(graphHref('wiki:eng/deploy', 3)).toBe('/graph?around=wiki%3Aeng%2Fdeploy&depth=3');
    expect(graphHref(undefined, undefined, 'links')).toBe('/graph');
    expect(graphHref(undefined, undefined, 'tree')).toBe('/graph?view=tree');
  });
});

describe('reads and folders', () => {
  const g = shape({
    nodes: [
      { id: 'a', address: 'wiki:eng/runbooks/deploy', title: 'Deploy', depth: 0, reads: 40 },
      { id: 'b', address: 'wiki:eng/onboarding', title: 'Onboarding', depth: 0, reads: 3 },
      { id: 'c', address: 'wiki:welcome', title: 'Welcome', depth: 0 },
    ],
    edges: [],
    total: 3,
  });

  it('keeps how often a page was read, nought when the server did not say', () => {
    expect(g.pages.map((p) => p.reads)).toEqual([40, 3, 0]);
    expect(mostRead(g.pages, 10).map((p) => p.id)).toEqual(['a', 'b']);
  });

  it('knows the folders a page sits in, outermost first', () => {
    expect(g.byId.get('a')!.folders).toEqual(['eng', 'runbooks']);
    expect(g.byId.get('c')!.folders).toEqual([]);
  });
});

describe('groupsOf', () => {
  it('gives the top folders a colour each, the biggest first, and none past the eighth', () => {
    const nodes: GraphData['nodes'] = [];
    for (let f = 0; f < 10; f++) for (let i = 0; i <= f; i++) nodes.push({ id: `${f}-${i}`, address: `wiki:f${f}/sub/p${i}`, title: 'P', depth: 0 });
    nodes.push({ id: 'top', address: 'wiki:welcome', title: 'Welcome', depth: 0 });
    const groups = groupsOf(shape({ nodes, edges: [], total: nodes.length }).pages);
    expect(groups.map((g) => g.name).slice(0, 3)).toEqual(['f9', 'f8', 'f7']);
    expect(groups[0].count).toBe(10);
    expect(new Set(groups.slice(0, 8).map((g) => g.colour)).size).toBe(8);
    expect(groups[8].colour).toBeUndefined();
    expect(groups.length).toBe(10);
  });
});

describe('layoutTree', () => {
  const nodes: GraphData['nodes'] = [];
  for (const folder of ['eng/runbooks', 'eng/onboarding', 'ops', 'sales/playbooks', '']) {
    for (let i = 0; i < 6; i++) nodes.push({ id: `${folder || 'top'}-${i}`, address: `wiki:${folder ? `${folder}/` : ''}page-${i}`, title: `P${i}`, depth: 0 });
  }
  const pages = shape({ nodes, edges: [], total: nodes.length }).pages;
  const tree = layoutTree(pages);
  const far = (a: number[], b: number[]) => Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2]);

  it('gives every page a leaf above the ground, at the end of a fibre from the ground', () => {
    for (const p of pages) {
      const leaf = tree.leaves.get(p.id)!;
      const fibre = tree.fibres.get(p.id)!;
      expect(leaf[1]).toBeGreaterThan(tree.ground);
      expect(fibre[0][1]).toBe(tree.ground);
      expect(fibre[fibre.length - 1]).toEqual(leaf);
      expect(leaf.every(Number.isFinite)).toBe(true);
    }
  });

  it('makes a branch of every folder, and tells the top ones apart', () => {
    expect(tree.folders.map((f) => f.path).sort()).toEqual(['eng', 'eng/onboarding', 'eng/runbooks', 'ops', 'sales', 'sales/playbooks']);
    expect(tree.branches).toBe(3);
    const eng = tree.folders.find((f) => f.path === 'eng')!;
    expect(eng.count).toBe(12);
    expect(tree.folders.find((f) => f.path === 'eng/runbooks')!.branch).toBe(eng.branch);
    expect(tree.branchOf.get('eng/runbooks-0')).toBe(eng.branch);
    expect(tree.branchOf.get('top-0')).toBe(-1);
  });

  it('runs a fibre through each folder its page is in', () => {
    // ground, four up the trunk, a point a folder, the leaf
    expect(tree.fibres.get('eng/runbooks-0')!.length).toBe(5 + 2 + 1);
    expect(tree.fibres.get('ops-0')!.length).toBe(5 + 1 + 1);
    expect(tree.fibres.get('top-0')!.length).toBe(5 + 1);
  });

  it('keeps a folder\'s pages together and apart from another folder\'s', () => {
    const own = far(tree.leaves.get('ops-0')!, tree.leaves.get('ops-1')!);
    const other = far(tree.leaves.get('ops-0')!, tree.leaves.get('sales/playbooks-0')!);
    expect(own).toBeLessThan(other);
  });

  it('is the same tree for the same wiki', () => {
    const again = layoutTree(shape({ nodes: [...nodes].reverse(), edges: [], total: nodes.length }).pages);
    for (const p of pages) expect(again.leaves.get(p.id)).toEqual(tree.leaves.get(p.id));
  });

  it('draws one page, and none', () => {
    expect(layoutTree(pages.slice(0, 1)).leaves.size).toBe(1);
    expect(layoutTree([]).leaves.size).toBe(0);
  });
});
