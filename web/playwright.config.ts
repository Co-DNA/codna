import { defineConfig, devices } from '@playwright/test';

/** End-to-end tests against a running CoDNA.
 *
 * These drive the real binary serving the real UI against real Postgres and
 * Typesense, because the failures worth catching here -- a broken effect, a
 * form that never submits, a layout that collapses -- are invisible to
 * svelte-check and to every test that does not render.
 *
 *   make up && make release && ./bin/codna serve
 *   cd web && npx playwright test
 */
export default defineConfig({
  testDir: './e2e',
  timeout: 20_000,
  expect: { timeout: 5_000 },
  fullyParallel: false,
  workers: 1,
  reporter: [['list']],
  use: {
    baseURL: process.env.CODNA_URL ?? 'http://127.0.0.1:8080',
    screenshot: 'only-on-failure',
    trace: 'retain-on-failure',
    // The specs are about what a page does, not how it moves: with less
    // motion asked for, a navigation starts no transition and nothing is
    // measured or clicked on its way. motion.spec.ts turns motion back on.
    contextOptions: { reducedMotion: 'reduce' },
  },
  projects: [{ name: 'chromium', use: { ...devices['Desktop Chrome'] } }],
});
