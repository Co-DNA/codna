#!/usr/bin/env bash
# CoDNA for Codex, at the start of a session: say that a CoDNA is connected,
# and what its brief said when the last session ended.
#
# The hook holds no token: CoDNA gives people none, and a hook cannot use the
# sign-in Codex holds for the connection. So it prints only what it already
# has on this computer, and Codex asks CoDNA for the rest itself, with the
# brief tool, signed in as the person.
#
# What it prints lands in the model's context, so it states facts and gives
# no orders. Needs only bash and sed.
#
# One computer can work for more than one CoDNA: the session is told about the
# one its folder belongs to, and shown that one's brief alone.
set -u

# The run that writes a session's note (capture.sh) is told nothing.
[ -n "${CODNAPLUGIN_CHILD:-}" ] && exit 0

IN="$(cat 2>/dev/null || true)"

# The instance is the one this session's folder belongs to: see instance.sh.
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=instance.sh
. "$ROOT/scripts/instance.sh"
resolve_instance "$ROOT" "$(field cwd "$IN")"
# A folder that is switched off is told nothing.
[ -n "$SERVER" ] || exit 0
BRIEF="$DATA/brief.txt"
MAX_BRIEF=3000

where="the CoDNA knowledge base at $SERVER"

printf '%s\n' "This session is connected to $where, signed in as the person you work with. It keeps what their company knows: decisions and their reasons, how things are done, meeting transcripts, and notes of earlier work sessions. Its brief tool says what it holds and what waits on this person; brief with a subject lists its pages on that subject. What it says of the company's own work is more current than general knowledge. Work in this folder belongs to this CoDNA, whichever other knowledge bases are connected."

if [ -s "$BRIEF" ]; then
  when="$(sed -n '1s/^as of //p' "$BRIEF")"
  printf '\nWhen the last session ended%s, brief said:\n' "${when:+ ($when)}"
  sed '1d' "$BRIEF" | head -c "$MAX_BRIEF"
  printf '\n'
fi
exit 0
