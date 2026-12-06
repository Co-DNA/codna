#!/usr/bin/env python3
"""Sets up the identity provider beside a self-hosted CoDNA.

CoDNA issues no sign-in tokens of its own (docs/adr/0012): people and their AI
tools sign in through an identity provider. `./selfhost up` runs a Keycloak for
that, and this script, in a container of its own, gives it one realm, `codna`,
set up as CoDNA needs. It is run again on every `up` and only brings the realm
to what is written here.

    keycloak-setup.py realm                 the realm, its clients and its rules
    keycloak-setup.py person <email> [name] a sign-in, with a password to change
    keycloak-setup.py password <email>      a new password to change, for someone
                                            who lost theirs

It reads KC_URL, KC_ADMIN_USER, KC_ADMIN_PASSWORD, PUBLIC_URL and ORG_NAME
from the environment, answers one line of JSON, and uses nothing outside
Python's standard library.
"""

import json
import os
import secrets
import sys
import time
import urllib.error
import urllib.parse
import urllib.request

REALM = "codna"
# The scopes the realm's discovery document lists (openid is always there).
ADVERTISED_SCOPES = {"profile", "email", "offline_access"}
METADATA_ATTR = "include.in.openid.provider.metadata"
# Where an AI tool that registers itself may send people back to: its own
# machine, or the services people connect CoDNA to.
TRUSTED_HOSTS = ["localhost", "127.0.0.1", "claude.ai", "claude.com", "chatgpt.com"]


class Failed(Exception):
    pass


def answer(**fields):
    print(json.dumps({"ok": True, **fields}))
    sys.exit(0)


class Keycloak:
    def __init__(self):
        self.url = os.environ["KC_URL"].rstrip("/")
        self.token = None

    def call(self, method, path, body=None, form=False, want=(200, 201, 204)):
        headers, data = {}, None
        if body is not None:
            data = urllib.parse.urlencode(body).encode() if form else json.dumps(body).encode()
            headers["Content-Type"] = "application/x-www-form-urlencoded" if form else "application/json"
        if self.token:
            headers["Authorization"] = "Bearer " + self.token
        req = urllib.request.Request(self.url + path, data=data, headers=headers, method=method)
        try:
            with urllib.request.urlopen(req, timeout=30) as r:
                status, raw, location = r.status, r.read(), r.headers.get("Location", "")
        except urllib.error.HTTPError as e:
            status, raw, location = e.code, e.read(), ""
        except (urllib.error.URLError, TimeoutError, ConnectionError) as e:
            raise Failed(f"Keycloak did not answer: {getattr(e, 'reason', e)}")
        if status not in want:
            # Keycloak's own words, short. No call made here answers an error
            # with a password or a token.
            raise Failed(f"Keycloak answered {method} {path.split('?')[0]} with {status}: {raw.decode(errors='replace')[:200]}")
        try:
            return status, (json.loads(raw) if raw else None), location
        except ValueError:
            return status, None, location

    def login(self):
        """Signs in as the admin account `./selfhost up` made, waiting while
        Keycloak finishes starting."""
        last = None
        for _ in range(60):
            try:
                _, tok, _ = self.call("POST", "/realms/master/protocol/openid-connect/token", {
                    "grant_type": "password", "client_id": "admin-cli",
                    "username": os.environ["KC_ADMIN_USER"], "password": os.environ["KC_ADMIN_PASSWORD"]},
                    form=True, want=(200,))
                self.token = tok["access_token"]
                return
            except Failed as e:
                last = e
                time.sleep(3)
        raise Failed(f"could not sign in to Keycloak as its admin: {last}")

    def user(self, email):
        _, found, _ = self.call("GET", f"/admin/realms/{REALM}/users?exact=true&email={urllib.parse.quote(email)}")
        return found[0] if found else None


def cmd_realm(kc):
    url = os.environ["PUBLIC_URL"].rstrip("/")
    org = os.environ.get("ORG_NAME") or "CoDNA"
    a = f"/admin/realms/{REALM}"
    settings = {
        "realm": REALM, "enabled": True, "displayName": org,
        # People are added by whoever runs the instance (`./selfhost
        # add-person`), never by signing themselves up.
        "registrationAllowed": False, "loginWithEmailAllowed": True, "duplicateEmailsAllowed": False,
        # "Forgot password?" sends an email, and no mail server is set up
        # here: `./selfhost password` gives someone a new one.
        "resetPasswordAllowed": False, "verifyEmail": False, "rememberMe": True,
        # What a person may choose as their password: Keycloak's default is
        # anything, one character included. The one-time passwords printed
        # here are 12 characters, so they pass.
        "passwordPolicy": "length(12) and notUsername and notEmail",
        "bruteForceProtected": True, "failureFactor": 10, "permanentLockout": False,
        "maxFailureWaitSeconds": 900, "waitIncrementSeconds": 60,
    }
    status, _, _ = kc.call("GET", a, want=(200, 404))
    made = status == 404
    if made:
        kc.call("POST", "/admin/realms", settings, want=(201,))
    else:
        kc.call("PUT", a, settings)

    # Every access token names the instance's /mcp as its audience. An AI tool
    # that registered itself has a client id of its own, so the audience
    # cannot be the client: a scope every client gets carries it.
    _, scopes, _ = kc.call("GET", f"{a}/client-scopes")
    scope = next((s for s in scopes if s["name"] == "codna"), None)
    mapper = {"name": "codna audience", "protocol": "openid-connect", "protocolMapper": "oidc-audience-mapper",
              "config": {"included.custom.audience": url + "/mcp", "access.token.claim": "true", "id.token.claim": "false"}}
    if scope is None:
        _, _, location = kc.call("POST", f"{a}/client-scopes", {
            "name": "codna", "protocol": "openid-connect",
            "attributes": {"include.in.token.scope": "false", "display.on.consent.screen": "true",
                           "consent.screen.text": "Your CoDNA knowledge base"},
            "protocolMappers": [mapper]}, want=(201,))
        scope_id = location.rsplit("/", 1)[1]
    else:
        scope_id = scope["id"]
        _, models, _ = kc.call("GET", f"{a}/client-scopes/{scope_id}/protocol-mappers/models")
        for m in models:
            if m["protocolMapper"] == "oidc-audience-mapper":
                m["config"].update(mapper["config"])
                kc.call("PUT", f"{a}/client-scopes/{scope_id}/protocol-mappers/models/{m['id']}", m)
    kc.call("PUT", f"{a}/default-default-client-scopes/{scope_id}", want=(204, 409))

    # The web UI's own client: public, with PKCE, so CoDNA holds no secret for
    # it. /auth/sso is where someone who has just chosen a password goes on to.
    web = {"clientId": "codna-web", "name": org, "publicClient": True, "standardFlowEnabled": True,
           "directAccessGrantsEnabled": False, "redirectUris": [url + "/auth/callback", url + "/auth/sso"],
           "webOrigins": [url], "attributes": {"pkce.code.challenge.method": "S256",
                                               "post.logout.redirect.uris": url + "/*"}}
    _, found, _ = kc.call("GET", f"{a}/clients?clientId=codna-web")
    if found:
        kc.call("PUT", f"{a}/clients/{found[0]['id']}", {**found[0], **web})
    else:
        kc.call("POST", f"{a}/clients", web, want=(201,))

    # An AI tool gets a client by registering itself, with nobody signed in:
    # Claude (claude.ai, the apps, Claude Code), ChatGPT and the rest. Only
    # their own callbacks and loopback ones are taken, and openid is allowed,
    # which every such tool asks for and Keycloak refuses by default.
    _, comps, _ = kc.call("GET", f"{a}/components?type=org.keycloak.services.clientregistration.policy.ClientRegistrationPolicy")
    for c in comps:
        if c.get("subType") != "anonymous":
            continue
        if c["providerId"] == "trusted-hosts":
            c["config"] = {"host-sending-registration-request-must-match": ["false"], "client-uris-must-match": ["true"],
                           "trusted-hosts": TRUSTED_HOSTS}
            kc.call("PUT", f"{a}/components/{c['id']}", c)
        if c["providerId"] == "allowed-client-templates":
            c["config"]["allowed-client-scopes"] = ["openid"]
            kc.call("PUT", f"{a}/components/{c['id']}", c)
        # An AI tool registers with no mappers of its own. Keycloak's default
        # lets a client nobody vouches for map its service account's name
        # into an email claim and say it is verified, which is a token that
        # reads as a person's. None are allowed.
        if c["providerId"] == "allowed-protocol-mappers":
            c["config"]["allowed-protocol-mapper-types"] = []
            kc.call("PUT", f"{a}/components/{c['id']}", c)

    # Discovery names only the scopes an AI tool should ask for. Some register
    # with every scope listed, and a self-registered client is refused the
    # ones meant for services; others add offline_access when it is listed,
    # which is what keeps their sign-in past the browser's.
    _, scopes, _ = kc.call("GET", f"{a}/client-scopes")
    for cs in scopes:
        if cs.get("protocol") != "openid-connect":
            continue
        shown = "true" if cs["name"] in ADVERTISED_SCOPES else "false"
        if (cs.get("attributes") or {}).get(METADATA_ATTR) != shown:
            cs.setdefault("attributes", {})[METADATA_ATTR] = shown
            kc.call("PUT", f"{a}/client-scopes/{cs['id']}", cs)

    # CoDNA keeps one name for a person: Keycloak must not stop anyone at
    # sign-in to ask for two.
    _, profile, _ = kc.call("GET", f"{a}/users/profile")
    for attr in profile["attributes"]:
        if attr["name"] in ("firstName", "lastName"):
            attr.pop("required", None)
    kc.call("PUT", f"{a}/users/profile", profile)
    answer(realm=REALM, made=made, issuer=f"{url}/id/realms/{REALM}")


def temporary_password(kc, user_id):
    """A password that works once: signing in with it asks for a new one."""
    password = secrets.token_urlsafe(9)
    kc.call("PUT", f"/admin/realms/{REALM}/users/{user_id}/reset-password",
            {"type": "password", "value": password, "temporary": True})
    return password


def cmd_person(kc, email, name=""):
    email = email.strip().lower()
    if kc.user(email):
        answer(person=email, made=False)
    # The address counts as verified: whoever runs the instance typed it, and
    # CoDNA links a first sign-in only by a verified address.
    body = {"username": email, "email": email, "emailVerified": True, "enabled": True}
    if name and name.lower() != email:
        # One name in CoDNA; Keycloak has two, and shows the first.
        body["firstName"] = name
    kc.call("POST", f"/admin/realms/{REALM}/users", body, want=(201,))
    answer(person=email, made=True, password=temporary_password(kc, kc.user(email)["id"]))


def cmd_password(kc, email):
    email = email.strip().lower()
    user = kc.user(email)
    if not user:
        raise Failed(f"nobody here signs in as {email}")
    answer(person=email, password=temporary_password(kc, user["id"]))


def main(argv):
    try:
        kc = Keycloak()
        kc.login()
        if argv[1:2] == ["realm"] and len(argv) == 2:
            cmd_realm(kc)
        if argv[1:2] == ["person"] and len(argv) in (3, 4):
            cmd_person(kc, *argv[2:])
        if argv[1:2] == ["password"] and len(argv) == 3:
            cmd_password(kc, argv[2])
        raise Failed("usage: keycloak-setup.py realm | person <email> [name] | password <email>")
    except Failed as e:
        print(json.dumps({"ok": False, "error": str(e)}))
        sys.exit(1)
    except KeyError as e:
        print(json.dumps({"ok": False, "error": f"{e.args[0]} is not set"}))
        sys.exit(1)


if __name__ == "__main__":
    main(sys.argv)
