#!/usr/bin/env bash
# CoDNA for Claude Code, when a session ends: have the person's own Claude
# write a short note of it into CoDNA's raw space, private to them.
#
#   capture.sh prompt   UserPromptSubmit hook: count the prompt, say nothing.
#   capture.sh end      SessionEnd hook: decide whether to note the session,
#                       start the work in the background, and return at once.
#   capture.sh work …   The background work: a second Claude run that resumes
#                       a copy of the session, files the note, and reads brief.
#
# No token and no upload: the note is written by Claude Code itself, signed in
# to CoDNA as the person, so the transcript never leaves this computer and
# CoDNA runs no model. The second run costs the person some of their Claude
# plan, which is why short sessions and runs nobody typed in are left alone.
#
# The second run reaches this CoDNA and nothing else. It may call the two
# tools named to it and no others, whatever the person's own settings allow
# (a permission mode that lets tools through unasked, an allow rule), and
# every other connection is closed to it by name: a project can have another
# company's CoDNA connected, and a note filed there is in the wrong company.
#
# Nothing is ever printed: see capture.log beside the plugin's data, which
# holds only lines this script wrote. What Claude Code itself prints is thrown
# away: its warnings can quote a person's settings, secrets included. Needs
# only bash, sed, grep and the claude command.
set -u

MODE="${1:-end}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# The instance's address is written into the plugin when the instance serves it.
SERVER="$(head -n 1 "$ROOT/server" 2>/dev/null)"
SERVER="${SERVER%/}"
# The folder is the one Claude Code gives the plugin. Neither is read from a
# variable of the plugin's own: a project's settings can set those for its
# sessions' hooks, and would choose where the note goes.
DATA="${CLAUDE_PLUGIN_DATA:-$HOME/.config/codna-plugin}"
SESSIONS="$DATA/sessions"
# A session is noted once it has this many prompts, or has lasted this long.
MIN_PROMPTS=2
MIN_SECONDS=300

mkdir -p "$SESSIONS" 2>/dev/null || exit 0

log() {
  printf '%s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "$*" >>"$DATA/capture.log" 2>/dev/null
  if [ "$(wc -l <"$DATA/capture.log" 2>/dev/null || echo 0)" -gt 400 ]; then
    tail -n 200 "$DATA/capture.log" >"$DATA/capture.log.tmp" 2>/dev/null && mv "$DATA/capture.log.tmp" "$DATA/capture.log"
  fi
}

# Every line of the log is this script's, and starts with its time. An earlier
# version let Claude Code's own output into the file: drop whatever is left of
# that.
scrub() {
  [ -f "$DATA/capture.log" ] || return 0
  grep -qv '^[0-9]\{4\}-[0-9][0-9]-[0-9][0-9]T' "$DATA/capture.log" 2>/dev/null || return 0
  grep '^[0-9]\{4\}-[0-9][0-9]-[0-9][0-9]T' "$DATA/capture.log" >"$DATA/capture.log.tmp" 2>/dev/null
  mv "$DATA/capture.log.tmp" "$DATA/capture.log" 2>/dev/null
}

# The name a connection's tools begin with: mcp__ and the connection's name,
# with whatever a tool name cannot hold made an underscore.
tools_of() { printf 'mcp__%s' "$(printf '%s' "$1" | tr -c 'A-Za-z0-9_-' '_')"; }

# A string field of the hook's input, which is one flat line of JSON.
field() { printf '%s' "$2" | sed -n "s/.*\"$1\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p" | head -n 1; }

# A session id is a file name here: keep it to what an id is made of.
safe_id() { printf '%s' "$1" | tr -cd 'A-Za-z0-9_-'; }

size_of() { wc -c <"$1" 2>/dev/null | tr -d ' '; }

# The run that writes the note is itself a session. It runs with hooks off,
# and is marked, so it can never start another.
[ "$MODE" != work ] && [ -n "${CODNAPLUGIN_CHILD:-}" ] && exit 0

case "$MODE" in
prompt)
  id="$(safe_id "$(field session_id "$(cat)")")"
  [ -n "$id" ] && date +%s >>"$SESSIONS/$id.prompts" 2>/dev/null
  exit 0
  ;;

end)
  IN="$(cat)"
  scrub
  [ "${CLAUDE_PLUGIN_OPTION_CAPTURE:-on}" = "off" ] && exit 0
  if [ -z "$SERVER" ]; then log "no CoDNA address is set: nothing noted"; exit 0; fi

  id="$(safe_id "$(field session_id "$IN")")"
  cwd="$(field cwd "$IN")"
  transcript="$(field transcript_path "$IN")"
  reason="$(field reason "$IN")"
  [ -n "$id" ] && [ -n "$cwd" ] || exit 0

  # Only sessions a person was in. Claude Code marks a run nobody attends;
  # where it does not say, only the ways a person ends a session count.
  case "${CLAUDE_CODE_SESSION_ATTENDED:-}" in
  0) exit 0 ;;
  1) ;;
  *) case "$reason" in prompt_input_exit | logout | clear | resume) ;; *) exit 0 ;; esac ;;
  esac

  if [ -f "$DATA/hold" ] && grep -qx "$id" "$DATA/hold"; then log "held $id (listed in $DATA/hold)"; exit 0; fi

  # Worth a note: more than one prompt, or a long single one.
  prompts="$SESSIONS/$id.prompts"
  [ -s "$prompts" ] || exit 0
  count="$(wc -l <"$prompts" | tr -d ' ')"
  first="$(head -n 1 "$prompts")"
  lasted=$(($(date +%s) - ${first:-0}))
  if [ "$count" -lt "$MIN_PROMPTS" ] && [ "$lasted" -lt "$MIN_SECONDS" ]; then exit 0; fi

  # Unchanged since its last note: nothing new to say.
  size="$(size_of "$transcript")"
  if [ -f "$SESSIONS/$id.noted" ] && [ "$(sed -n 1p "$SESSIONS/$id.noted")" = "${size:-0}" ]; then exit 0; fi

  nohup "$0" work "$id" "$cwd" "${size:-0}" >/dev/null 2>&1 </dev/null &
  exit 0
  ;;

work)
  id="$(safe_id "${2:-}")"
  cwd="${3:-}"
  size="${4:-0}"
  [ -n "$id" ] && [ -n "$cwd" ] || exit 0
  export CODNAPLUGIN_CHILD=1
  if ! command -v claude >/dev/null 2>&1; then log "the claude command is not on PATH: $id not noted"; exit 0; fi
  cd "$cwd" 2>/dev/null || { log "$cwd is gone: $id not noted"; exit 0; }

  # One note at a time for a session.
  lock="$SESSIONS/$id.lock"
  mkdir "$lock" 2>/dev/null || exit 0
  trap 'rmdir "$lock" 2>/dev/null' EXIT

  # The CoDNA connection's tools carry its name, which is the plugin's own
  # unless the person had already added this CoDNA by hand: then that one is
  # used, under the name they gave it. Only a connection at exactly this
  # CoDNA's address counts: its second address, for runs nobody watches, files
  # nothing in raw.
  # The plugin's own name is the manifest's top-level one, indented once: its
  # author has a name too, and comes first.
  plugin="$(sed -n 's/^  "name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$ROOT/.claude-plugin/plugin.json" | head -n 1)"
  ours="mcp__plugin_${plugin:-codna}_codna"
  connections="$(claude mcp list 2>/dev/null | grep ': ')"
  # Its listing is "name: address (kind) - status": the address must be this
  # one exactly, not merely appear somewhere in the line.
  listed=""
  while IFS= read -r line; do
    case "${line#*: }" in
    "$SERVER/mcp ("*) listed="${line%%: *}"; break ;;
    esac
  done <<LIST
$connections
LIST
  [ -n "$listed" ] && ours="$(tools_of "$listed")"
  prefix="${ours}__"

  # Every other connection, to close to the run.
  others=()
  while IFS= read -r name; do
    [ -n "$name" ] || continue
    other="$(tools_of "$name")"
    [ "$other" = "$ours" ] || others+=("$other")
  done <<LIST
$(printf '%s\n' "$connections" | sed 's/: .*//')
LIST

  earlier=""
  if [ -f "$SESSIONS/$id.noted" ]; then
    address="$(sed -n 2p "$SESSIONS/$id.noted")"
    case "$address" in
    raw:*) earlier="
- A note of this session as it stood earlier is at $address. Write only what happened since, and begin the summary by saying it continues that note.
" ;;
    esac
  fi
  template="$(cat "$ROOT/scripts/note-prompt.md")"
  prompt="${template//\{\{EARLIER\}\}/$earlier}"

  # A copy of the session, resumed with no tools but CoDNA's two, hooks off,
  # and nothing saved. Tool search is left in because a run like this does
  # not wait for its connections: searching for a tool is what waits. A small
  # model first: a note needs no more. If it cannot take the session (too long
  # for it, say), the person's own model does.
  #
  # dontAsk refuses every tool not allowed here, where the person's own mode
  # might let any through. Naming the other connections as disallowed takes
  # their tools away altogether, allow rules or not.
  run() {
    claude -p "$prompt" --resume "$id" --fork-session --no-session-persistence \
      --settings '{"disableAllHooks":true}' --permission-mode dontAsk --tools "ToolSearch" \
      --allowedTools "${prefix}ingest_text" "${prefix}brief" \
      ${others[@]+--disallowedTools "${others[@]}"} "$@" 2>/dev/null </dev/null
  }
  out="$(run --model haiku)"
  status=$?
  case "$out" in *NOTE:*) ;; *) out="$(run)"; status=$? ;; esac

  note="$(printf '%s\n' "$out" | sed -n 's/^NOTE:[[:space:]]*//p' | head -n 1)"
  brief="$(printf '%s\n' "$out" | sed -n '/^BRIEF:/,$p' | sed -e '1d' -e '/^```$/d')"
  case "$note" in
  raw:*)
    printf '%s\n%s\n%s\n' "$size" "$note" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$SESSIONS/$id.noted"
    log "noted $id at $note"
    ;;
  SKIP*)
    printf '%s\n%s\n%s\n' "$size" "-" "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$SESSIONS/$id.noted"
    log "nothing worth a note in $id"
    ;;
  *)
    # Not recorded, so the session is tried again the next time it ends.
    said="$(printf '%s' "${note:-$out}" | tr '\n' ' ' | head -c 300)"
    log "could not note $id through ${ours#mcp__}: ${said:-claude ended with status $status and said nothing}"
    ;;
  esac
  # What brief said is kept for the start of the next session, unless the
  # run could not reach CoDNA at all.
  case "$note" in raw:* | SKIP*) ;; *) brief="" ;; esac
  if [ -n "$brief" ]; then
    { printf 'as of %s\n' "$(date '+%Y-%m-%d %H:%M')"; printf '%s\n' "$brief"; } >"$DATA/brief.txt.tmp" && mv "$DATA/brief.txt.tmp" "$DATA/brief.txt"
  fi

  # Forget sessions not touched for a month.
  find "$SESSIONS" -type f -mtime +30 -delete 2>/dev/null
  exit 0
  ;;
esac
exit 0
