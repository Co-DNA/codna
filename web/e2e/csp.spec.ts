import { createHash } from 'node:crypto';
import { expect, test } from './fixtures/test';

/* The UI's Content-Security-Policy (web/csp.go, SECURITY.md). Every test
 * already fails on a violation (fixtures/test.ts); these check the policy
 * itself, as the built app is served. */

function directives(policy: string): Map<string, string> {
  return new Map(policy.split(/;\s*/).map((d) => {
    const [name, ...value] = d.trim().split(/\s+/);
    return [name, value.join(' ')];
  }));
}

test.describe('Content-Security-Policy', () => {
  test('the app is served with a policy that names its own inline scripts', async ({ page }) => {
    for (const path of ['/', '/login', '/d/wiki:no/such/page']) {
      const res = await page.request.get(path);
      expect(res.status()).toBe(200);
      const policy = directives(res.headers()['content-security-policy'] ?? '');

      // Only scripts from here, and the inline ones by hash.
      const script = policy.get('script-src') ?? '';
      expect(script).not.toContain("'unsafe-inline'");
      expect(script).not.toContain("'unsafe-eval'");
      const html = await res.text();
      const inline = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)].map((m) => m[1]);
      // The theme, before first paint, and SvelteKit's boot.
      expect(inline).toHaveLength(2);
      for (const text of inline) {
        expect(script).toContain(`'sha256-${createHash('sha256').update(text).digest('base64')}'`);
      }

      expect(policy.get('object-src')).toBe("'none'");
      expect(policy.get('base-uri')).toBe("'none'");
      expect(policy.get('frame-ancestors')).toBe("'none'");
    }
  });

  test('the theme script runs under it, before the app does', async ({ page }) => {
    await page.addInitScript(() => localStorage.setItem('codna.theme', 'dark'));
    await page.goto('/login');
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark');
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  });
});
