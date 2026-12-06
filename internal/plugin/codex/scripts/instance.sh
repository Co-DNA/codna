#!/usr/bin/env bash
# Which CoDNA a session belongs to, by the folder it runs in. Read by
# context.sh and capture.sh; it prints nothing and runs nothing by itself.
#
# One computer can work for more than one company. A session is noted in the
# CoDNA of the folder it runs in, and is told about that one alone:
#
#   - The plugin's own instance, written into it when it is made, is where a
#     session goes when nothing else is said.
#   - A file named `folders`, beside the plugin's data, says otherwise for
#     the folders it lists, one a line: an instance's address, or the word
#     off, then the folder. Everything under a folder goes with it, and the
#     longest folder that fits wins. A folder of / is every folder.
#
#       https://acme.codna.me /Users/me/work/acme
#       off /Users/me/private
#
#     To note only the folders listed, switch every folder off first:
#
#       off /
#       https://acme.codna.me /Users/me/work/acme
#
# Each instance keeps its own data (the brief it last gave, the sessions it
# has noted), so nothing one company's CoDNA said is shown in a session
# that belongs to another's.

# A string field of a hook's input, which is one flat line of JSON.
field() { printf '%s' "$2" | sed -n "s/.*\"$1\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p" | head -n 1; }

# resolve_instance ROOT CWD sets:
#   BASE    where the plugin keeps its data, with the folders file and the log
#   SERVER  the instance's address, or empty when this folder is off
#   DATA    that instance's own data, under BASE
resolve_instance() {
  local root="$1" cwd="${2%/}" line target folder best=-1 pick=""
  BASE="${CODNAPLUGIN_DATA:-${PLUGIN_DATA:-${CLAUDE_PLUGIN_DATA:-$HOME/.config/codna-plugin-codex}}}"
  SERVER="$(head -n 1 "$root/server" 2>/dev/null)"

  if [ -n "$cwd" ] && [ -f "$BASE/folders" ]; then
    while IFS= read -r line || [ -n "$line" ]; do
      case "$line" in "" | \#*) continue ;; esac
      target="${line%%[[:space:]]*}"
      folder="${line#"$target"}"
      folder="${folder#"${folder%%[![:space:]]*}"}"
      folder="${folder%"${folder##*[![:space:]]}"}"
      [ -n "$folder" ] || continue
      if [ "$folder" = "/" ]; then
        if [ "$best" -lt 0 ]; then best=0; pick="$target"; fi
        continue
      fi
      folder="${folder%/}"
      case "$cwd/" in
      "$folder"/*) if [ "${#folder}" -gt "$best" ]; then best=${#folder}; pick="$target"; fi ;;
      esac
    done <"$BASE/folders"
  fi
  case "$pick" in
  "") ;;
  off) SERVER="" ;;
  *) SERVER="$pick" ;;
  esac
  # A test can name the instance outright.
  SERVER="${CODNAPLUGIN_SERVER:-$SERVER}"
  SERVER="${SERVER%/}"
  # shellcheck disable=SC2034  # DATA is read by the script that sources this
  DATA=""
  if [ -n "$SERVER" ]; then
    # shellcheck disable=SC2034
    DATA="$BASE/$(printf '%s' "${SERVER#*://}" | tr -c 'A-Za-z0-9.-' '_')"
  fi
}
