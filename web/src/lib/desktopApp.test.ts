import { describe, expect, it } from 'vitest';
import { DESKTOP_DOWNLOADS, detectOS } from './desktopApp';

describe('the desktop app download', () => {
  it('knows the system from the browser', () => {
    expect(detectOS({ userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 15_2) AppleWebKit/605.1.15', platform: 'MacIntel' })).toBe('mac');
    expect(detectOS({ userAgent: 'Mozilla/5.0 (Windows NT 10.0; Win64; x64)', platform: 'Win32' })).toBe('windows');
    expect(detectOS({ userAgent: 'Mozilla/5.0 (X11; Linux x86_64)', platform: 'Linux x86_64' })).toBe('linux');
    expect(detectOS({ userAgentData: { platform: 'Windows', mobile: false } })).toBe('windows');
  });

  it('offers nothing in particular to a phone or tablet', () => {
    expect(detectOS({ userAgent: 'Mozilla/5.0 (Linux; Android 15; Pixel 9) Mobile', platform: 'Linux armv8l' })).toBeNull();
    expect(detectOS({ userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)', platform: 'iPhone' })).toBeNull();
    expect(detectOS({ userAgentData: { platform: 'Android', mobile: true } })).toBeNull();
    expect(detectOS({ userAgent: 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)', platform: 'MacIntel', maxTouchPoints: 5 })).toBeNull();
    expect(detectOS({})).toBeNull();
  });

  it('has a download for every system, from codna.me', () => {
    for (const os of ['mac', 'windows', 'linux'] as const) {
      expect(DESKTOP_DOWNLOADS.some((d) => d.os === os)).toBe(true);
    }
    for (const d of DESKTOP_DOWNLOADS) expect(d.href.startsWith('https://codna.me/desktop/')).toBe(true);
  });
});
