// Command notices writes web/static/licenses/third-party-go.txt: the licence
// texts of every Go module compiled into the codna binary.
//
// MIT, BSD, ISC and Apache-2.0 all ask that their notice travel with copies,
// and a binary is a copy. The file is built into the web UI's static files,
// so every instance serves it at /licenses/third-party-go.txt, and it is
// copied beside the binary in the image and the release archives.
//
// Run it with `make notices` after changing go.mod. CI runs it and fails if
// the committed file differs. It reads the module cache and nothing else: no
// network once the modules are downloaded, and no guessing what a licence is
// called, only the files each module ships.
package main

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// The platforms a release is built for (.github/workflows/release.yml). A
// module compiled into any of them is listed.
var platforms = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}

const (
	mainPackage = "./cmd/codna"
	output      = "web/static/licenses/third-party-go.txt"
)

func main() {
	out := flag.String("o", output, "the file to write")
	flag.Parse()
	text, err := generate()
	if err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
	if err := os.WriteFile(*out, text, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "notices:", err)
		os.Exit(1)
	}
}

// component is one module, or the Go distribution itself.
type component struct {
	name    string // module path
	version string
	files   []noticeFile
}

type noticeFile struct {
	name string // relative to the module's root
	text string
}

func generate() ([]byte, error) {
	mods, err := modules()
	if err != nil {
		return nil, err
	}
	var comps []component
	var missing []string
	for _, m := range mods {
		files, err := noticeFiles(m.dir, m.pkgDirs)
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			missing = append(missing, m.path)
			continue
		}
		comps = append(comps, component{name: m.path, version: m.version, files: files})
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("no licence file found in: %s", strings.Join(missing, ", "))
	}

	// The Go distribution: its standard library and runtime are in every
	// binary. Its texts are kept beside this file rather than read from
	// GOROOT, because not every installation carries them there (Homebrew's
	// has no LICENSE), and the file must come out the same on every machine.
	// No version is printed for the same reason; the binary's own banner
	// names the Go it was built with.
	std, err := goDistribution()
	if err != nil {
		return nil, err
	}
	comps = append(comps, component{name: "Go standard library and runtime (go.dev)", files: std})

	return render(comps), nil
}

// The Go distribution's own LICENSE and PATENTS, copied from it word for word.
//
//go:embed go/LICENSE go/PATENTS
var goTexts embed.FS

// goDistribution returns those texts, and refuses to if the Go that is
// running carries different ones: the copy here is then out of date.
func goDistribution() ([]noticeFile, error) {
	var out []noticeFile
	for _, name := range []string{"LICENSE", "PATENTS"} {
		raw, err := goTexts.ReadFile("go/" + name)
		if err != nil {
			return nil, err
		}
		text := clean(raw)
		if theirs, err := os.ReadFile(filepath.Join(runtime.GOROOT(), name)); err == nil && clean(theirs) != text {
			return nil, fmt.Errorf("Go's %s is no longer the copy in internal/tools/notices/go: copy the new one there", name)
		}
		out = append(out, noticeFile{name: name, text: text})
	}
	return out, nil
}

type module struct {
	path, version, dir string
	pkgDirs            []string
}

// modules lists every module, other than this one, with a package compiled
// into the binary on any release platform.
func modules() ([]module, error) {
	type listed struct {
		Dir      string
		Standard bool
		Module   *struct {
			Path, Version, Dir string
			Main               bool
			Replace            *struct{ Path, Version, Dir string }
		}
	}
	byPath := map[string]*module{}
	seenDir := map[string]bool{}
	for _, p := range platforms {
		goos, goarch, _ := strings.Cut(p, "/")
		cmd := exec.Command("go", "list", "-deps", "-json=Dir,Standard,Module", mainPackage)
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0", "GOFLAGS=-mod=readonly")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("go list for %s: %w\n%s", p, err, stderr.String())
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		for {
			var l listed
			if err := dec.Decode(&l); err == io.EOF {
				break
			} else if err != nil {
				return nil, err
			}
			if l.Standard || l.Module == nil || l.Module.Main {
				continue
			}
			path, version, dir := l.Module.Path, l.Module.Version, l.Module.Dir
			if r := l.Module.Replace; r != nil {
				version, dir = r.Version, r.Dir
			}
			if dir == "" {
				return nil, fmt.Errorf("%s is not in the module cache: run `go mod download`", path)
			}
			m := byPath[path]
			if m == nil {
				m = &module{path: path, version: version, dir: dir}
				byPath[path] = m
			}
			if !seenDir[l.Dir] {
				seenDir[l.Dir] = true
				m.pkgDirs = append(m.pkgDirs, l.Dir)
			}
		}
	}
	out := make([]module, 0, len(byPath))
	for _, m := range byPath {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out, nil
}

// noticeName matches the files a project keeps its terms in: LICENSE,
// LICENCE.md, COPYING, NOTICE, PATENTS, LICENSE-MIT, UNLICENSE and the like.
var noticeName = regexp.MustCompile(`(?i)^(licen[sc]es?|copying|notice|unlicense|copyright|patents|authors)([-_.][a-z0-9._-]+)?$`)

// Source files named after a licence (license.go) are not its text.
var notText = regexp.MustCompile(`(?i)\.(go|s|c|h|js|ts|py|sh|json|ya?ml|toml|tmpl|html)$`)

func isNotice(name string) bool {
	return noticeName.MatchString(name) && !notText.MatchString(name)
}

// noticeFiles reads the notice files at a module's root and in every
// directory between there and a package the binary uses, since a module may
// carry code under other terms in a subdirectory.
func noticeFiles(root string, pkgDirs []string) ([]noticeFile, error) {
	dirs := map[string]bool{root: true}
	for _, d := range pkgDirs {
		for d != root && strings.HasPrefix(d, root) {
			dirs[d] = true
			d = filepath.Dir(d)
		}
	}
	var out []noticeFile
	for dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.IsDir() || !e.Type().IsRegular() || !isNotice(e.Name()) {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
			if err != nil {
				return nil, err
			}
			rel, _ := filepath.Rel(root, filepath.Join(dir, e.Name()))
			out = append(out, noticeFile{name: filepath.ToSlash(rel), text: clean(raw)})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, nil
}

// clean makes a text the same on every machine: Unix line endings, no
// trailing spaces, no blank lines at either end.
func clean(raw []byte) string {
	s := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

const rule = "================================================================================"

// render writes the list, then each distinct set of texts once, under the
// modules that share it: every golang.org/x module carries the same licence,
// and printing it once per module would triple the file.
func render(comps []component) []byte {
	type group struct {
		names []string
		files []noticeFile
	}
	byText := map[string]*group{}
	var order []string
	for _, c := range comps {
		h := sha256.New()
		for _, f := range c.files {
			fmt.Fprintf(h, "%s\x00%s\x00", f.name, f.text)
		}
		key := string(h.Sum(nil))
		g := byText[key]
		if g == nil {
			g = &group{files: c.files}
			byText[key] = g
			order = append(order, key)
		}
		g.names = append(g.names, label(c))
	}

	var b bytes.Buffer
	b.WriteString("Third-party software in CoDNA: the server\n\n")
	b.WriteString("The codna binary is built from the Go modules below. Each is listed with the\n")
	b.WriteString("version built in and the licence, notice and patent files its source carries,\n")
	b.WriteString("word for word. The web UI's packages are in third-party-web.txt, beside this file.\n\n")
	b.WriteString("Generated by `make notices` from go.mod; do not edit by hand.\n\n")
	fmt.Fprintf(&b, "%d components:\n\n", len(comps))
	for _, c := range comps {
		fmt.Fprintf(&b, "  %s\n", label(c))
	}
	for _, key := range order {
		g := byText[key]
		fmt.Fprintf(&b, "\n%s\n", rule)
		for _, n := range g.names {
			fmt.Fprintf(&b, "%s\n", n)
		}
		fmt.Fprintf(&b, "%s\n", rule)
		for _, f := range g.files {
			fmt.Fprintf(&b, "\n--- %s ---\n\n%s\n", f.name, f.text)
		}
	}
	return b.Bytes()
}

func label(c component) string {
	if c.version == "" {
		return c.name
	}
	return c.name + " " + c.version
}
