package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"strings"

	"golang.org/x/net/html"
)

// The UI's Content-Security-Policy, as SECURITY.md explains it. A page shows
// whatever its author, an agent or an import put in it, so the policy is what
// keeps markdown that slipped past the sanitiser from running as the reader.
//
// Scripts are the build's own: files from this origin, and the two inline
// scripts index.html carries (the theme, set before first paint, and
// SvelteKit's boot), allowed by their hashes. Styles may be inline because
// mermaid draws diagrams as SVG with a <style> of its own and sets style
// attributes, and Svelte writes style attributes too. Images may come from any
// https: address or a data: URL, because a page's markdown may show a picture
// that lives elsewhere; everything else -- the API, live updates, page files,
// recordings -- is this origin. Audio and video are this origin's too, said
// outright rather than left to default-src: a recording's player and a page
// read aloud play from the API's own addresses, never from a blob: or data:
// URL a script made (docs/adr/0054).
//
// The policy is computed from the index.html built into the binary, and sent
// with it, so a rebuild that changes either inline script cannot leave the
// two disagreeing.
var policyDirectives = []string{
	"default-src 'self'",
	"script-src 'self'", // the inline scripts' hashes are added here
	"style-src 'self' 'unsafe-inline'",
	"img-src 'self' data: https:",
	"media-src 'self'",
	"object-src 'none'",
	"base-uri 'none'",
	"form-action 'self'",
	"frame-ancestors 'none'",
}

// policy returns the Content-Security-Policy for a UI whose page is index.
func policy(index []byte) string {
	directives := append([]string(nil), policyDirectives...)
	for i, d := range directives {
		if strings.HasPrefix(d, "script-src ") {
			for _, h := range inlineScriptHashes(index) {
				directives[i] += " 'sha256-" + h + "'"
			}
		}
	}
	return strings.Join(directives, "; ")
}

// inlineScriptHashes returns the base64 SHA-256 of each inline script in an
// HTML page, which is what a browser compares a policy's hash against: the
// script's text exactly as written, line breaks normalised to \n as the
// parser does, entities left alone.
func inlineScriptHashes(page []byte) []string {
	var hashes []string
	z := html.NewTokenizer(bytes.NewReader(page))
	inline := false
	for {
		switch z.Next() {
		case html.ErrorToken: // io.EOF, for a page that parses
			return hashes
		case html.StartTagToken:
			name, hasAttr := z.TagName()
			inline = string(name) == "script" && !hasSrc(z, hasAttr)
		case html.TextToken:
			if inline {
				sum := sha256.Sum256(z.Text())
				hashes = append(hashes, base64.StdEncoding.EncodeToString(sum[:]))
			}
			inline = false
		default:
			inline = false
		}
	}
}

func hasSrc(z *html.Tokenizer, more bool) bool {
	for more {
		var key []byte
		key, _, more = z.TagAttr()
		if string(key) == "src" {
			return true
		}
	}
	return false
}
