// A pure SPA: there is no Node server rendering these pages, only Go serving
// static files. Prerendering is off because every page needs a session.
export const ssr = false;
export const prerender = false;
export const trailingSlash = 'never';
