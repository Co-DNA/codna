import { describe, expect, it } from 'vitest';
import { fileUrl, parseAddress, resolveFileHref, validFileName } from './address';

// Mirrors internal/domain/files_test.go: the browser must resolve a page's
// link to a file exactly as the server does.
describe('a page file href', () => {
  const page = parseAddress('wiki:engineering/onboarding')!;
  const ref = (address: string, name: string) => ({ page: parseAddress(address)!, name });

  it('resolves from the page folder', () => {
    expect(resolveFileHref(page, 'onboarding.files/diagram.png')).toEqual(ref('wiki:engineering/onboarding', 'diagram.png'));
    expect(resolveFileHref(page, './onboarding.files/diagram.png#top')).toEqual(ref('wiki:engineering/onboarding', 'diagram.png'));
    expect(resolveFileHref(page, '../ops/deploy.files/flow.webp')).toEqual(ref('wiki:ops/deploy', 'flow.webp'));
    expect(resolveFileHref(page, '/raw/2026/10/scan.files/page-1.pdf')).toEqual(ref('raw:2026/10/scan', 'page-1.pdf'));
    expect(resolveFileHref(page, 'onboarding.files/%E1%83%A1.png')).toEqual(ref('wiki:engineering/onboarding', 'ს.png'));
  });

  it('names nothing for anything else', () => {
    for (const href of ['onboarding.md', 'diagram.png', 'img/diagram.png', '.files/x.png', 'onboarding.files/',
      'onboarding.files/.hidden.png', 'https://example.com/a.files/x.png', '//example.com/a.files/x.png',
      '../../../x.files/y.png', '/notaspace/x.files/y.png']) {
      expect(resolveFileHref(page, href), href).toBeNull();
    }
  });

  it('is served at its export path, escaped', () => {
    expect(fileUrl(ref('wiki:engineering/onboarding', 'diagram.png'))).toBe('/api/files/wiki/engineering/onboarding.files/diagram.png');
    expect(fileUrl(ref('wiki:ცოდნა', 'ს.png'))).toBe('/api/files/wiki/%E1%83%AA%E1%83%9D%E1%83%93%E1%83%9C%E1%83%90.files/%E1%83%A1.png');
  });

  it('has the names the server gives', () => {
    expect(validFileName('screenshot-1.png')).toBe(true);
    for (const bad of ['', '.', '..', '.env', 'a/b.png', 'a b.png', 'a%20b.png', 'x(1).png']) expect(validFileName(bad), bad).toBe(false);
  });
});
