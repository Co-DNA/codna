// Package web carries the built UI so a CoDNA binary serves it without any
// runtime dependency on Node.
//
// The Go file lives beside the JavaScript because go:embed can only reach
// files in its own directory or below. `npm run build` writes into build/,
// which is what gets embedded at compile time.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

// The .gitkeep in build/ is committed so this directive always has something
// to match. Without it, `go build` fails on a clean checkout where the UI has
// never been built -- which would make the Go side unbuildable without Node,
// exactly the coupling embedding is meant to avoid.
//
//go:embed all:build
var files embed.FS

// Assets returns the built UI, and whether it was actually built.
func Assets() (fs.FS, bool) {
	sub, err := fs.Sub(files, "build")
	if err != nil {
		return nil, false
	}
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return nil, false
	}
	return sub, true
}

// Handler serves the UI, falling back to index.html for unknown paths.
//
// That fallback is what makes client-side routing work: a browser asked to
// load /d/wiki:codna/overview directly must receive the app, not a 404, and
// the router then resolves the path.
//
// It must not apply to assets. A missing script answered with HTML gives the
// browser a MIME-type error rather than a 404, and hides a broken deploy
// behind a page that half-loads. So anything that looks like a file -- a
// hashed bundle, an image, a font -- 404s honestly.
//
// Every response carries the UI's Content-Security-Policy (csp.go).
func Handler() (http.Handler, bool) {
	assets, ok := Assets()
	if !ok {
		return nil, false
	}
	index, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return nil, false
	}
	return handler(assets, policy(index)), true
}

func handler(assets fs.FS, csp string) http.Handler {
	fileServer := http.FileServer(http.FS(assets))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", csp)
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}

		if f, err := assets.Open(path); err == nil {
			info, statErr := f.Stat()
			_ = f.Close()
			if statErr == nil && !info.IsDir() {
				// Hashed build assets are immutable; index.html must not be
				// cached or a deploy leaves browsers on the previous app.
				if strings.HasPrefix(path, "_app/immutable/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		if looksLikeAsset(path) {
			http.NotFound(w, r)
			return
		}

		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		w.Header().Set("Cache-Control", "no-cache")
		fileServer.ServeHTTP(w, r2)
	})
}

// looksLikeAsset reports whether a path names a file rather than an app route.
//
// Two signals: it lives under the build output directory, or its last segment
// has an extension. Document addresses contain dots only inside a slug, which
// slugification does not produce, so this does not swallow real routes.
func looksLikeAsset(path string) bool {
	if strings.HasPrefix(path, "_app/") {
		return true
	}
	last := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		last = path[i+1:]
	}
	return strings.Contains(last, ".")
}
