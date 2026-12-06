#!/usr/bin/env bash
# Make what Codex needs for one CoDNA instance, with the instance's address
# and name written in, the way the instance itself fills in the Claude Code
# plugin it serves.
#
#   build.sh https://acme.codna.me codna-acme /path/to/out
#
# The result, in the folder given:
#
#   plugins/<name>/   the scripts, the log-session skill and the connection
#   hooks.json        the three hooks, with the scripts' paths written in, to
#                     add to the person's own ~/.codex/hooks.json
#   .agents/plugins/  a marketplace of the one plugin, which Codex can add:
#                       codex plugin marketplace add /path/to/out
#
# The hooks are added by hand because Codex (0.173) does not run a plugin's
# own hooks: the marketplace brings the skill and the connection only. The
# hooks point at the scripts in this folder, so it has to stay where it is.
# See README.md beside this file.
#
# A prototype: the instance does not serve this yet.
set -eu

SERVER="${1:?give the address of the instance, like https://acme.codna.me}"
NAME="${2:?give a name for the plugin, like codna-acme}"
OUT="${3:?give a folder for the marketplace}"
SERVER="${SERVER%/}"
HERE="$(cd "$(dirname "$0")" && pwd)"
PLUGIN="$OUT/plugins/$NAME"

case "$NAME" in *[!a-z0-9-]* | "") echo "the name is lower-case letters, digits and hyphens" >&2; exit 1 ;; esac
case "$SERVER" in https://*) ;; *) echo "the address must be https" >&2; exit 1 ;; esac

rm -rf "$PLUGIN"
mkdir -p "$PLUGIN" "$OUT/.agents/plugins"
# The hooks name the scripts by their whole path, which goes into JSON and
# into a shell command as it is.
ABS="$(cd "$PLUGIN" && pwd)"
case "$ABS" in *[\"\\\$\`]*) echo "the folder's path must not hold a quote, a backslash, a dollar sign or a backtick" >&2; exit 1 ;; esac
cp -R "$HERE/hooks" "$HERE/scripts" "$HERE/skills" "$PLUGIN/"
for f in plugin.json mcp.json; do
  sed -e "s|{{NAME}}|$NAME|g" -e "s|{{SERVER}}|$SERVER|g" "$HERE/$f" >"$PLUGIN/$f"
done
printf '%s\n' "$SERVER" >"$PLUGIN/server"
chmod +x "$PLUGIN/scripts/"*.sh

cat >"$OUT/.agents/plugins/marketplace.json" <<EOF
{
  "name": "$NAME",
  "interface": {
    "displayName": "CoDNA"
  },
  "plugins": [
    {
      "name": "$NAME",
      "source": {
        "source": "local",
        "path": "./plugins/$NAME"
      },
      "policy": {
        "installation": "AVAILABLE",
        "authentication": "ON_INSTALL"
      },
      "category": "Productivity"
    }
  ]
}
EOF
cat >"$OUT/hooks.json" <<EOF
{
  "hooks": {
    "SessionStart": [
      { "hooks": [{ "type": "command", "command": "\\"$ABS/scripts/context.sh\\"", "timeout": 5 }] }
    ],
    "UserPromptSubmit": [
      { "hooks": [{ "type": "command", "command": "\\"$ABS/scripts/capture.sh\\" prompt", "timeout": 3 }] }
    ],
    "SessionEnd": [
      { "hooks": [{ "type": "command", "command": "\\"$ABS/scripts/capture.sh\\" end", "timeout": 3 }] }
    ]
  }
}
EOF
echo "$OUT"
