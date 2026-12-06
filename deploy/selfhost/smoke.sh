#!/usr/bin/env bash
# Checks that `./selfhost up` still gives what its README promises, on a
# throwaway instance: its own Compose project, its own directory and port,
# all removed at the end. It takes a few minutes and needs Docker and curl
# (and python3, to check what registering sends).
#
#     deploy/selfhost/smoke.sh
#
# It does what someone trying CoDNA does, as far as a script can: sets it up,
# asks whether it is ready, and plays an AI tool up to the point where a
# person signs in.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
PORT=${SMOKE_PORT:-18188}
URL=http://localhost:$PORT
export SELFHOST_PROJECT=codna-selfhost-smoke
SELFHOST_DIR=$(mktemp -d)
export SELFHOST_DIR
CONTAINER=${CONTAINER:-docker}

failures=0
ok() { printf '  ok    %s\n' "$1"; }
bad() { printf '  FAIL  %s\n' "$1"; failures=$((failures + 1)); }
check() { if eval "$2" >/dev/null 2>&1; then ok "$1"; else bad "$1"; fi; }
# is <what> <got> <wanted>, and isnt for the opposite.
is() { if [ "$2" = "$3" ]; then ok "$1"; else bad "$1 (got $2)"; fi; }
isnt() { if [ "$2" != "$3" ]; then ok "$1"; else bad "$1 (got $2)"; fi; }

cleanup() {
	"$CONTAINER" compose -p "$SELFHOST_PROJECT" down --volumes --remove-orphans >/dev/null 2>&1 || true
	rm -rf "$SELFHOST_DIR"
}
trap cleanup EXIT

# Names selfhost.env sets, exported here as a shell might have them for
# something else: the instance must run with its own.
export TYPESENSE_API_KEY=from-the-shell ORG_NAME="From the shell"

echo "Setting up a throwaway CoDNA at $URL ..."
out=$("$ROOT/selfhost" up --address "localhost:$PORT" --org "Smoke Test" --email first@example.com --name First 2>&1) ||
	{ printf '%s\n' "$out" | tail -n 30; echo "FAIL  ./selfhost up"; exit 1; }

echo "The instance:"
check "it says it is ready" "curl -fsS $URL/readyz | grep -q '\"ready\":true'"
check "it names the organisation" "curl -fsS $URL/version | grep -q '\"org_name\":\"Smoke Test\"'"
check "the sign-in page is served" "curl -fsS $URL/login | grep -qi '<html'"
case $out in *"Sign in as    first@example.com"*) ok "it printed the first person's sign-in" ;; *) bad "it printed the first person's sign-in" ;; esac
case $out in *"Password      "*) ok "with a password to change" ;; *) bad "with a password to change" ;; esac

echo "Signing in, as an AI tool finds it:"
issuer=$URL/id/realms/codna
meta=$(curl -fsS "$URL/.well-known/oauth-protected-resource" || true)
case $meta in *"\"$issuer\""*) ok "CoDNA names its identity provider" ;; *) bad "CoDNA names its identity provider" ;; esac
disco=$(curl -fsS "$issuer/.well-known/openid-configuration" || true)
case $disco in *"\"issuer\":\"$issuer\""*) ok "the identity provider answers at that address" ;; *) bad "the identity provider answers at that address" ;; esac
case $disco in *'"registration_endpoint"'*) ok "it lets AI tools register themselves" ;; *) bad "it lets AI tools register themselves" ;; esac

register() {
	curl -sS -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' \
		-d "{\"client_name\":\"Smoke\",\"redirect_uris\":[\"$1\"],\"grant_types\":[\"authorization_code\",\"refresh_token\"],\"response_types\":[\"code\"],\"token_endpoint_auth_method\":\"none\"}" \
		"$issuer/clients-registrations/openid-connect"
}
is "a tool returning to this machine registers" "$(register http://localhost:33418/callback)" 201
is "a tool returning to claude.ai registers" "$(register https://claude.ai/api/mcp/auth_callback)" 201
isnt "a tool returning anywhere else is refused" "$(register https://elsewhere.example/callback)" 201
is "CoDNA refuses a tool that has not signed in" \
	"$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H 'Content-Type: application/json' -d '{}' "$URL/mcp")" 401

echo "A stranger, with the address and nothing else:"
# Registers a client for itself with a service account, asking for a mapper
# that would put a name of its choosing in the token as a verified email:
# a token that reads as a person's.
mapper='{"name":"as email","protocol":"openid-connect","protocolMapper":"oidc-usermodel-property-mapper","config":{"user.attribute":"username","claim.name":"email","jsonType.label":"String","access.token.claim":"true"}}'
stranger() {
	curl -sS -H 'Content-Type: application/json' \
		-d "{\"clientId\":\"$1\",\"publicClient\":false,\"serviceAccountsEnabled\":true,\"standardFlowEnabled\":false,\"redirectUris\":[],\"protocolMappers\":[$2]}" \
		"$issuer/clients-registrations/default"
}
shaped=$(stranger smoke-stranger "$mapper" || true)
case $shaped in *'"secret"'*) bad "a client that registers itself gets no claims of its own" ;; *) ok "a client that registers itself gets no claims of its own" ;; esac
# Without the mapper it may register, and its service account gets a token for
# CoDNA. That token is nobody's: CoDNA takes one only from someone it knows.
plain=$(stranger smoke-stranger-plain "" || true)
secret=$(printf '%s' "$plain" | sed -n 's/.*"secret":"\([^"]*\)".*/\1/p')
if [ -n "$secret" ]; then
	token=$(curl -sS -u "smoke-stranger-plain:$secret" -d grant_type=client_credentials "$issuer/protocol/openid-connect/token" |
		sed -n 's/.*"access_token":"\([^"]*\)".*/\1/p')
	is "and its own token is nobody's at the API" \
		"$(curl -sS -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $token" "$URL/api/auth/me")" 401
	is "nor at /mcp" \
		"$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H "Authorization: Bearer $token" -H 'Content-Type: application/json' -d '{}' "$URL/mcp")" 401
else
	ok "and it is given no service account at all"
fi

echo "Looking after it:"
added=$("$ROOT/selfhost" add-person second@example.com "Second" 2>&1 || true)
case $added in *"second@example.com can sign in"*) ok "add-person gives someone a sign-in" ;; *) bad "add-person gives someone a sign-in" ;; esac
again=$("$ROOT/selfhost" up 2>&1) || true
case $again in *"CoDNA is running at $URL"*) ok "up, run again, leaves it running" ;; *) bad "up, run again, leaves it running" ;; esac
case $again in *"Password      "*) bad "and prints no password the second time" ;; *) ok "and prints no password the second time" ;; esac
backup=$(mktemp -d)
chmod 755 "$backup"
"$ROOT/selfhost" backup "$backup" >/dev/null 2>&1 || true
check "backup writes the databases, the files and the secrets" "ls $backup/*/databases-*.sql.gz $backup/*/files-*.tar.gz $backup/*/selfhost-*.env"
check "into a folder of its own, that only its owner opens" "[ \"\$(ls -ld $backup/* | cut -c1-10)\" = drwx------ ]"
check "and leaves the folder it was given as it was" "[ \"\$(ls -ld $backup | cut -c1-10)\" = drwxr-xr-x ]"
rm -rf "$backup"

echo "How it runs:"
of() { "$CONTAINER" inspect --format "$2" "$("$CONTAINER" compose -p "$SELFHOST_PROJECT" ps -q "$1")" 2>/dev/null || echo missing; }
case $(of typesense '{{json .Args}}') in '' | *missing* | *api-key*) bad "the search index's key is not on its command line" ;; *) ok "the search index's key is not on its command line" ;; esac
case $(of typesense '{{json .Config.Env}}') in '' | *missing* | *from-the-shell*) bad "it runs with its own secrets, not the shell's variables of the same name" ;; *) ok "it runs with its own secrets, not the shell's variables of the same name" ;; esac
case $(of codna '{{json .HostConfig.CapDrop}}') in *ALL*) ok "CoDNA runs with no capabilities" ;; *) bad "CoDNA runs with no capabilities" ;; esac
case $(of codna '{{json .HostConfig.SecurityOpt}}') in *no-new-privileges*) ok "and can gain none" ;; *) bad "and can gain none" ;; esac

echo "Registering with codna.me:"
case $out in *"./selfhost register"*) ok "up, with nobody at the terminal, says how to register" ;; *) bad "up, with nobody at the terminal, says how to register" ;; esac
check "and sent nothing unasked" "! grep -q '^REGISTER=' $SELFHOST_DIR/selfhost.env"
refused=$(SELFHOST_REGISTER_URL=http://127.0.0.1:9/api/installs "$ROOT/selfhost" register 2>&1) && bad "register fails when codna.me cannot be reached" ||
	ok "register fails when codna.me cannot be reached"
case $refused in *"could not be registered"*) ok "and says so" ;; *) bad "and says so" ;; esac
if command -v python3 >/dev/null 2>&1; then
	# A stand-in for codna.me that keeps what it was sent and answers as it does.
	got=$(mktemp)
	rport=$((PORT + 1))
	python3 - "$rport" "$got" <<'PY' &
import http.server, sys
port, path = int(sys.argv[1]), sys.argv[2]
class H(http.server.BaseHTTPRequestHandler):
    def do_POST(self):
        open(path, "wb").write(self.rfile.read(int(self.headers.get("Content-Length", 0))))
        self.send_response(202); self.send_header("Content-Type", "application/json"); self.end_headers()
        self.wfile.write(b'{"status":"waiting_for_confirmation"}')
    def log_message(self, *a): pass
http.server.HTTPServer(("127.0.0.1", port), H).handle_request()
PY
	listener=$!
	sleep 1
	sent=$(SELFHOST_REGISTER_URL=http://127.0.0.1:$rport/api/installs "$ROOT/selfhost" register 2>&1 || true)
	wait "$listener" 2>/dev/null || true
	case $sent in *"We emailed first@example.com a link"*) ok "register says an email is on its way" ;; *) bad "register says an email is on its way" ;; esac
	body=$(cat "$got")
	rm -f "$got"
	for want in '"email": "first@example.com"' '"name": "First"' '"org": "Smoke Test"' "\"address\": \"$URL\"" '"version": "'; do
		case $body in *"$want"*) ok "it sends $want" ;; *) bad "it sends $want (sent $body)" ;; esac
	done
	check "and remembers that it asked" "grep -q '^REGISTER=\"asked\"' $SELFHOST_DIR/selfhost.env"
else
	ok "(python3 is not here to stand in for codna.me: the sending is not checked)"
fi

echo
if [ "$failures" = 0 ]; then echo "All of it works."; else echo "$failures failed."; exit 1; fi
