// CoDNA Desktop: the native app, and where each system's build is
// downloaded. The builds live on codna.me, under stable names that always
// hold the newest release, so this list never names a version.

export type DesktopOS = 'mac' | 'windows' | 'linux';

export type DesktopDownload = {
  os: DesktopOS;
  /** What the person picks: "macOS", "Windows"… */
  label: string;
  /** The kind of file, where a system has more than one: ".deb". */
  kind?: string;
  /** What the file is, in a few words. */
  detail: string;
  href: string;
};

export const DESKTOP_BASE = 'https://codna.me/desktop/';

/** Every download, the main one for each system first. */
export const DESKTOP_DOWNLOADS: DesktopDownload[] = [
  { os: 'mac', label: 'macOS', detail: 'Apple silicon, macOS 12 or later', href: DESKTOP_BASE + 'CoDNA.dmg' },
  { os: 'windows', label: 'Windows', detail: 'Installer, Windows 10 or later, 64-bit', href: DESKTOP_BASE + 'CoDNA-Setup.exe' },
  { os: 'linux', label: 'Linux', kind: '.deb', detail: 'For Ubuntu and Debian, 64-bit', href: DESKTOP_BASE + 'codna-desktop_amd64.deb' },
  { os: 'linux', label: 'Linux', kind: '.tar.gz', detail: 'Any distribution, 64-bit: unpack and run install.sh', href: DESKTOP_BASE + 'CoDNA-linux-x86_64.tar.gz' },
];

/** What detectOS reads: a slice of the browser's navigator. */
export type BrowserHints = {
  userAgent?: string;
  platform?: string;
  maxTouchPoints?: number;
  userAgentData?: { platform?: string; mobile?: boolean };
};

/** The system this browser runs on, or null for a phone, a tablet or one we
 *  can't tell: the page then offers every download alike. */
export function detectOS(nav: BrowserHints): DesktopOS | null {
  if (nav.userAgentData?.mobile) return null;
  const ua = nav.userAgent ?? '';
  const hint = `${nav.userAgentData?.platform ?? ''} ${nav.platform ?? ''} ${ua}`.toLowerCase();
  // Phones and tablets first: an Android phone says "Linux", and an iPad
  // says "Macintosh" but has a touch screen.
  if (/android|iphone|ipad|ipod|mobile/.test(hint)) return null;
  if (ua.includes('Macintosh') && (nav.maxTouchPoints ?? 0) > 1) return null;
  if (/mac/.test(hint)) return 'mac';
  if (/win/.test(hint)) return 'windows';
  if (/linux|x11|cros/.test(hint)) return 'linux';
  return null;
}
