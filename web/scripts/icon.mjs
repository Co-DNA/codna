// Renders static/favicon.svg to static/apple-touch-icon.png at 180px, with
// the light colours (iOS ignores media queries in the PNG). Run once when the
// mark changes: node scripts/icon.mjs
import { chromium } from '@playwright/test';
import { readFileSync } from 'node:fs';

const svg = readFileSync(new URL('../static/favicon.svg', import.meta.url), 'utf8')
  .replace(/@media\(prefers-color-scheme:dark\)\{[^}]*\}\}/, '');
const browser = await chromium.launch();
const page = await browser.newPage({ viewport: { width: 180, height: 180 }, deviceScaleFactor: 1 });
await page.setContent(`<html><body style="margin:0;background:#0d6e6e">${svg.replace('<svg ', '<svg width="180" height="180" ')}</body></html>`);
await page.screenshot({ path: new URL('../static/apple-touch-icon.png', import.meta.url).pathname, clip: { x: 0, y: 0, width: 180, height: 180 } });
await browser.close();
console.log('wrote static/apple-touch-icon.png');
