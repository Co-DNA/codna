package plugin

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestThePluginIsNamedForItsOrganisation(t *testing.T) {
	for org, want := range map[string]string{
		"":                               "codna",
		"CoDNA":                          "codna",
		"Acme Corp":                      "codna-acme-corp",
		"Acme & Sons!":                   "codna-acme-sons",
		"ცოდნა":                          "codna",
		strings.Repeat("long name ", 10): "codna-long-name-long-name-long-name-long-name",
	} {
		if got := Name(org); got != want {
			t.Errorf("Name(%q) = %q, want %q", org, got, want)
		}
	}
}

// Claude Code takes a plugin's zip only over https, so an instance at any
// other address offers none.
func TestNoPluginWithoutHTTPS(t *testing.T) {
	for _, address := range []string{"http://localhost:8080", "", "codna.example.com"} {
		if p, err := New(address, "Acme"); p != nil || err != nil {
			t.Errorf("New(%q) = %v, %v; want no plugin and no error", address, p, err)
		}
	}
}

// The marketplace names one plugin, as a zip at this instance with its hash;
// the zip is the plugin with this instance's name and address filled in.
func TestTheMarketplaceNamesAZipThatIsThePlugin(t *testing.T) {
	p, err := New("https://acme.codna.me/", "Acme Corp")
	if err != nil || p == nil {
		t.Fatalf("New: %v, %v", p, err)
	}
	if p.Name != "codna-acme-corp" || p.MarketplaceURL != "https://acme.codna.me/plugin/marketplace.json" {
		t.Errorf("name %q, marketplace %q", p.Name, p.MarketplaceURL)
	}
	if got := p.InstallCommand(); got != "claude plugin install codna-acme-corp@codna-acme-corp" {
		t.Errorf("install command %q", got)
	}

	mux := http.NewServeMux()
	p.Register(mux)
	get := func(path string) (string, []byte) {
		res := httptest.NewRecorder()
		mux.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
		if res.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, res.Code)
		}
		body, _ := io.ReadAll(res.Body)
		return res.Header().Get("Content-Type"), body
	}

	kind, raw := get(MarketplacePath)
	var market struct {
		Name    string `json:"name"`
		Owner   struct{ Name string }
		Plugins []struct {
			Name    string         `json:"name"`
			Version string         `json:"version"`
			Source  map[string]any `json:"source"`
		}
	}
	if err := json.Unmarshal(raw, &market); err != nil || kind != "application/json" {
		t.Fatalf("marketplace: %v, %q:\n%s", err, kind, raw)
	}
	if market.Name != p.Name || market.Owner.Name != "Acme Corp" || len(market.Plugins) != 1 || market.Plugins[0].Name != p.Name {
		t.Fatalf("marketplace = %+v", market)
	}
	source := market.Plugins[0].Source
	if source["source"] != "archive" || source["url"] != "https://acme.codna.me/plugin/claude-code.zip" {
		t.Errorf("source = %v", source)
	}

	kind, archive := get(ArchivePath)
	sum := sha256.Sum256(archive)
	if kind != "application/zip" || source["sha256"] != hex.EncodeToString(sum[:]) {
		t.Errorf("the zip is %q with hash %x; the marketplace says %v", kind, sum, source["sha256"])
	}

	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]*zip.File{}
	for _, f := range zr.File {
		have[f.Name] = f
	}
	for _, want := range []string{
		".claude-plugin/plugin.json", "scripts/context.sh", "scripts/capture.sh",
		"scripts/note-prompt.md", "skills/log-session/SKILL.md", "README.md", "server",
	} {
		if have[want] == nil {
			t.Errorf("the zip lacks %s; it has %v", want, zr.File)
		}
	}
	for _, script := range []string{"scripts/context.sh", "scripts/capture.sh"} {
		if f := have[script]; f != nil && f.Mode()&0o111 == 0 {
			t.Errorf("%s cannot be run: mode %v", script, f.Mode())
		}
	}

	rc, err := have[".claude-plugin/plugin.json"].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	var manifest struct {
		Name       string `json:"name"`
		Version    string `json:"version"`
		UserConfig map[string]struct {
			Default   string `json:"default"`
			Sensitive bool   `json:"sensitive"`
		} `json:"userConfig"`
		MCPServers map[string]struct {
			Type    string            `json:"type"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
		Hooks map[string]any `json:"hooks"`
	}
	if err := json.NewDecoder(rc).Decode(&manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Name != p.Name {
		t.Errorf("manifest name %q", manifest.Name)
	}
	// The scripts read the instance's address from a file of its own.
	if f := have["server"]; f != nil {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		line, _ := io.ReadAll(rc)
		rc.Close()
		if string(line) != "https://acme.codna.me\n" {
			t.Errorf("the address file says %q", line)
		}
	}
	// No version anywhere: Claude Code then takes the zip's hash for one, so
	// every release that changes the plugin reaches the people who have it.
	if manifest.Version != "" || market.Plugins[0].Version != "" {
		t.Errorf("a version is set (%q, %q): a changed zip under the same version is never fetched", manifest.Version, market.Plugins[0].Version)
	}
	// The plugin holds no token: its connection signs in as the person.
	server := manifest.MCPServers["codna"]
	if server.Type != "http" || server.URL != "https://acme.codna.me/mcp" || len(server.Headers) != 0 {
		t.Errorf("connection = %+v", server)
	}
	for name, option := range manifest.UserConfig {
		if option.Sensitive {
			t.Errorf("option %s is a secret: the plugin keeps none", name)
		}
	}
	for _, event := range []string{"SessionStart", "UserPromptSubmit", "SessionEnd"} {
		if manifest.Hooks[event] == nil {
			t.Errorf("no %s hook", event)
		}
	}
}

// The same build makes the same zip each time it starts, so its hash, which
// Claude Code takes for the plugin's version, changes only with the plugin.
func TestTheZipIsTheSameEachTime(t *testing.T) {
	a, _ := New("https://acme.codna.me", "Acme")
	b, _ := New("https://acme.codna.me", "Acme")
	other, _ := New("https://other.codna.me", "Acme")
	if a.sum != b.sum {
		t.Errorf("two builds differ: %s, %s", a.sum, b.sum)
	}
	if a.sum == other.sum {
		t.Error("another instance's zip is the same: its address is not in it")
	}
}
