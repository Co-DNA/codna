package main

import (
	"strings"
	"testing"
)

func TestWhichFilesAreNotices(t *testing.T) {
	for name, want := range map[string]bool{
		"LICENSE": true, "LICENCE.md": true, "license.txt": true, "LICENSE-MIT": true, "LICENSE.APACHE": true,
		"COPYING": true, "NOTICE": true, "NOTICE.txt": true, "PATENTS": true, "UNLICENSE": true, "LICENSES.md": true,
		"license.go": false, "license_test.go": false, "licenses.json": false, "README.md": false, "noticed.txt": false,
		"go.mod": false, "LICENSEE": false,
	} {
		if got := isNotice(name); got != want {
			t.Errorf("isNotice(%q) = %v", name, got)
		}
	}
}

func TestATextIsTheSameOnEveryMachine(t *testing.T) {
	if got := clean([]byte("\r\n\r\nMIT  \r\n\r\nCopyright\t\r\n\n\n")); got != "MIT\n\nCopyright" {
		t.Errorf("clean: %q", got)
	}
}

// Modules with the same texts are printed under one copy of them, and every
// one is still named, in the list and over the text.
func TestModulesThatShareATextShareOneCopy(t *testing.T) {
	bsd := []noticeFile{{name: "LICENSE", text: "BSD, The Go Authors"}}
	out := string(render([]component{
		{name: "example.com/a", version: "v1.0.0", files: []noticeFile{{name: "LICENSE", text: "MIT, A"}}},
		{name: "golang.org/x/one", version: "v0.1.0", files: bsd},
		{name: "golang.org/x/two", version: "v0.2.0", files: bsd},
	}))
	if n := strings.Count(out, "BSD, The Go Authors"); n != 1 {
		t.Errorf("the shared text is printed %d times:\n%s", n, out)
	}
	for _, want := range []string{"3 components:", "  example.com/a v1.0.0\n", "MIT, A",
		rule + "\ngolang.org/x/one v0.1.0\ngolang.org/x/two v0.2.0\n" + rule} {
		if !strings.Contains(out, want) {
			t.Errorf("the file lacks %q:\n%s", want, out)
		}
	}
}
