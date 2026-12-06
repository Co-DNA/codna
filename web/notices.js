// Writes static/licenses/third-party-web.txt: the licence texts of every npm
// package whose code is in the built web UI.
//
// MIT, BSD, ISC and Apache-2.0 all ask that their notice travel with copies,
// and the bundle a browser downloads is a copy. Which packages are in it is
// the bundler's to say, not package.json's: Svelte is a devDependency and its
// runtime ships, while most of what a dependency installs never does. So this
// is a build plugin: it reads the list off the finished client bundle.
//
// The file is committed. A build that changes it leaves a diff to commit, and
// CI fails on that diff, so a build from any commit CI passed serves a file
// that matches its bundle. The server's Go modules are in third-party-go.txt
// (internal/tools/notices).
import fs from 'node:fs';
import path from 'node:path';

const OUTPUT = 'static/licenses/third-party-web.txt';

// The files a project keeps its terms in: LICENSE, LICENCE.md, COPYING,
// NOTICE, LICENSE-MIT and the like, but not code named after one.
const NOTICE = /^(licen[sc]es?|copying|notice|unlicense|copyright|patents|authors)([-_.][a-z0-9._-]+)?$/i;
const NOT_TEXT = /\.(js|cjs|mjs|ts|json|ya?ml|html|css|map)$/i;

const RULE = '='.repeat(80);

/**
 * @typedef {{ name: string, text: string }} NoticeFile
 * @typedef {{ name: string, version: string, declared: string, source: string, files: NoticeFile[] }} Package
 */

/** @returns {import('vite').Plugin} */
export function thirdPartyNotices() {
  /** @type {Set<string>} */
  const dirs = new Set();
  let root = process.cwd();
  let client = false;
  return {
    name: 'codna-third-party-notices',
    apply: 'build',
    configResolved(config) {
      root = config.root;
      // SvelteKit builds twice. Only the client build reaches a browser.
      client = !config.build.ssr;
    },
    generateBundle(_options, bundle) {
      if (!client) return;
      for (const chunk of Object.values(bundle)) {
        if (chunk.type !== 'chunk') continue;
        for (const id of Object.keys(chunk.modules)) {
          const dir = packageDir(id);
          if (dir) dirs.add(dir);
        }
      }
    },
    closeBundle() {
      if (!client || dirs.size === 0) return;
      const text = render([...dirs].map(read));
      const file = path.join(root, OUTPUT);
      const before = fs.existsSync(file) ? fs.readFileSync(file, 'utf8') : '';
      if (before !== text) {
        fs.writeFileSync(file, text);
        this.warn(`${OUTPUT} changed: what the bundle is built from is not what it was. Commit the file, and build again so the build carries it.`);
      }
    },
  };
}

/**
 * The package a bundled module belongs to, as a directory, or '' for our own code.
 * @param {string} id
 */
function packageDir(id) {
  const file = id.replace(/^\0+/, '').split('?')[0].split(path.sep).join('/');
  const at = file.lastIndexOf('/node_modules/');
  if (at < 0) return '';
  const parts = file.slice(at + '/node_modules/'.length).split('/');
  const name = parts[0].startsWith('@') ? parts.slice(0, 2).join('/') : parts[0];
  return file.slice(0, at + '/node_modules/'.length) + name;
}

/**
 * @param {string} dir
 * @returns {Package}
 */
function read(dir) {
  const pkg = JSON.parse(fs.readFileSync(path.join(dir, 'package.json'), 'utf8'));
  const files = fs
    .readdirSync(dir, { withFileTypes: true })
    .filter((e) => e.isFile() && NOTICE.test(e.name) && !NOT_TEXT.test(e.name))
    .map((e) => ({ name: e.name, text: clean(fs.readFileSync(path.join(dir, e.name), 'utf8')) }))
    .sort((a, b) => (a.name < b.name ? -1 : 1));
  // Some write an expression in brackets, "(MPL-2.0 OR Apache-2.0)"; label() adds its own.
  const declared = (typeof pkg.license === 'string' ? pkg.license : (pkg.license?.type ?? '')).replace(/^\((.*)\)$/, '$1');
  let source = typeof pkg.repository === 'string' ? pkg.repository : (pkg.repository?.url ?? pkg.homepage ?? '');
  source = source.replace(/^git\+/, '').replace(/\.git$/, '');
  return { name: pkg.name, version: pkg.version, declared, source, files };
}

/**
 * The same text on every machine: Unix line endings, no trailing spaces, no blank lines at either end.
 * @param {string} raw
 */
function clean(raw) {
  return raw
    .replace(/\r\n/g, '\n')
    .split('\n')
    .map((l) => l.replace(/[ \t\r]+$/, ''))
    .join('\n')
    .replace(/^\n+|\n+$/g, '');
}

/** @param {Package} p */
function label(p) {
  return `${p.name} ${p.version}` + (p.declared ? ` (${p.declared})` : '');
}

/** @param {Package[]} packages */
function render(packages) {
  packages.sort((a, b) => (label(a) < label(b) ? -1 : label(a) > label(b) ? 1 : 0));

  // Each distinct set of texts once, under the packages that share it.
  /** @type {Map<string, {names: string[], pkg: Package}>} */
  const groups = new Map();
  for (const p of packages) {
    // A package that ships no licence file stands alone, with what it declares.
    const key = p.files.length ? JSON.stringify(p.files) : `none:${label(p)}`;
    const g = groups.get(key) ?? { names: [], pkg: p };
    g.names.push(label(p));
    groups.set(key, g);
  }

  let out = 'Third-party software in CoDNA: the web UI\n\n';
  out += 'The web UI a browser downloads is built from the npm packages below: the ones\n';
  out += 'whose code is in the bundle, read off the bundle itself. Each is listed with the\n';
  out += 'version built in, the licence its package.json declares, and the licence and\n';
  out += 'notice files the package carries, word for word. Where a package offers a\n';
  out += 'choice of licences, NOTICE says which CoDNA takes. The server\'s Go modules are\n';
  out += 'in third-party-go.txt, beside this file; the typefaces and icons have their own\n';
  out += 'files here too.\n\n';
  out += 'Generated by `make notices` (the web build writes it); do not edit by hand.\n\n';
  out += `${packages.length} packages:\n\n`;
  for (const p of packages) out += `  ${label(p)}\n`;
  for (const g of groups.values()) {
    out += `\n${RULE}\n${g.names.join('\n')}\n${RULE}\n`;
    if (g.pkg.files.length === 0) {
      out += `\nThe package carries no licence file. Its package.json declares: ${g.pkg.declared || 'nothing'}.\n`;
      if (g.pkg.source) out += `Source: ${g.pkg.source}\n`;
      continue;
    }
    for (const f of g.pkg.files) out += `\n--- ${f.name} ---\n\n${f.text}\n`;
  }
  return out;
}
