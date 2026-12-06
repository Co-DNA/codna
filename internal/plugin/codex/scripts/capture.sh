#!/usr/bin/env bash
# CoDNA for Codex, when a session ends: have the person's own Codex write a
# short note of it into CoDNA's raw space, private to them.
#
#   capture.sh prompt   UserPromptSubmit hook: count the prompt, say nothing.
#   capture.sh end      SessionEnd hook: decide whether to note the session,
#                       start the work in the background, and return at once.
#   capture.sh work …   The background work: a second Codex run that forks the
#                       session, files the note, and reads brief.
#
# No token and no upload: the note is written by Codex itself, signed in to
# CoDNA as the person, so the transcript never leaves this computer and CoDNA
# runs no model. The second run costs the person some of their ChatGPT plan,
# which is why short sessions and runs nobody typed in are left alone.
#
# Nothing is ever printed: see capture.log beside the plugin's data. Needs
# only bash, sed, grep, awk and the codex command.
set -u

MODE="${1:-end}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# Which CoDNA a session belongs to goes by its folder: see instance.sh, which
# also gives each instance its own data, and reads a field of a hook's input.
# shellcheck source=instance.sh
. "$ROOT/scripts/instance.sh"
# A session is noted once it has this many prompts, or has lasted this long.
MIN_PROMPTS=2
MIN_SECONDS=300

# The log is one file for every instance, and says which each line is about.
log() {
  mkdir -p "$BASE" 2>/dev/null || return 0
  printf '%s %s %s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" "${SERVER#*://}" "$*" >>"$BASE/capture.log" 2>/dev/null
  if [ "$(wc -l <"$BASE/capture.log" 2>/dev/null || echo 0)" -gt 400 ]; then
    tail -n 200 "$BASE/capture.log" >"$BASE/capture.log.tmp" 2>/dev/null && mv "$BASE/capture.log.tmp" "$BASE/capture.log"
  fi
}

# use_instance CWD: the instance this folder belongs to, and its sessions.
# It answers false when the folder is switched off, or has no instance.
use_instance() {
  resolve_instance "$ROOT" "$1"
  [ -n "$SERVER" ] || return 1
  SESSIONS="$DATA/sessions"
  mkdir -p "$SESSIONS" 2>/dev/null
}

# A session id is a file name here: keep it to what an id is made of.
safe_id() { printf '%s' "$1" | tr -cd 'A-Za-z0-9_-'; }

size_of() { wc -c <"$1" 2>/dev/null | tr -d ' '; }

# The run that writes the note is itself a session. It runs with hooks off,
# and is marked, so it can never start another.
[ "$MODE" != work ] && [ -n "${CODNAPLUGIN_CHILD:-}" ] && exit 0

case "$MODE" in
prompt)
  IN="$(cat)"
  id="$(safe_id "$(field session_id "$IN")")"
  [ -n "$id" ] || exit 0
  use_instance "$(field cwd "$IN")" || exit 0
  date +%s >>"$SESSIONS/$id.prompts" 2>/dev/null
  # The model the person is using, which the hook at the end is not told.
  model="$(field model "$IN" | tr -cd 'A-Za-z0-9._:-')"
  [ -n "$model" ] && printf '%s\n' "$model" >"$SESSIONS/$id.model" 2>/dev/null
  exit 0
  ;;

end)
  IN="$(cat)"
  [ "${CODNAPLUGIN_CAPTURE:-on}" = "off" ] && exit 0

  id="$(safe_id "$(field session_id "$IN")")"
  cwd="$(field cwd "$IN")"
  transcript="$(field transcript_path "$IN")"
  [ -n "$id" ] && [ -n "$cwd" ] || exit 0
  use_instance "$cwd" || exit 0
  [ -f "$BASE/off" ] && exit 0

  # Only sessions a person was in. Codex gives one reason for every ending,
  # so the session's own file is asked: its first line says where it was
  # started from, and a headless run (codex exec) says "exec". A session
  # with no file cannot be asked, and is left alone.
  [ -f "$transcript" ] || exit 0
  if [ -z "${CODNAPLUGIN_ALLOW_EXEC:-}" ] && head -n 1 "$transcript" 2>/dev/null | grep -q '"source"[[:space:]]*:[[:space:]]*"exec"'; then exit 0; fi

  if [ -f "$BASE/hold" ] && grep -qx "$id" "$BASE/hold"; then log "held $id (listed in $BASE/hold)"; exit 0; fi

  # Worth a note: more than one prompt, or a long single one.
  prompts="$SESSIONS/$id.prompts"
  [ -s "$prompts" ] || exit 0
  count="$(wc -l <"$prompts" | tr -d ' ')"
  first="$(head -n 1 "$prompts")"
  lasted=$(($(date +%s) - ${first:-0}))
  if [ "$count" -lt "$MIN_PROMPTS" ] && [ "$lasted" -lt "$MIN_SECONDS" ]; then
    log "left $id alone: $count prompt, ${lasted}s (a note takes $MIN_PROMPTS prompts or ${MIN_SECONDS}s)"
    exit 0
  fi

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
  use_instance "$cwd" || exit 0
  export CODNAPLUGIN_CHILD=1
  CODEX="${CODNAPLUGIN_CODEX:-$(command -v codex 2>/dev/null)}"
  if [ -z "$CODEX" ] || [ ! -x "$CODEX" ]; then log "the codex command is not on PATH: $id not noted"; exit 0; fi
  cd "$cwd" 2>/dev/null || { log "$cwd is gone: $id not noted"; exit 0; }

  # One note at a time for a session.
  lock="$SESSIONS/$id.lock"
  mkdir "$lock" 2>/dev/null || exit 0
  trap 'rmdir "$lock" 2>/dev/null; rm -f "$SESSIONS/$id.last" 2>/dev/null' EXIT

  # The CoDNA connection is the one at this instance's address, whatever it
  # is called: the plugin's own, or one the person had added by hand.
  servers="$("$CODEX" mcp list 2>/dev/null)"
  name="$(printf '%s\n' "$servers" | awk -v u="$SERVER/mcp" '$2 == u { print $1; exit }')"
  case "$name" in
  "") log "Codex has no connection to $SERVER/mcp: $id not noted"; exit 0 ;;
  *[!A-Za-z0-9_-]*) log "the connection's name ($name) cannot be passed to codex: $id not noted"; exit 0 ;;
  esac
  if printf '%s\n' "$servers" | awk -v u="$SERVER/mcp" '$2 == u' | grep -q 'Not logged in'; then
    log "Codex is not signed in to $name (codex mcp login $name): $id not noted"
    exit 0
  fi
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
  prompt="${prompt//\{\{CONNECTION\}\}/$name}"

  # A fork of the session, so the person's own is left as it was, with
  # nothing saved. The person's Codex settings are left out of it, which
  # leaves out their other connections, plugins and hooks; CoDNA's connection
  # is named again here, under the name its sign-in is kept by, with only two
  # tools offered and allowed. No shell, no web, no ChatGPT apps, no helpers,
  # and nothing on disk can be changed. What Codex prints along the way is
  # thrown away: only its last message is kept.
  last="$SESSIONS/$id.last"
  run() {
    : >"$last"
    "$CODEX" exec --ignore-user-config --sandbox read-only fork "$id" "$prompt" --ephemeral --skip-git-repo-check \
      --disable hooks --disable plugins --disable apps --disable shell_tool --disable unified_exec \
      --disable multi_agent --disable image_generation --disable goals --disable view_image \
      -c 'web_search="disabled"' -c 'model_reasoning_effort="low"' \
      -c "mcp_servers.$name.url=\"$SERVER/mcp\"" \
      -c "mcp_servers.$name.enabled_tools=[\"ingest_text\",\"brief\"]" \
      -c "mcp_servers.$name.tools.ingest_text.approval_mode=\"approve\"" \
      -c "mcp_servers.$name.tools.brief.approval_mode=\"approve\"" \
      "$@" -o "$last" </dev/null >/dev/null 2>&1
    cat "$last" 2>/dev/null
  }
  # A smaller model if one is named, and if it cannot take the session, or
  # none is named, the model the person was using.
  model="$(head -n 1 "$SESSIONS/$id.model" 2>/dev/null)"
  out=""
  if [ -n "${CODNAPLUGIN_MODEL:-}" ]; then out="$(run -m "$CODNAPLUGIN_MODEL")"; fi
  case "$out" in
  *NOTE:*) ;;
  *) if [ -n "$model" ]; then out="$(run -m "$model")"; else out="$(run)"; fi ;;
  esac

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
    log "could not note $id: $(printf '%s' "${note:-$out}" | head -c 300)"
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
