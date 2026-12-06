/// <reference types="vitest/config" />
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';
import { thirdPartyNotices } from './notices.js';

export default defineConfig({
  // thirdPartyNotices keeps static/licenses/third-party-web.txt in step with
  // what the bundle is built from; see notices.js.
  plugins: [sveltekit(), thirdPartyNotices()],
  // Licence comments (/*! ... */) stay in the built CSS and JS, so the
  // notices of what is copied in, such as Lucide's on the callout icons in
  // app.css, travel with every copy served.
  esbuild: { legalComments: 'inline' },
  server: {
    // During development the UI runs on Vite and proxies to the Go server, so
    // cookies are same-origin and there is no CORS to configure. In
    // production Go serves both and the proxy is irrelevant.
    proxy: {
      '/api': { target: 'http://localhost:8080', changeOrigin: true },
    },
  },
  // Unit tests for what is pure logic: the editor's decorations, click
  // mapping and formatting, and the renderer. Behaviour in a real browser is
  // the Playwright suite's (e2e/).
  test: {
    include: ['src/**/*.test.ts'],
    environment: 'happy-dom',
  },
});
