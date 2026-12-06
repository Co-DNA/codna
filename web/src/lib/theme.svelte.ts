/** The theme choice: light, dark, or follow the operating system.
 *
 * The choice lives in localStorage and is applied as data-theme on <html>;
 * app.html applies it again before first paint so a dark page never flashes
 * light. Tokens in app.css use light-dark(), so switching is one attribute. */
export type Theme = 'light' | 'dark' | 'system';

const KEY = 'codna.theme';

function read(): Theme {
  try {
    const v = localStorage.getItem(KEY);
    return v === 'light' || v === 'dark' ? v : 'system';
  } catch {
    return 'system';
  }
}

function apply(t: Theme) {
  const root = document.documentElement;
  if (t === 'system') root.removeAttribute('data-theme');
  else root.dataset.theme = t;
  const dark = t === 'dark' || (t === 'system' && matchMedia('(prefers-color-scheme: dark)').matches);
  document.querySelector('meta[name="theme-color"]')?.setAttribute('content', dark ? '#191919' : '#ffffff');
}

class ThemeStore {
  current = $state<Theme>(read());

  set(next: Theme) {
    this.current = next;
    try {
      if (next === 'system') localStorage.removeItem(KEY);
      else localStorage.setItem(KEY, next);
    } catch {
      // Private mode or a full store: the choice lasts for this page only.
    }
    apply(next);
  }
}

export const theme = new ThemeStore();

// Another tab changed it: follow, so two windows never disagree.
if (typeof window !== 'undefined') {
  addEventListener('storage', (e) => {
    if (e.key === KEY) {
      theme.current = read();
      apply(theme.current);
    }
  });
}
