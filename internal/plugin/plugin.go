// Package plugin serves CoDNA's plugin for Claude Code (docs/adr/0062): the
// connection, what a session is told when it starts, and a note of each
// session when it ends.
//
// Every instance serves its own copy, with its address filled in, so a person
// installs it with two commands from the Connect page and types nothing. The
// copy is a marketplace of one plugin: a small JSON file that names a zip and
// its hash, both served here to anyone. Neither holds a secret. The plugin
// has no token; what it sends goes through Claude Code's own connection,
// signed in as the person.
package plugin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"
)

//go:embed all:claudecode
var files embed.FS

const (
	// MarketplacePath is the marketplace file a person adds in Claude Code.
	MarketplacePath = "/plugin/marketplace.json"
	// ArchivePath is the plugin itself, as a zip.
	ArchivePath = "/plugin/claude-code.zip"
	// root is where the plugin's files are in this package.
	root = "claudecode"
	// manifest is the plugin's own description of itself, within root.
	manifest = ".claude-plugin/plugin.json"
)

// zipTime is every file's time in the zip. It is fixed so the same build
// makes the same zip, and so the same hash, each time it starts: Claude Code
// takes a new hash for a new version of the plugin.
var zipTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// Plugin is one instance's copy of the plugin, made once at start.
type Plugin struct {
	// Name is the plugin's name and its marketplace's: codna, or codna-acme
	// where the instance says whose it is, so a person with two CoDNAs has
	// two plugins.
	Name string
	// MarketplaceURL is what `claude plugin marketplace add` is given.
	MarketplaceURL string

	archive     []byte
	sum         string
	marketplace []byte
}

// Name is what the plugin is called for an organisation: codna-<its name in
// lower-case letters, digits and hyphens>, or codna when it has no name that
// can be written so.
func Name(org string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(org) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
			continue
		}
		if b.Len() > 0 && !dash {
			b.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
	}
	if slug == "" || slug == "codna" {
		return "codna"
	}
	return "codna-" + slug
}

// New makes the plugin for the instance at publicURL, which belongs to org.
// It answers nil when the address is not https: Claude Code takes a plugin's
// zip from nowhere else, so there is nothing to offer.
func New(publicURL, org string) (*Plugin, error) {
	base := strings.TrimRight(publicURL, "/")
	if u, err := url.Parse(base); err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, nil
	}
	p := &Plugin{Name: Name(org), MarketplaceURL: base + MarketplacePath}

	archive, err := build(p.Name, base)
	if err != nil {
		return nil, err
	}
	p.archive = archive
	sum := sha256.Sum256(archive)
	p.sum = hex.EncodeToString(sum[:])

	owner := org
	if owner == "" {
		owner = "CoDNA"
	}
	p.marketplace, err = json.MarshalIndent(map[string]any{
		"name":  p.Name,
		"owner": map[string]any{"name": owner},
		"plugins": []any{map[string]any{
			"name":        p.Name,
			"description": "Connects Claude Code to " + owner + "'s CoDNA: each session starts knowing it is there, and ends with a short note of the session filed in raw, private to you.",
			"source": map[string]any{
				"source": "archive",
				"url":    base + ArchivePath,
				"sha256": p.sum,
			},
		}},
	}, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("plugin marketplace: %w", err)
	}
	return p, nil
}

// addressFile is where the zip says which instance it is for: one line, read
// by the plugin's scripts. A hook is given no option's default, so the
// address cannot reach them as an option.
const addressFile = "server"

// build zips the plugin's files, with its name and the instance's address
// written in: into the manifest, for the connection, and into a file of its
// own, for the scripts.
func build(name, base string) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(rel string, raw []byte) error {
		head := &zip.FileHeader{Name: rel, Method: zip.Deflate, Modified: zipTime}
		mode := fs.FileMode(0o644)
		if strings.HasSuffix(rel, ".sh") {
			mode = 0o755
		}
		head.SetMode(mode)
		w, err := zw.CreateHeader(head)
		if err != nil {
			return err
		}
		_, err = w.Write(raw)
		return err
	}
	err := fs.WalkDir(files, root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := files.ReadFile(path)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(path, root+"/")
		if rel == manifest {
			if raw, err = fill(raw, name, base); err != nil {
				return err
			}
		}
		return add(rel, raw)
	})
	if err == nil {
		err = add(addressFile, []byte(base+"\n"))
	}
	if err != nil {
		return nil, fmt.Errorf("plugin archive: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("plugin archive: %w", err)
	}
	return buf.Bytes(), nil
}

// fill writes the plugin's name and the address of the instance's MCP
// endpoint into the manifest, so whoever installs it is asked for neither.
func fill(raw []byte, name, base string) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("plugin manifest: %w", err)
	}
	m["name"] = name
	servers, _ := m["mcpServers"].(map[string]any)
	server, _ := servers["codna"].(map[string]any)
	if server == nil {
		return nil, fmt.Errorf("plugin manifest: no codna connection to fill in")
	}
	server["url"] = base + "/mcp"
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("plugin manifest: %w", err)
	}
	return append(out, '\n'), nil
}

// Register serves the marketplace file and the zip. Both are public: they
// are how someone who has not connected yet gets the means to.
func (p *Plugin) Register(mux *http.ServeMux) {
	serve := func(contentType string, body []byte) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			// Asked afresh each time: a release changes both at once, and
			// the hash in one must be the hash of the other.
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("ETag", `"`+p.sum+`"`)
			_, _ = w.Write(body)
		}
	}
	mux.HandleFunc("GET "+MarketplacePath, serve("application/json", p.marketplace))
	mux.HandleFunc("GET "+ArchivePath, serve("application/zip", p.archive))
}

// InstallCommand is what installs the plugin once its marketplace is added.
func (p *Plugin) InstallCommand() string {
	return "claude plugin install " + p.Name + "@" + p.Name
}
