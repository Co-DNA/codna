// Package version carries build metadata, stamped at link time.
package version

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

var (
	// Version is set with -ldflags at release time. "dev" in a local build.
	Version = "dev"
	// Commit and BuildDate are likewise stamped by the release build.
	Commit    = ""
	BuildDate = ""
)

// String renders a one-line version banner. It falls back to the VCS metadata
// the Go toolchain embeds automatically, so even an unstamped `go build`
// reports the commit it came from.
func String() string {
	commit := Commit
	if commit == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, s := range info.Settings {
				if s.Key == "vcs.revision" {
					commit = s.Value
					break
				}
			}
		}
	}
	if len(commit) > 12 {
		commit = commit[:12]
	}

	out := fmt.Sprintf("codna %s", Version)
	if commit != "" {
		out += " (" + commit + ")"
	}
	if BuildDate != "" {
		out += " built " + BuildDate
	}
	return out + fmt.Sprintf(" %s/%s %s", runtime.GOOS, runtime.GOARCH, runtime.Version())
}
