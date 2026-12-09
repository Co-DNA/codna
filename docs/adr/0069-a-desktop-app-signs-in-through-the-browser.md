# 0069 · A desktop app signs in through the browser, and gets a session of its own

**Status:** Proposed · 2026-12-10, built on the branch `desktop-sign-in` for the native client
(Co-DNA/codna-gpui) and tested against testidp. Not merged: it waits on Tornike.

## Context

A native desktop client for CoDNA talks to the same REST API as the web app, with the same
session cookie. A password sign-in works: it posts to `/api/auth/login` like the login page does.
Single sign-on doesn't. It ends in a session cookie set in the browser by `/auth/callback`
([0012](0012-mcp-oauth-resource-server.md) for MCP, the web's own flow in `handlers_sso.go`), and
a desktop app can't read a browser's cookies. On a hosted instance single sign-on is how everyone
signs in, so without this the desktop app is password-only, which in practice means not at all.

RFC 8252 (OAuth for native apps) is the usual answer: the app opens the system browser and listens
on a loopback port for the redirect, with PKCE so only the app that started it can finish.
CoDNA's web client is registered with one redirect address, `/auth/callback`, and the provider
holds no loopback address for it.

## Decision

CoDNA brokers the hand-off itself, so the identity provider needs no new client or redirect
address:

1. The app listens on `127.0.0.1` at a port of its choosing, makes a PKCE verifier and opens
   `/auth/desktop?port=P&challenge=S256(verifier)&state=X` in the person's browser.
2. If the browser isn't signed in, it signs in first: through `/auth/sso?return=…` where single
   sign-on is on, else the login page with `?return=…` (the login page now honours a return path
   on this site). It comes back to the same address.
3. Signed in, the page names the person and asks once: **Continue** or Cancel. Continue is a
   POST, which only CoDNA's own page can make (the session cookie is SameSite=Lax, and a
   cross-site `Sec-Fetch-Site` is refused).
4. CoDNA sends the browser to `http://127.0.0.1:P/callback?code=…&state=X`. The code is signed
   with the session secret, names the person and the challenge, and lasts a minute.
5. The app posts the code and its verifier to `POST /api/auth/desktop/token`. If the verifier
   hashes to the challenge and the code is unspent, CoDNA makes a new session for the app (its
   own, signed out separately from the browser's) and answers as `/api/auth/login` does.

The browser only ever goes back to `127.0.0.1`, on a port from 1024 to 65535, so the page can't be
used to send anyone to another host.

## Consequences

- Single sign-on works in the desktop app, and so does anyone already signed in to the web app in
  their browser: one click on Continue.
- Nothing changes for the identity provider, Keycloak or any other.
- A code is spent in memory on the server that made it. With several servers behind a balancer, a
  code could be traded at two of them within its minute; each trade still needs the verifier,
  which never leaves the app.
- The confirmation page is plain HTML from the server, not the web app: it must work before the
  web app loads and holds no script.

## Alternatives rejected

- **Register a loopback redirect with the provider for a desktop client.** The textbook RFC 8252
  setup, but it needs a new client at every customer's identity provider, by their admins.
- **Copy the cookie by hand,** or a personal token pasted into the app: works, but asks people to
  handle a secret, which the rest of CoDNA avoids ([0012](0012-mcp-oauth-resource-server.md)).
- **A web view inside the app** that watches for the cookie. A web view isn't the person's
  browser: no saved passwords, no passkeys, and RFC 8252 advises against it for good reason.
- **The device flow (RFC 8628)**, a code typed in the browser. It needs the provider to support
  it, and is more steps for a computer that has a browser right there.
