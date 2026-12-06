package domain

import (
	"errors"
	"testing"
)

func TestAddressRoundTrip(t *testing.T) {
	cases := []struct {
		in    string
		want  Address
		file  string
		valid bool
	}{
		{"wiki:engineering/onboarding/laptop-setup",
			Address{SpaceWiki, "engineering/onboarding", "laptop-setup"},
			"wiki/engineering/onboarding/laptop-setup.md", true},
		{"wiki:onboarding", Address{SpaceWiki, "", "onboarding"}, "wiki/onboarding.md", true},
		{"raw:2026/09/it-handbook", Address{SpaceRaw, "2026/09", "it-handbook"},
			"raw/2026/09/it-handbook.md", true},
		{"output:q3-summary", Address{SpaceOutput, "", "q3-summary"}, "output/q3-summary.md", true},
		{"notaspace:thing", Address{}, "", false},
		{"wiki:", Address{}, "", false},
		{"no-colon", Address{}, "", false},
	}

	for _, c := range cases {
		got, err := ParseAddress(c.in)
		if !c.valid {
			if err == nil {
				t.Errorf("ParseAddress(%q) = %v, want error", c.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseAddress(%q): %v", c.in, err)
			continue
		}
		if got != c.want {
			t.Errorf("ParseAddress(%q) = %+v, want %+v", c.in, got, c.want)
		}
		if got.String() != c.in {
			t.Errorf("round trip: %q -> %q", c.in, got.String())
		}
		if got.FilePath() != c.file {
			t.Errorf("FilePath(%q) = %q, want %q", c.in, got.FilePath(), c.file)
		}
	}
}

// Link resolution has to behave exactly like a filesystem, because the whole
// point of relative .md hrefs is that an export works in Obsidian and GitHub.
func TestResolveHref(t *testing.T) {
	// wiki/engineering/onboarding/laptop-setup.md -- dir is wiki/engineering/onboarding
	deep := Address{SpaceWiki, "engineering/onboarding", "laptop-setup"}
	// wiki/engineering/onboarding.md -- dir is wiki/engineering
	mid := Address{SpaceWiki, "engineering", "onboarding"}
	// wiki/index.md -- dir is wiki
	root := Address{SpaceWiki, "", "index"}

	cases := []struct {
		name   string
		source Address
		href   string
		want   string // canonical address, or "" when not an internal link
	}{
		{"sibling up one", deep, "../onboarding.md", "wiki:engineering/onboarding"},
		{"same folder", deep, "vpn-access.md", "wiki:engineering/onboarding/vpn-access"},
		{"same folder explicit", deep, "./vpn-access.md", "wiki:engineering/onboarding/vpn-access"},
		{"cross space up two", mid, "../../raw/2026/09/it-handbook.md", "raw:2026/09/it-handbook"},
		{"cross space up three", deep, "../../../raw/2026/09/it-handbook.md", "raw:2026/09/it-handbook"},
		{"root relative", deep, "/ops/deploy.md", ""}, // "ops" is not a space
		{"root relative valid", deep, "/wiki/ops/deploy.md", "wiki:ops/deploy"},
		{"fragment stripped", deep, "../onboarding.md#vpn", "wiki:engineering/onboarding"},
		{"query stripped", deep, "../onboarding.md?v=2", "wiki:engineering/onboarding"},
		{"descend", root, "engineering/onboarding.md", "wiki:engineering/onboarding"},

		{"external https", deep, "https://example.com/doc.md", ""},
		{"external http", deep, "http://example.com", ""},
		{"mailto", deep, "mailto:a@b.com", ""},
		{"protocol relative", deep, "//example.com/x.md", ""},
		{"no md suffix", deep, "../onboarding", ""},
		{"image", deep, "diagram.png", ""},
		{"bare anchor", deep, "#section", ""},
		{"empty", deep, "", ""},
		{"escapes root", root, "../../../etc/passwd.md", ""},
		{"escapes to nothing", root, "../other.md", ""}, // lands outside any space
		{"too short", root, "/wiki.md", ""},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := ResolveHref(c.source, c.href)
			if c.want == "" {
				if err == nil {
					t.Errorf("ResolveHref(%q) = %v, want ErrNotInternal", c.href, got)
				} else if !errors.Is(err, ErrNotInternal) {
					t.Errorf("ResolveHref(%q) error = %v, want ErrNotInternal", c.href, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveHref(%q): %v", c.href, err)
			}
			if got.String() != c.want {
				t.Errorf("ResolveHref(%q) = %q, want %q", c.href, got.String(), c.want)
			}
		})
	}
}

// Whatever RelativeHref writes must resolve back to the target it was given.
func TestRelativeHrefRoundTrips(t *testing.T) {
	addresses := []Address{
		{SpaceWiki, "", "index"},
		{SpaceWiki, "engineering", "onboarding"},
		{SpaceWiki, "engineering/onboarding", "laptop-setup"},
		{SpaceWiki, "ops", "deploy"},
		{SpaceRaw, "2026/09", "it-handbook"},
		{SpaceOutput, "", "q3-summary"},
	}

	for _, source := range addresses {
		for _, target := range addresses {
			if source == target {
				continue
			}
			href := RelativeHref(source, target)
			got, err := ResolveHref(source, href)
			if err != nil {
				t.Errorf("%s -> %s produced %q which does not resolve: %v",
					source, target, href, err)
				continue
			}
			if got != target {
				t.Errorf("%s -> %s via %q resolved to %s", source, target, href, got)
			}
		}
	}
}

func TestSlugify(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Laptop Setup", "laptop-setup"},
		{"  Trim  Me  ", "trim-me"},
		{"Don't Panic", "dont-panic"},
		{"Q3 2026 — Summary", "q3-2026-summary"},
		{"multiple---dashes", "multiple-dashes"},
		{"--leading and trailing--", "leading-and-trailing"},
		{"CamelCase", "camelcase"},
		{"snake_case", "snake-case"},
		{"!!!", ""},
		{"", ""},

		// Non-Latin scripts must survive. An ASCII-only slugifier would reduce
		// the project's own name to an empty string.
		{"ცოდნა", "ცოდნა"},
		{"ცოდნის ბაზა", "ცოდნის-ბაზა"},
		{"Проектная документация", "проектная-документация"},
		{"设计文档", "设计文档"},
	}
	for _, c := range cases {
		if got := Slugify(c.in); got != c.want {
			t.Errorf("Slugify(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSlugifyLengthCapIsRuneSafe(t *testing.T) {
	// 200 Georgian letters: 3 bytes each, so a byte-based truncation would
	// slice through a rune and produce invalid UTF-8.
	long := ""
	for range 200 {
		long += "ა"
	}
	got := Slugify(long)
	if count := len([]rune(got)); count > 120 {
		t.Errorf("slug is %d runes, want <= 120", count)
	}
	for _, r := range got {
		if r == '�' {
			t.Fatal("truncation split a multi-byte rune")
		}
	}
}

func TestNormalizePath(t *testing.T) {
	cases := []struct{ in, want string }{
		{"engineering/onboarding", "engineering/onboarding"},
		{"/leading/slash/", "leading/slash"},
		{"Engineering/On Boarding", "engineering/on-boarding"},
		{"a//b///c", "a/b/c"},
		{"../escape/attempt", "escape/attempt"},
		{"./a/./b", "a/b"},
		{"", ""},
	}
	for _, c := range cases {
		if got := NormalizePath(c.in); got != c.want {
			t.Errorf("NormalizePath(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
