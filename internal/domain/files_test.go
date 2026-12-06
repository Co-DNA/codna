package domain

import (
	"errors"
	"testing"
)

func TestResolveFileHref(t *testing.T) {
	page := Address{SpaceWiki, "engineering", "onboarding"}
	cases := []struct {
		href string
		want FileRef
		ok   bool
	}{
		// The page's own files, as the editor writes them.
		{"onboarding.files/diagram.png", FileRef{page, "diagram.png"}, true},
		{"./onboarding.files/diagram.png", FileRef{page, "diagram.png"}, true},
		{"onboarding.files/diagram.png#top", FileRef{page, "diagram.png"}, true},
		// Another page's, relative and root-relative.
		{"../ops/deploy.files/flow.webp", FileRef{Address{SpaceWiki, "ops", "deploy"}, "flow.webp"}, true},
		{"/raw/2026/10/scan.files/page-1.pdf", FileRef{Address{SpaceRaw, "2026/10", "scan"}, "page-1.pdf"}, true},
		{"setup.files/x.png", FileRef{Address{SpaceWiki, "engineering", "setup"}, "x.png"}, true},
		// Percent-encoded by some editor.
		{"onboarding.files/%E1%83%A1%E1%83%A3%E1%83%A0%E1%83%90%E1%83%97%E1%83%98.png",
			FileRef{page, "სურათი.png"}, true},
		// Not a page's file.
		{"onboarding.md", FileRef{}, false},
		{"diagram.png", FileRef{}, false},
		{"img/diagram.png", FileRef{}, false},
		{".files/diagram.png", FileRef{}, false},
		{"onboarding.files/", FileRef{}, false},
		{"onboarding.files/.hidden.png", FileRef{}, false},
		{"https://example.com/onboarding.files/x.png", FileRef{}, false},
		{"//example.com/x.files/y.png", FileRef{}, false},
		{"../../../x.files/y.png", FileRef{}, false},
		{"/notaspace/x.files/y.png", FileRef{}, false},
	}
	for _, c := range cases {
		got, err := ResolveFileHref(page, c.href)
		if !c.ok {
			if err == nil {
				t.Errorf("ResolveFileHref(%q) = %+v, want an error", c.href, got)
			} else if !errors.Is(err, ErrNotAFile) {
				t.Errorf("ResolveFileHref(%q): %v, want ErrNotAFile", c.href, err)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("ResolveFileHref(%q) = %+v, %v; want %+v", c.href, got, err, c.want)
		}
	}
}

func TestFilePathRoundTrip(t *testing.T) {
	for _, f := range []FileRef{
		{Address{SpaceWiki, "engineering", "onboarding"}, "diagram.png"},
		{Address{SpaceWiki, "", "start-here"}, "map.jpg"},
		{Address{SpaceRaw, "2026/10", "scan"}, "page-1.pdf"},
	} {
		got, err := ParseFilePath(f.Path())
		if err != nil || got != f {
			t.Errorf("ParseFilePath(%q) = %+v, %v; want %+v", f.Path(), got, err, f)
		}
	}
	if got := (FileRef{Address{SpaceWiki, "engineering", "onboarding"}, "d.png"}).Path(); got != "wiki/engineering/onboarding.files/d.png" {
		t.Errorf("Path = %q", got)
	}
}

func TestRelativeFileHref(t *testing.T) {
	own := FileRef{Address{SpaceWiki, "engineering", "onboarding"}, "diagram.png"}
	cases := []struct {
		from Address
		want string
	}{
		{own.Page, "onboarding.files/diagram.png"},
		{Address{SpaceWiki, "engineering", "other"}, "onboarding.files/diagram.png"},
		{Address{SpaceWiki, "ops/runbooks", "deploy"}, "../../engineering/onboarding.files/diagram.png"},
		{Address{SpaceOutput, "", "report"}, "../wiki/engineering/onboarding.files/diagram.png"},
	}
	for _, c := range cases {
		got := RelativeFileHref(c.from, own)
		if got != c.want {
			t.Errorf("RelativeFileHref(%s) = %q, want %q", c.from, got, c.want)
		}
		back, err := ResolveFileHref(c.from, got)
		if err != nil || back != own {
			t.Errorf("%q from %s resolves to %+v, %v", got, c.from, back, err)
		}
	}
}

func TestFileName(t *testing.T) {
	cases := []struct{ in, ext, want string }{
		{"Screenshot 2026-10-15 at 18.30.12.png", ".png", "screenshot-2026-10-15-at-18-30-12.png"},
		{"diagram.PNG", ".png", "diagram.png"},
		// The extension is what the bytes are, not what the name says.
		{"photo.png", ".jpg", "photo.jpg"},
		{"C:\\Users\\me\\Desktop\\Plan (final).pdf", ".pdf", "plan-final.pdf"},
		{"../../etc/passwd", ".png", "passwd.png"},
		{"სქემა.webp", ".webp", "სქემა.webp"},
		{".png", ".png", "image.png"},
		{"", ".pdf", "image.pdf"},
	}
	for _, c := range cases {
		got := FileName(c.in, c.ext, "image")
		if got != c.want {
			t.Errorf("FileName(%q, %q) = %q, want %q", c.in, c.ext, got, c.want)
		}
		if !ValidFileName(got) {
			t.Errorf("FileName(%q) = %q, which is not a valid name", c.in, got)
		}
	}
	for _, bad := range []string{"", ".", "..", ".env", "a/b.png", "a b.png", "a%20b.png", "x(1).png"} {
		if ValidFileName(bad) {
			t.Errorf("ValidFileName(%q) = true", bad)
		}
	}
}
