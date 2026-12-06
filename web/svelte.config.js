import adapter from '@sveltejs/adapter-static';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';

/** @type {import('@sveltejs/kit').Config} */
export default {
  preprocess: vitePreprocess(),
  kit: {
    // A single-page app: Go serves the built files and every unknown path
    // falls back to index.html, which lets the client router take over.
    // CoDNA's server is the API, not a renderer.
    adapter: adapter({ fallback: 'index.html', strict: false }),
    alias: { $lib: 'src/lib' },
  },
};
