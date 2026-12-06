package refdoc_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/Co-DNA/codna/internal/config"
	"github.com/Co-DNA/codna/internal/refdoc"
)

func TestReferenceSettings(t *testing.T) {
	var b bytes.Buffer
	b.WriteString(refdoc.Header)
	b.WriteString(`# Settings

CoDNA is configured through the environment and nothing else: the one mechanism that works the
same in a shell, a Compose file, a Kubernetes ConfigMap and a systemd unit. These are all of its
settings. [` + "`.env.example`" + `](../../.env.example) sets them up for local development.

A duration is written like ` + "`90s`, `30m` or `720h`" + `. A size is a number of bytes, or a number with a
suffix: ` + "`KiB`, `MiB` and `GiB`" + ` count in 1024s, ` + "`KB`, `MB` and `GB`" + ` in 1000s. A switch is on for ` + "`true`" + `,
` + "`1`, `yes` or `on`" + `, and off for anything else.

`)
	for _, sec := range config.Sections {
		fmt.Fprintf(&b, "## %s\n\n", sec.Title)
		if sec.About != "" {
			b.WriteString(sec.About + "\n\n")
		}
		for _, s := range sec.Settings {
			fmt.Fprintf(&b, "### `%s`\n\n", s.Name)
			if d := settingDefault(s); d != "" {
				b.WriteString(d + "\n\n")
			}
			b.WriteString(settingAbout(s) + "\n\n")
		}
	}
	refdoc.Check(t, "settings.md", append(bytes.TrimRight(b.Bytes(), "\n"), '\n'))
}

func settingDefault(s config.Setting) string {
	switch {
	case s.Required == config.Always:
		return "Required."
	case s.Required == config.ToServe:
		return "Required to serve."
	case s.Default != "":
		return "Default: `" + s.Default + "`"
	default:
		return ""
	}
}

func settingAbout(s config.Setting) string {
	about := s.About
	if len(s.Former) > 0 {
		about += " Formerly `" + strings.Join(s.Former, "`, `") + "`, which is still read when this is unset."
	}
	return about
}
