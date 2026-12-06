# Deploying CoDNA

CoDNA is a single static binary. Everything below is a different way of running
that one binary next to a Postgres and a Typesense.

| Strategy | Good for | Guide |
|---|---|---|
| **`./selfhost up`** | Trying it, a small team, one machine. One command sets up everything, the identity provider included | [selfhost/](selfhost/README.md) |
| **Kubernetes** | Existing clusters, HA dependencies | [kubernetes/](kubernetes/) |
| **Helm** | Kubernetes with values-driven config | [helm/codna/](helm/codna/) |
| **systemd** | A VM, bare metal, no containers at all | [systemd/](systemd/) |

## Identity

CoDNA is an OAuth **resource server**: it validates tokens issued by your identity provider and
issues none of its own. Point `CODNA_OIDC_ISSUER` at your IdP and CoDNA discovers the rest,
publishing `/.well-known/oauth-protected-resource` for MCP clients to find.

That means SSO, MFA, central revocation and offboarding all stay where they already live —
disabling someone in your IdP disables their agent. It also means **no identity provider, no MCP**.
[`./selfhost up`](selfhost/README.md) brings one with it: a Keycloak with a realm set up as CoDNA
needs, where AI tools register themselves. For work on CoDNA's own code,
`podman compose --profile dev up -d` starts Dex, so development exercises the same token verifier
as production rather than a bypass that could be left switched on.

The web UI signs people in with an email and password (stored as argon2id hashes), and also
through the identity provider once you give it a client of its own: set `CODNA_OIDC_WEB_CLIENT_ID`
and the login page offers **Continue with SSO**. Register that client at the provider with the
redirect URI `${CODNA_PUBLIC_URL}/auth/callback`, as a **public** client: CoDNA uses PKCE and holds
no secret for it. Only if your provider refuses public clients, set `CODNA_OIDC_WEB_CLIENT_SECRET`
as well. Keep it a different client from the one MCP clients use (`CODNA_OIDC_AUDIENCE`), so an ID
token minted for the web cannot be replayed at `/mcp` or the other way round. An account created
for single sign-on only (`codna bootstrap --sso-only`, `codna people create --sso-only`, a
management token adding someone without a password, or provisioned on first sign-in) has no
password and signs in only this way. See [docs/adr/0012](../docs/adr/0012-mcp-oauth-resource-server.md).

Password sign-in limits itself. After ten failures on one account within fifteen minutes, that
account refuses password sign-ins (`429`, with `Retry-After`) until the oldest failure is fifteen
minutes old, without checking the password; at most two password hashes run at once, since each
takes 64 MiB. The limit is per account, not per address, so it holds behind any proxy, and each
replica counts on its own. Single sign-on is not affected.

The web UI has a **Connect an AI agent** page that gives each person the MCP address and a command
for their client. With a provider whose clients register themselves (Okta, Auth0, Keycloak), the
address is all they need. With one that cannot (Dex, Google), set up a client for MCP clients and
tell CoDNA about it, so the page names it: `CODNA_MCP_CLIENT_ID`, `CODNA_MCP_CALLBACK_PORT` (the
loopback port its redirect URIs allow), and `CODNA_MCP_CLIENT_SECRET_REQUIRED=true` if the client
is confidential. CoDNA never holds that secret or shows it; people get it from whoever runs the
provider, so a public client (PKCE, no secret) is the one to prefer. The same values are on
`GET /api/instance` as an `mcp` object, present whenever the MCP endpoint is on.

**A person arrives at the web sign-in, not with a token.** CoDNA identifies users by
`(issuer, subject)`. With `CODNA_OIDC_WEB_CLIENT_ID` set, the web sign-in is the one place a
subject is first linked to an account, by its email, and where `CODNA_OIDC_AUTO_PROVISION` makes
one; a token an AI tool presents is taken only from a subject linked already, so a new person
signs in to the web app once before connecting a tool. Without it, the first token from a subject
is linked to the account that already has its address, so the token must carry an `email` claim:
a client requesting only `scope=openid` gets a token CoDNA will reject. Request
`openid email profile`. A token never creates a person either way. Rejections are logged with
their reason, so `codna serve` will tell you exactly this rather than returning a bare 401:

```
level=WARN msg="bearer token rejected" reason="unauthenticated: not linked: this sign-in is not linked to an account here yet. Sign in to CoDNA in a browser once, then connect again"
```

**A client that registers itself gets no claims of its own.** A provider that lets clients
register themselves will register one for a stranger too. See that such a client cannot have a
service account whose token carries an `email` it chose: in Keycloak, empty the anonymous client
registration policy *Allowed Protocol Mapper Types*, which `./selfhost up` does for its realm.
CoDNA's rule above holds without it; this stops the token being made at all.

**And the address must be verified.** That first link, and an account made by auto-provisioning,
need `email_verified: true` with the address: an unverified one is only what somebody typed at the
provider, and linking by it would let anyone who can make an account there claim whichever account
here has that address. Keycloak, Dex, Google, Okta and Auth0 send the claim. A provider that never
does, such as Microsoft Entra, can be trusted anyway with `CODNA_OIDC_TRUST_UNVERIFIED_EMAIL=true`,
when every address it holds is one your organisation gave out. Once linked, an identity is found by
its subject and the address no longer matters.

## What CoDNA needs

- **PostgreSQL 17+** — the source of truth. Back this up; nothing else matters as much.
- **Typesense 29+** — a derived index. It can always be rebuilt with `codna reindex`, so it needs no backup.
- **Writable storage** for originals from ingestion.
- **One environment variable file.** There is no config file format. Every setting is in
  [docs/reference/settings.md](../docs/reference/settings.md); [.env.example](../.env.example) is a start.

The binary migrates its own database. `codna migrate up` runs the schema from a
copy embedded at build time, so a deployment never ships migration files or
installs a migration tool, and the schema can never disagree with the code.

## Container runtime

Images are OCI-standard and the build file is a plain `Containerfile`. Use
whichever runtime you have:

```bash
podman build -t codna:dev .                    # daemonless, rootless, Apache-2.0
docker build -f Containerfile -t codna:dev .   # docker looks for Dockerfile unless told
buildah bud -t codna:dev .
```

The image is about 45 MB, based on distroless, and runs as uid 65532 with a
read-only root filesystem. It contains no shell — which means there is nothing
to exec into, and correspondingly little to exploit.

## The Compose file at the root is for development

`compose.yaml` at the root of the repository is what work on CoDNA's own code uses
([CONTRIBUTING.md](../CONTRIBUTING.md)): Postgres, Typesense and, with `--profile dev`, Dex. **It
is not a way to run CoDNA for people.** Its database password, search key and Dex sign-in are
published in this repository, it sets cookies without the Secure flag, and it brings no identity
provider fit for people. So it publishes every port on the machine it runs on alone
(`127.0.0.1`), and should stay that way: a port a container runtime publishes on all interfaces is
reachable from the network whatever the host's firewall says.

`--profile app` adds CoDNA itself, built from the checkout, for looking at the container build on
your own machine; it runs as development does, against a database `make migrate` has already
prepared.

For one machine with containers, [`./selfhost up`](selfhost/README.md) is the Compose route: it
generates every secret, and only its proxy listens. To use an identity provider you already run,
take [Kubernetes](#kubernetes), Helm or [systemd](#vm--bare-metal) below. Should an instance ever start
outside development with one of the development passwords, it says so in its log at startup.

## Kubernetes

```bash
kubectl apply -k deploy/kubernetes/
```

Read [kubernetes/README.md](kubernetes/README.md) before you do: it has the steps around that
command, for a first install and for an upgrade. Three things decide whether this goes well:

**The Secret is yours to make.** The manifests name a Secret, `codna-secrets`, and never create
or change it. Make it out of band, as the README's first step does, or keep it with External
Secrets, Sealed Secrets, or SOPS; `secret.example.yaml` lists its keys. Do not commit real values.

**Migrations run as a Job, not an initContainer.** goose takes no lock by
default, so two replicas starting together could both try to apply the same
migration. On a first install the server restarts until the Job has finished. On an upgrade, run
the Job first and let it finish before the Deployment rolls; the README has the four commands.

**Storage pins you to one replica.** The `local` storage driver writes ingested
originals to a ReadWriteOnce volume, so the Deployment uses `strategy: Recreate`
and `replicas: 1`. This is the constraint that surprises people. To scale out you
need a ReadWriteMany volume (an object-store driver is not built yet) — and note that CoDNA is
otherwise happy with multiple replicas: the outbox worker and scheduler both
claim work with `FOR UPDATE SKIP LOCKED` specifically so replicas neither
double-fire nor drop work.

Postgres and Typesense are **not** in the default kustomization. Use managed
Postgres if you possibly can. `50-dependencies.yaml` has a single-node in-cluster
version for evaluation.

The [Helm chart](helm/codna/README.md) is the same deployment driven by values; its migration runs
as a hook, before the first pod and before each upgrade's.

## VM / bare metal

No containers required. Drop the binary on the host and run it under systemd:

```bash
# 1. a service account with no login and no home
sudo useradd --system --no-create-home --shell /usr/sbin/nologin codna

# 2. the binary
sudo install -m 0755 codna /usr/local/bin/codna

# 3. configuration, readable only by root and codna
sudo mkdir -p /etc/codna
sudo install -m 0640 -o root -g codna deploy/systemd/codna.env.example /etc/codna/codna.env
sudo "${EDITOR:-vi}" /etc/codna/codna.env      # set DATABASE_URL and the secrets

# 4. the unit
sudo install -m 0644 deploy/systemd/codna.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now codna

systemctl status codna
journalctl -u codna -f
```

The unit applies migrations in `ExecStartPre`, so a deploy is: replace the
binary, `systemctl restart codna`. It is also heavily sandboxed —
`ProtectSystem=strict`, an empty capability bounding set, and a syscall filter —
because CoDNA needs nothing beyond outbound network and its own state
directory.

Bind to `127.0.0.1` and terminate TLS in nginx or Caddy in front.

Whatever proxy is in front must pass `GET /api/me/live` through unbuffered: it is a stream of
server-sent events that tells open pages when something changed
([live updates](../docs/architecture.md#live-updates)). CoDNA asks for that itself, with
`X-Accel-Buffering: no` for nginx and a heartbeat every 25 seconds, inside nginx's default
`proxy_read_timeout` of 60; Caddy needs nothing. A proxy that buffers it anyway costs only
liveness: pages then catch up when they are next shown or reloaded. Prefer HTTP/2 (Caddy's default
with TLS, `http2 on;` in nginx): over HTTP/1.1 a browser allows six connections to a site, and each
visible tab's stream holds one.

## Upgrading

1. Read [CHANGELOG.md](../CHANGELOG.md) for the release you are moving to, and the migration notes
   below for every migration between your version and it.
2. **Back up Postgres.** Migrations are not automatically reversible in
   production, and revision history is kept forever precisely because it is not
   recoverable once lost.
3. `codna migrate up` — as a Job, an `ExecStartPre`, or by hand.
4. Roll the binary or image.
5. `codna reindex` only if the changelog says the index format changed.

Typesense never needs a backup. If it is lost or corrupt, rebuild it:

```bash
codna reindex
```

### Past migration 00002: no administrators

Migration `00002_no_administrators` removes the admin role
([docs/adr/0013](../docs/adr/0013-no-administrators.md)). Know what changes before you apply it:

- **Admins stop seeing everything.** They become ordinary people, who see what they created and
  what is shared with them or with a group they are in. Nothing is backfilled: a document a former
  admin could read only because they were an admin needs its creator to share it — with them, with
  a group, or with Everyone.
- **Admin and read service tokens stop working.** The migration revokes them; manage tokens keep
  working. Issue new ones with `codna tokens create <name>` on the host. A backup job that read
  documents through the API (`/api/admin/export`, now gone) moves to a database dump or
  `codna export --all` ([Backups](#backups)).
- **Run the instance with the command line or a manage token.** No person can add people, change
  groups or issue tokens any more, whatever they could do before
  ([Running the instance](#running-the-instance)).
- A group whose slug was `everyone` is renamed to `everyone-` followed by the first eight
  characters of its id; `everyone` now names the built-in group.
- `codna serve` refuses to start until the migration has run, and the migration stops if any
  account has an empty email address, which management reserves.
- `CODNA_ADMIN_EMAIL`, `CODNA_ADMIN_NAME` and `CODNA_ADMIN_PASSWORD` still work for
  `codna bootstrap`; the new names are `CODNA_BOOTSTRAP_EMAIL`, `CODNA_BOOTSTRAP_NAME` and
  `CODNA_BOOTSTRAP_PASSWORD`. Its `--token-scope` now accepts only `manage`, the default, so a
  provisioning script that asked for `read` or `admin` fails until it stops asking.

The migration only adds: `users.role` stays, unread, so the previous binary keeps working against
the new schema while the new one rolls out, and migration 00009 drops it. Rolling 00002 back with
`codna migrate down` reverses it, except that the revoked tokens stay revoked, a renamed group keeps
its new slug, and grants made to Everyone are deleted; run `codna reindex` afterwards.

### Migrations 00003 and 00004: transfer and quarantine

Both only add: `document_owner_changes` for handing on a departed person's documents, and
`documents.quarantined_at` with `document_quarantines` for break-glass
([Running the instance](#running-the-instance)). Rolling 00004 back refuses while any document is
quarantined — that would put a held document back into circulation with the record of why gone —
so release them first (`codna documents find --quarantined`, then `codna documents release <id>`).

### Migration 00005: keeping a moved link

Adds one nullable column, `document_links.kept_at`, which records that someone kept a moved link
as written ([docs/linking.md](../docs/linking.md#rename-and-move)). It changes only the catalog and
rewrites no rows; it gives up after five seconds rather than wait behind a long transaction, so if
it fails on a busy instance, run it again. The previous binary keeps working against it. Rolling it
back drops the column, and kept links are asked about again.

From this release, links written inside raw documents are no longer listed as decisions or
announced when their target moves: raw is never edited, so those questions had no answer. People
who had such items in their inbox see them go.

### Migration 00006: retries that wait

Adds `events.retry_at` and `events.handled_by`: a failed event now waits before its next attempt,
doubling from thirty seconds to an hour over ten attempts, and a retry runs only the consumers that
failed ([docs/architecture.md](../docs/architecture.md#the-event-spine)). Both only add columns; the
previous binary keeps working against them. An event already dead-lettered under the old limit of
three attempts comes back on its own, since the limit is now ten.

From this release, over HTTPS the session cookie is `__Host-codna_session`, and a browser's write
is accepted only from the instance's own pages. Everyone signs in once more after the upgrade.

### Migration 00009: no role column

Drops `users.role` and its type, `user_role`, unread since 00002. It is the first migration that
takes something away, so check what you would go back to: every release runs against it, as does
any build from 2026-10-15 on, but an earlier build names the column in every query about people
and fails. From a build that old, go back with the dump from step 2, not by rolling the image back.
Rolling 00009 back brings the column back with everyone a member.

### Migrations 00010 to 00071: nothing to do by hand

Each of these adds tables, columns or indexes, or fills in rows the new code reads (00071 empties
two links nothing reads); none drops or renames anything the release before it reads, so `codna migrate up` is the whole step and rolling
the image back lands on a binary that still works. Each migration file opens with a comment saying
what it adds and why.

Several releases in this range changed what the search index stores. Coming from a version more
than a release or two back, run `codna reindex` once after the upgrade: it builds a new collection
from Postgres and swaps to it, so search stays up while it runs.

## Backups

**Back up Postgres, and the storage for ingested originals.** A database dump (`pg_dump`, or your
managed database's snapshots) holds everything CoDNA knows: documents and every revision, grants,
links, people, groups, automations and the management audit. The original files behind `raw`
documents live in storage (`CODNA_STORAGE_PATH` with the `local` driver), not in the database.
Typesense needs no backup; `codna reindex` rebuilds it.

**`codna export --all`**, on the host, writes every document as markdown with frontmatter, whoever
can read it — with `--with-history`, every revision too, and the originals beside their
conversions. It is a copy that opens without CoDNA, and the way to move to another instance. It
carries no grants, people or automations, so it complements a database dump rather than replacing
one. It is the only read in CoDNA that no permission bounds, which is why no API call or token can
make it ([docs/export.md](../docs/export.md)).

A person can download what they can read (`GET /api/me/export`). Nothing over the API exports
everything.

## Observability

Unauthenticated, for the platform:

- `GET /healthz` — liveness. Checks only that the process is up. It deliberately
  does not check Postgres: a database blip should not cause every pod to restart.
- `GET /readyz` — readiness. Checks Postgres and Typesense, so a pod that cannot
  serve is pulled from the Service instead of returning errors. A failed check
  reads `unavailable`; why it failed is in the log.
- `GET /version` — the running build and the organisation name.

For management — a management token, or `codna status` and `codna events` on
the host:

- `GET /api/admin/status` — counts of documents by space (live and tombstoned),
  people, groups, automations, failed ingestions, storage bytes, the outbox
  backlog and dead-letter count, uptime, when maintenance last ran, and the
  non-secret settings. Everything a dashboard needs; nothing worth stealing,
  and no content.
- `GET /api/admin/events/dead` and `POST /api/admin/events/{id}/retry` — the
  events the outbox worker gave up on, with their last error, and a way to
  hand one back once its cause is fixed.

Logs are JSON when `CODNA_ENV != development`, text otherwise.

## Running the instance

No person runs a CoDNA from inside it — not the first one, not anyone. Adding
people, changing groups, issuing tokens, reading the status and retrying dead
letters belong to **management**, a built-in principal that never reads a
document ([docs/adr/0013](../docs/adr/0013-no-administrators.md)). So do the
two things it does about documents, without reading them: handing on what
someone who left owned, and break-glass — taking a reported document out of
circulation. You act as management in one of two ways: the `codna` command on
the host, or a management token against the REST API. Every change either one
makes is recorded in the management audit.

### The first person

```bash
codna bootstrap you@example.com               # prompts for a password
codna bootstrap you@example.com --sso-only    # no password: signs in through the identity provider
TOKEN=$(codna bootstrap you@example.com --sso-only --service-token --token-name provisioner)
```

`bootstrap` creates the first person — a person like any other, who sees what
they create and what is shared with them, and runs nothing. It refuses once the
instance has people. With `--service-token` it also issues a management token
and prints it alone on stdout, so a provisioner can capture it and run the
instance before anyone has signed in. For unattended runs the email, name and
password can come from `CODNA_BOOTSTRAP_EMAIL`, `CODNA_BOOTSTRAP_NAME` and
`CODNA_BOOTSTRAP_PASSWORD`.

### On the host

The command line acts as management, with the server's own environment:

```bash
codna people list --all                          # every person, deactivated ones included
codna people create dana@example.com --name Dana # add --sso-only for no password
codna people deactivate dana@example.com         # signs them out; their automations wait
codna people activate dana@example.com
codna people set-password dana@example.com       # signs them out everywhere, and tells them
codna people sign-out dana@example.com           # ends every session they have
codna people transfer dana@example.com --to sam@example.com  # what a deactivated Dana owned
codna people deactivate dana@example.com --transfer-to sam@example.com  # both at once
codna groups create Ops --description "On call"  # slug "ops", or pass --slug
codna groups add ops dana@example.com sam@example.com
codna groups remove ops sam@example.com
codna groups members ops
codna groups list
codna tokens create console --expires-in-days 90 # prints the token alone on stdout
codna tokens list
codna tokens revoke codna_1a2b3c                 # by id, or by the prefix `tokens list` shows
codna documents find --owner dana@example.com --shared-with everyone
codna documents unshare <id> --from everyone     # without --from, every share it has
codna documents quarantine <id> --reason "It holds a password"
codna documents release <id> [--restore-sharing] # shared with nobody unless --restore-sharing
codna status
codna events dead
codna events retry <id>
```

`codna groups rename <slug> <name>` and `codna groups delete <slug>` (which
deletes every grant made to the group) complete the set. `people transfer` moves
documents and automations alike; `--documents=false` or `--automations=false`
leaves one behind. `documents find` also takes `--space` and `--quarantined`, and
prints one page of up to 200 (`--limit`, default 50); the API pages further.
Passwords come from a prompt, or from `CODNA_PERSON_PASSWORD`, which wins when
set, for unattended use. `--json` prints the people, group, member, token and
document lists, and `status`, as JSON.

On Kubernetes, run these with `kubectl -n codna exec -it deploy/codna -- codna …`;
under systemd, as the service user with its environment file loaded
([systemd/](systemd/README.md)).

The command line is also where anyone recovers. It may set a password a token
may not — on an instance with single sign-on, or for an account that has none —
because whoever can run it already holds the database.

### Management tokens

For a console or other tooling, `codna tokens create <name>` on the host issues
a management token (`codna_…`), and a token can issue others. A token has one of two
scopes: `manage`, which acts as management, or `watch`, which only reads status and usage
(`codna tokens create <name> --scope watch`). It is shown once, stored as SHA-256, and
lasts until it is revoked or expires. Send it as `Authorization: Bearer <token>`;
`/mcp` does not accept it.

| Endpoint | Does |
|---|---|
| `GET /api/auth/me` | Who the credential is: `kind: "management"`, `via: "token"`, and its `token_id` |
| `GET /api/instance` | Which CoDNA this is: instance id, organisation name, public URL, version, `capabilities` |
| `GET /api/users`, `POST /api/users` | List people; add one (`email`, `name`, and `password` where allowed) |
| `GET /api/users/{id}` | A person, and what they own: live and trashed documents, automations on and off |
| `POST /api/users/{id}/active` | Deactivate or reactivate (`{"active": false}`) |
| `POST /api/users/{id}/password` | Set a password, within the rules below |
| `POST /api/users/{id}/sessions/revoke` | Sign someone out everywhere |
| `POST /api/users/{id}/transfer` | Hand what a deactivated person owns to someone active: `{"to": "<email or id>"}`, and `"documents": false` or `"automations": false` to leave one behind |
| `GET /api/groups`, `POST /api/groups` | List groups with their sizes; create one (`name`, `slug`, `description`) |
| `PATCH /api/groups/{id}`, `DELETE /api/groups/{id}` | Rename or describe a group; delete it and every grant made to it |
| `GET`, `POST`, `DELETE /api/groups/{id}/members` | Membership: `POST` takes `{"user": "<email or id>"}`, `DELETE` takes `?user=` |
| `GET /api/tokens`, `POST /api/tokens`, `DELETE /api/tokens/{id}` | Tokens (`name`, `expires_in_days`) |
| `GET /api/admin/status`, `GET /api/admin/events/dead`, `POST /api/admin/events/{id}/retry` | [Status and dead letters](#observability) |
| `GET /api/manage/audit` | What management has done, newest first; filter by `user`, `document` or `action`, page with `before` |
| `GET /api/manage/documents` | Find documents by metadata: `owner`, `space`, `status`, `deleted`, `quarantined`, `shared_with` (`everyone`, `group:<slug>`, an email, `any` or `none`), `created_after`, `created_before`, `updated_after`, `updated_before` (a date or an RFC 3339 time), `limit` (up to 200, default 50); page with `after=<next>` |
| `GET /api/manage/documents/{id}` | One document's metadata, with its quarantines and owner changes |
| `DELETE /api/manage/documents/{id}/access?principal=` | Take a share away: `everyone`, `group:<slug>` or an email; every share without `principal` |
| `POST /api/manage/documents/{id}/quarantine` | Take a document out of circulation: `{"reason": "…"}`, required, and shown to its owner |
| `POST /api/manage/documents/{id}/release` | End a quarantine; `{"restore_sharing": true}` gives the shares back, `false` leaves it unshared |

The document routes answer with metadata only — id, space, status, owner, dates,
who a document is shared with — never a title, a path, a slug, tags or content.
A release that gives shares back skips people since deactivated and groups since
deleted, and lists them under `skipped`. The full rules are in
[docs/permissions.md](../docs/permissions.md#break-glass-without-reading).

A management token gets 403 from every route that reads or writes the knowledge
base — documents, search, sharing, ingestion, automations, the inbox, export.
A person gets 403 from every route above except `GET /api/auth/me`,
`GET /api/instance` and the two group listings.

**Passwords.** A token never sets a password on an instance whose web UI signs
in through the identity provider (`CODNA_OIDC_WEB_CLIENT_ID` set) — add people
there without one — and never gives one to an account that has none. A reset
signs the person out everywhere and puts a notice in their inbox.

The `/api/admin/…` and `/api/users/…` paths predate management and are kept so
tooling written against an earlier release keeps working. `POST /api/users`
still accepts `"role": "member"` for one release and refuses any other role, and
`POST /api/users/{id}/role` answers 410 Gone. A tool can tell a core without
administrators by `management` in the `capabilities` of `GET /api/instance`;
`transfer` and `break_glass` there name the two features above.
The rules in full are in [docs/permissions.md](../docs/permissions.md#management).

## Maintenance

Three things are time-bounded and the server reclaims them itself, hourly,
under a Postgres advisory lock so several replicas do not do it at once:
processed outbox events older than `CODNA_EVENT_RETENTION`, expired sessions,
and tombstoned documents past `CODNA_PURGE_AFTER` — except those somebody still
has an undecided broken link to. Revision history is never touched. The status
endpoint reports when maintenance last ran.
