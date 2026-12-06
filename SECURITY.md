# Security

CoDNA holds company knowledge and enforces who may see it, so a permission bug is a disclosure,
not a glitch. Reports are taken seriously and answered.

For how CoDNA protects what it holds and what it does not protect against, see
[docs/security.md](docs/security.md).

## Reporting

Email **security@codna.me**. Please include the version (`codna version`, or `GET /version`),
what you did, what you expected, and what happened. Encrypting the report is welcome but not
required; ask for a key in a first, content-free message if you want one.

You will get an acknowledgement within three working days, and a fix or a plan within thirty for
anything confirmed. Please give that time before publishing.

Do not open a public issue for a suspected vulnerability.

## What counts

Anything that lets a user see, change, search for, or learn of the existence of a document they
were not granted; anything that lets an automation script exceed its owner's permissions or
escape its sandbox; anything that lets a token or session act as someone else; anything that lets
management learn what a document is called or what it says, or change it; anything that lets a
person run the instance; anything that lets a quarantined document be shared. Denial of service
against a self-hosted instance by an authenticated user is lower priority but still welcome.

## Trust boundaries

What CoDNA defends, and what it deliberately trusts. The rules are in
[docs/permissions.md](docs/permissions.md), the reasoning in
[docs/adr/0013](docs/adr/0013-no-administrators.md).

- **People** see what they created and what is shared with them or with a group they are in. There
  are no administrators; nobody sees everything.
- **Management** — a management token held by a console or other tooling, or the `codna` command on
  the host — runs the instance: people, groups, tokens, status, dead letters. It never reads a
  document's title, path, tags or content, and never changes what one says. It does see every
  document's metadata — owner, space, status, dates, and who it is shared with — and with it can
  take a share away or quarantine a document (break-glass). It can also change *who* may read: add a
  person, change a group's members, reset a password, hand a departed person's documents to someone
  who stays. That is inherent in running an instance, so it is narrowed and made visible rather than
  wished away: a token never sets a password on an instance whose web UI uses single sign-on, and
  never gives one to an account that has none; a reset signs the person out and tells them; joining
  or leaving a group tells them; documents move only away from someone already deactivated, and the
  recipient is told; every change is in the management audit. Treat a management token as what it is
  — a credential that can add a person to your knowledge base.
- **Skill writers** are trusted to instruct other people's AI tools. A skill
  ([docs/skills.md](docs/skills.md)) is a page a connected AI tool is told to follow, so a skill
  reaches someone else only when management has named whoever saved it last as a skill writer.
  Anyone can still write a page, in that folder or elsewhere, and share it; such a page is content
  a tool may read, and CoDNA does not present it as guidance. What a model does with text it reads
  is the model's and its client's to defend.
- **The host is fully trusted.** Whoever can run `codna` with the server's environment, or reach
  Postgres, can set any password and read every document; `codna export --all` exists for backups
  and moves, and each run is recorded in the management audit. Nothing records what is done to the
  database directly. Protect the host, the database and its backups as you would the knowledge base
  itself.
- **Other origins are not trusted, including other hosts under the same domain.** The API accepts a
  write from a browser only when it comes from the instance's own pages (`Sec-Fetch-Site`, or
  `Origin`), and over HTTPS the session cookie is `__Host-codna_session` and the sign-in's own
  cookie `__Host-codna_sso`, which no other host can set or overwrite. Instances hosted side by side under one parent domain cannot drive one another
  through a signed-in person's browser.
- **The identity provider is trusted** to say who someone is. Accounts are matched on
  `(issuer, subject)`, never on email, and with `CODNA_OIDC_AUTO_PROVISION` on, every account the
  provider knows can sign in.
- **A token is not trusted to introduce anyone.** A provider that lets AI tools register themselves
  hands a token to a client nobody vouched for, and may let that client shape the token's claims.
  So a token presented to the API or `/mcp` never creates a person, and where the web app signs in
  through the provider it is taken only from an identity that sign-in linked already. The realm
  recipe in this repository (`deploy/selfhost/keycloak-setup.py`) also refuses a self-registered
  client any claim mapper of its own; a
  provider you configure yourself should do the same.

## What a page can do in the browser

A page shows whatever its author, an agent or an import put in it, so the web UI treats every page
as hostile. The renderer sanitises a page's markdown before it reaches the screen, and diagrams are
sanitised again after Mermaid draws them ([adr/0019](docs/adr/0019-diagrams-are-mermaid-text.md)).
What it takes out is more than what runs. A page is drawn inside the app, at the app's own address,
so a form in a page would be the app's own form: it would post to the API with the reader's session,
and one press on a button stretched over the page would share the reader's folder with whoever wrote
it. A page therefore draws:

- **no form and no control that submits**: `<form>`, `<button>`, `<select>`, `<textarea>` and every
  `<input>` but a task's checkbox go, and what they held stays as text. A checkbox keeps only whether
  it is ticked.
- **no `<style>` block**: its rules would not be the page's, they would apply to the whole app, which
  is how such a button was stretched and how a page could redraw what is around it. Of a `style`
  attribute on the page's own elements, only a short list of declarations stays (colour, alignment,
  weight, size, border, padding), each with a plain value: no position, no address, no function but
  a colour's or `calc`'s.
- **no dialog or popover of its own**: `<dialog>` and the `popover` attributes go and their words
  stay. One written into a page is drawn over it as the app's own would be, and the app's plain-key
  shortcuts stand down while a dialog is open.
- **none of the marks the app writes for itself** (`data-…` attributes saying "this is the page's own
  file", "this is a link to another page"): the app acts on them, so they are taken off what arrives
  and written again by the renderer.
- **no picture, sound or video from the instance's own addresses** but the page's own files: an
  image pointed at the API would have every reader's browser call it, signed in as them, on opening
  the page. The API holds to the same rule whatever drew the request: a read the browser makes to
  draw something (its `Sec-Fetch-Dest` is an image, a sound, a frame) is refused, except on the
  routes the web UI itself loads that way: page files, dashboards' drawings, recordings and the
  pieces read aloud.

The API does not rest on that. Every route that changes something takes, from a caller with no
`Authorization` header, only the bodies the web UI sends: `application/json`; `multipart/form-data`
on the three upload routes, which read files, never fields that say what to do; bytes
(`application/octet-stream`) on the route that takes a recording's pieces; and no body and no type
at all for a write that needs none. Everything else is refused, among it the three kinds of body a
browser's form can send (`application/x-www-form-urlencoded`, `multipart/form-data`, `text/plain`)
and whatever a link's `ping` sends, none of which can carry an `Authorization` header. A JSON body
with anything after it is refused for everyone, since the padding a form adds is how its body was
made to read as JSON. A client with a token is not affected.

Behind both, every response from the web UI carries a Content-Security-Policy, enforced, so that
something which slipped past the sanitiser still cannot run as the person reading. The policy is
built in `web/csp.go`:

```
default-src 'self'; script-src 'self' 'sha256-…' 'sha256-…'; style-src 'self' 'unsafe-inline';
img-src 'self' data: https:; media-src 'self'; object-src 'none'; base-uri 'none';
form-action 'self'; frame-ancestors 'none'
```

- **Scripts** come only from the instance, as built. The page itself has two inline scripts, the
  theme (set before the first paint, so a dark page never flashes white) and SvelteKit's start, and
  they are allowed by their hashes, worked out when the server starts from the page built into the
  binary. Never `'unsafe-inline'` or `'unsafe-eval'`.
- **Styles** may be inline. Mermaid draws a diagram as SVG with a stylesheet of its own and sets
  style attributes, and Svelte and the editor set styles as they go. The policy therefore cannot
  tell a page's styles from the app's: the renderer does, by dropping a page's `<style>` blocks and
  keeping of its `style` attributes only the declarations named above. Nothing in a style runs; a diagram's stylesheet keeps only
  rules scoped to that diagram.
- **Images** come from the instance (a page's files, under `/api/files`), from `data:` URLs, and
  from any `https:` address. Pictures written as a web address stay allowed, because pages written
  elsewhere, and pages agents write, show pictures where they live; refusing them would break pages
  that work everywhere else. The cost is the one an email's remote images have: the picture's host
  learns that someone opened the page, from which IP address and when, and which instance it is on
  (a browser tells another site the instance's address by default, not the page's). Imports keep their images as the page's
  own files, so this applies only to images written as web addresses. Plain `http:` images are
  refused.
- **Everything else** is the instance and nothing else: the API and live updates, fonts, a
  recording's sound and picture, a page read aloud, any frame or worker. Sound and video are named
  in the policy (`media-src 'self'`) so a script cannot play a `blob:` or `data:` URL it made. A meeting's call opens in its own app in a
  tab of its own, so the web UI never connects to the meetings service itself.
- **No plugins** (`object-src 'none'`), no `<base>` to redirect the page's relative addresses, and
  forms that submit only to the instance (and a page has none, above); signing in with single
  sign-on is a link to `/auth/sso`, which redirects, not a form. No other site may show the web UI in a frame (`frame-ancestors
  'none'`), so it cannot be overlaid to steal a click.

A page's files and recordings, opened on their own, have stricter policies still: nothing in them
runs at all ([docs/files.md](docs/files.md#over-http)). A dashboard's drawing is the one page file
whose script runs, and it runs sandboxed in an origin of its own, scripts only, handed only its own
page's data, with no network but three CDNs for libraries and Google Fonts, and hidden while a field
of its page has focus. WebRTC is the one way out no browser policy closes yet: a drawing can tell a
server it was opened, and send its own page's data
([docs/dashboards.md](docs/dashboards.md#serving-the-drawing)). The UI served by Vite in development
(`make dev-web`) has no policy; only the binary sends one. Every browser test fails on a
violation of the policy (`web/e2e/fixtures/test.ts`), so a change that needs another source, or
another inline script, fails there first, and is a change to `web/csp.go` and to this section.

## How a release is built

What a release publishes, the binaries and the container image, is built by
[.github/workflows/release.yml](.github/workflows/release.yml) from the tagged code and nothing
else: on GitHub's runners, which are new for every job; with no cache from any earlier run; only
from a tag on `main`; by actions pinned to a commit. CI's own runs publish nothing and are given
read access only. The release page's text is the version's entry in [CHANGELOG.md](CHANGELOG.md)
at the tag; a version with no entry publishes nothing, though a candidate (`v0.2.0-rc1`) may go
without one. `checksums.txt` beside the binaries lets a download be checked against the release
page; it is not signed.

## Supported versions

The latest tagged release. Fixes are not backported.
