#!/bin/sh
# Prints the text of a release page: CHANGELOG.md's entry for a tag.
#
#   .github/release-notes.sh v0.2.0 [CHANGELOG.md]
#
# For v0.2.0 that is the section under the heading `## 0.2.0 - <date>`, with
# relative links to files in the repository made absolute at the tag, so they
# still lead somewhere from the release page. release.yml puts GitHub's
# generated "Full Changelog" link under it.
#
# A candidate (a tag with a hyphen, v0.2.0-rc1) with no section of its own
# gets the Unreleased section. If that is empty, or says only "Nothing yet.",
# nothing is printed and the release page has the generated notes alone.
#
# A plain version with no section is an error: a release is not published
# without its changelog entry.
#
# Links are made absolute against $GITHUB_SERVER_URL/$GITHUB_REPOSITORY, which
# a workflow run sets; run by hand, they lead to github.com/Co-DNA/codna.
set -eu

if [ $# -lt 1 ] || [ $# -gt 2 ]; then
	echo "usage: $0 <tag, e.g. v0.2.0> [path to CHANGELOG.md]" >&2
	exit 2
fi

tag=$1
changelog=${2:-CHANGELOG.md}
version=${tag#v}
repo="${GITHUB_SERVER_URL:-https://github.com}/${GITHUB_REPOSITORY:-Co-DNA/codna}"

fail() {
	# In a workflow run the message is an annotation on the run's summary.
	if [ -n "${GITHUB_ACTIONS:-}" ]; then
		echo "::error::$1" >&2
	else
		echo "$1" >&2
	fi
	exit 1
}

[ -r "$changelog" ] || fail "$changelog cannot be read."

# section NAME: the lines under `## NAME` (or `## [NAME]`), followed by a date
# or nothing, up to the next `## ` heading, without blank lines at either end.
# Exits 3 when there is no such heading.
section() {
	awk -v name="$1" '
		/^## / {
			if (inside) { inside = 0; done = 1 }
			heading = substr($0, 4)
			sub(/[ \t].*$/, "", heading)
			gsub(/[][]/, "", heading)
			if (!done && heading == name) { inside = 1; found = 1 }
			next
		}
		inside {
			if ($0 ~ /^[ \t]*$/) { blank++; next }
			if (printed) { while (blank-- > 0) print "" }
			blank = 0
			print
			printed = 1
		}
		END { if (!found) exit 3 }
	' "$changelog"
}

# absolute: makes every relative link target, [text](path), a link to the
# file at the tag: blob/<tag>/path, or tree/<tag>/path for a folder (a path
# ending in /). A link with a scheme (https:, mailto:) or to an anchor on the
# same page is left as it is.
absolute() {
	awk -v base="$repo" -v tag="$tag" '
		function rewrite(target,    path, kind) {
			if (target ~ /^[A-Za-z][A-Za-z0-9+.-]*:/ || target ~ /^#/ || target ~ /^\/\//)
				return target
			sub(/^\.\//, "", target)
			sub(/^\//, "", target)
			path = target
			sub(/[#?].*$/, "", path)
			kind = (path == "" || path ~ /\/$/) ? "tree" : "blob"
			return base "/" kind "/" tag "/" target
		}
		{
			out = ""
			rest = $0
			while (match(rest, /\]\([^) \t]+/)) {
				out = out substr(rest, 1, RSTART + 1) rewrite(substr(rest, RSTART + 2, RLENGTH - 2))
				rest = substr(rest, RSTART + RLENGTH)
			}
			print out rest
		}
	'
}

status=0
text=$(section "$version") || status=$?
if [ "$status" -eq 3 ]; then
	case $version in
	*-*)
		status=0
		text=$(section Unreleased) || status=$?
		if [ "$status" -eq 3 ]; then
			text=
		elif [ "$status" -ne 0 ]; then
			exit "$status"
		fi
		# This changelog's way of writing an empty section.
		[ "$text" = "Nothing yet." ] && text=
		;;
	*)
		fail "$changelog has no entry for $version: a release needs a section headed \"## $version - <date>\". Nothing is published."
		;;
	esac
elif [ "$status" -ne 0 ]; then
	exit "$status"
fi

[ -n "$text" ] || exit 0
printf '%s\n' "$text" | absolute
