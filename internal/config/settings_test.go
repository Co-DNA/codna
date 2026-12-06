package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/refdoc"
)

// Every setting described is read: by Load, or by a command that reads it
// itself through Value (the passwords, which a Config must never hold). Either
// way its former names are read with it. A setting parsed and never used is
// how retention once went unenforced for months.
func TestEverySettingIsRead(t *testing.T) {
	asked := map[string]bool{}
	_, _ = load(func(name string) string { asked[name] = true; return "" })

	commands := goSource(t, filepath.Join(refdoc.Root(t), "cmd"))
	for _, sec := range Sections {
		for _, s := range sec.Settings {
			if !asked[s.Name] && !strings.Contains(commands, `"`+s.Name+`"`) {
				t.Errorf("%s is described but nothing reads it", s.Name)
			}
		}
	}
}

// notSettings are names that look like settings and are not: variables of the
// tooling around CoDNA, which the binary never reads.
var notSettings = map[string]string{
	"CODNA_BIN":      "the binary deploy/dev/seed.sh runs",
	"CODNA_PORT":     "the host port compose.yaml publishes",
	"TYPESENSE_PORT": "the host port compose.yaml publishes",
}

var settingLike = regexp.MustCompile(`\b(?:CODNA|TYPESENSE)_[A-Z0-9_]*[A-Z0-9]\b|\bDATABASE_URL\b`)

// No code, doc or deployment file names a setting that does not exist. A
// misspelt or retired name in a Helm chart or a guide is silently ignored, and
// whoever copies it believes they configured something.
func TestNothingNamesASettingThatDoesNotExist(t *testing.T) {
	root := refdoc.Root(t)
	known := map[string]bool{}
	for _, sec := range Sections {
		for _, s := range sec.Settings {
			known[s.Name] = true
			for _, f := range s.Former {
				known[f] = true
			}
		}
	}
	var files []string
	for _, dir := range []string{"cmd", "internal", "docs", "deploy"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || strings.HasSuffix(path, "_test.go") {
				return err
			}
			files = append(files, path)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{".env.example", "compose.yaml", "README.md", "CONTRIBUTING.md"} {
		files = append(files, filepath.Join(root, name))
	}
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range settingLike.FindAllString(string(raw), -1) {
			if _, tooling := notSettings[name]; !known[name] && !tooling {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s names %s, which is not a setting", rel, name)
			}
		}
	}
}

// .env.example offers every setting there is, set or commented out, and
// nothing else: it is where a newcomer looks first.
func TestEnvExampleOffersEverySetting(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(refdoc.Root(t), ".env.example"))
	if err != nil {
		t.Fatal(err)
	}
	var offered []string
	for _, m := range regexp.MustCompile(`(?m)^# ?([A-Z][A-Z0-9_]*)=`).FindAllStringSubmatch(string(raw), -1) {
		offered = append(offered, m[1])
	}
	for _, m := range regexp.MustCompile(`(?m)^([A-Z][A-Z0-9_]*)=`).FindAllStringSubmatch(string(raw), -1) {
		offered = append(offered, m[1])
	}
	for _, sec := range Sections {
		for _, s := range sec.Settings {
			if !slices.Contains(offered, s.Name) {
				t.Errorf(".env.example does not offer %s", s.Name)
			}
		}
	}
	for _, name := range offered {
		if _, ok := Lookup(name); !ok {
			t.Errorf(".env.example offers %s, which is not a setting", name)
		}
	}
}

func goSource(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		raw, err := os.ReadFile(path)
		b.Write(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}
