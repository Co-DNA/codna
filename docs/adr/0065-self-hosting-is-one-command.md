# 0065 · Self-hosting is one command, with an identity provider beside CoDNA

**Status:** Accepted · 2026-11-30; built the same day. Tornike chose, on 2026-11-30: the identity
provider it brings is Keycloak, as the hosted instances run; it sets up a laptop trial or a server
with a domain name; and it is a script in the repository, run from a clone. Prompted by two other
tools that self-host with one or two commands (in CoDNA's own knowledge base:
`wiki:research/ambient-tela-memstore-what-codna-can-learn`, idea 4).

## Context

CoDNA is one binary beside a Postgres and a Typesense, and three ways of running it are written
down ([0011](0011-oci-containers-and-deployment.md)). Trying it still took six commands, a secret
made by hand, and a decision nobody trying it is ready to make: which identity provider.

That last part is the hard one. CoDNA issues no sign-in tokens
([0012](0012-mcp-oauth-resource-server.md)), so without an identity provider no AI tool connects,
and connecting AI tools is what CoDNA is for. The development setup starts Dex, which cannot
register clients by itself: each AI tool then needs a client id and secret typed in, and the ones
that connect from the internet cannot connect at all. Someone who followed the README got a web
app, and a Connect page whose steps did not work.

The hosted instances have had a setup that works since October: a Keycloak realm for each, where
Claude, ChatGPT, Claude Code and Codex register themselves and sign their person in. Its recipe
lived only in the hosting tooling.

## Decision

**`./selfhost up`, at the root of the repository, sets up and starts a whole CoDNA: the server,
Postgres, Typesense, a Keycloak with a realm set up as the hosted instances' are, and Caddy in
front. It asks for an address, the organisation's name and the first person's email, writes every
secret itself, and can be run again at any time.**

- **One address serves everything.** Caddy sends `/id` to Keycloak and the rest to CoDNA. A laptop
  trial has one port, over plain HTTP, reachable from that machine alone. A server has one domain
  name and one certificate, which Caddy gets and renews.
- **The address is `localhost` or a domain name, never an IP address.** An IP address cannot have
  a certificate, and Keycloak refuses plain HTTP from anywhere but the machine itself.
- **CoDNA shares Caddy's network.** A token names the identity provider by the instance's public
  address, and CoDNA must reach it at that same address to check one. Inside a container
  `localhost` is the container itself; sharing Caddy's network makes the public address mean the
  same thing to CoDNA as to a browser, with no setting in CoDNA for it. On a server the domain
  name points at Caddy there, so sign-in does not depend on the machine reaching its own public
  address.
- **The realm is made by a script, run on every start** (`deploy/selfhost/keycloak-setup.py`, in
  a container of its own, with Python's standard library alone). It is the hosted recipe: a
  scope that names the instance's `/mcp` as every token's audience, a public client for the web
  UI, and registration open to AI tools returning to their own machine or to the services people
  connect CoDNA to.
- **People are added in one place.** Whoever can sign in at the realm has a CoDNA account from
  their first sign-in, so `./selfhost add-person` makes the sign-in and nothing else. With no mail
  server, it prints a password that works once: signing in with it asks for a new one.
- **Keycloak's admin console is not served at the instance's address** on a server, to anyone.
  It and the admin API answer on the machine itself, to be reached through an SSH tunnel; the
  sign-in pages stay public, since the console signs its admin in at the public address. The
  rule does not ask who is calling: behind a load balancer every visitor arrives from the
  balancer, and would look local.
- **Everything written for the instance is in `.selfhost/`**, which git and the image build
  ignore: the answers, the secrets, and the files Compose reads. `./selfhost backup` writes both
  databases, the files and the secrets.
- **Migrations run before the server on every start**, so an upgrade is `git pull` and
  `./selfhost up`.

## Consequences

- Someone trying CoDNA gets, from one command, what a hosted instance has: the web UI, and a
  Connect page whose steps work.
- It uses a little over 1 GB of memory at rest, more than half of it Keycloak's, where CoDNA
  with its Postgres and Typesense alone uses under half a gigabyte. That is the price of AI tools
  connecting with the address alone.
- The realm's recipe is now in two places, here and in the hosting tooling. They can drift. The
  one here is the open one; the hosting tooling should come to use it.
- Keycloak's sign-in pages are its own, with the organisation's name: CoDNA's theme for them is
  in the hosting tooling, not here.
- **Amended 2026-12-06 (Tornike's decision): the script asks, once, whether to register the
  instance with codna.me.** On yes it sends the first person's name and email, the organisation,
  the address and the version, and codna.me emails that person a link to confirm; on anything
  else, and with nobody at the terminal, it sends nothing. This is the one place the open
  repository names codna.me as somewhere to send something, and it is the script that does it, by
  the person's own yes: the server still calls nothing its operator did not configure. A check for
  new versions made by the server itself was considered with it and is not built.
- Nothing is emailed. "Forgot password?" is off, and a lost password is `./selfhost password`.
  Someone who wants mail sets it up in Keycloak's admin console.
- It is one machine with one of everything. The other three ways of deploying stay as they are,
  for clusters and for an identity provider a company already has.
- CoDNA is built from the clone, so it needs no published image, and builds whatever the clone
  holds.

## Alternatives rejected

- **Dex, as in development.** Small and quick, but AI tools cannot register themselves with it,
  so the Connect page's steps fail for everything but a hand-configured Claude Code, and accounts
  live in a config file.
- **CoDNA signing AI tools in itself**, so there is no second program. It reverses
  [0012](0012-mcp-oauth-resource-server.md), puts password handling, token issuing and client
  registration inside CoDNA, and is weeks of security-sensitive work for what Keycloak does today.
- **A setting in CoDNA for where to fetch the identity provider's metadata**, so that it could
  reach Keycloak by an inside address. It changes sign-in code for the sake of one deployment,
  and the address a token names and the address it is checked at stop being the same.
- **An installer downloaded from codna.me**, pulling a ready image. It needs the image public,
  which is not decided, and asks people to run a script they have not read.
- **A realm file imported by Keycloak at start.** It applies once, to a realm that does not exist
  yet: a change to the recipe would never reach an instance already set up.
- **A first-run page in CoDNA for the first person.** With the identity provider holding who can
  sign in, CoDNA has no password to set; Keycloak's own "choose a password" step does it.
