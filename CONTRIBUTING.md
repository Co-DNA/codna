# Contributing to CoDNA

Thanks for looking. CoDNA is small enough that one person can hold it in their head, and the
aim is to keep it that way: every change should leave the next reader with less to figure out,
not more.

## Before you start

- **Bugs and small fixes:** open a pull request. A failing test that shows the bug is the best
  first commit.
- **Features and behaviour changes:** open an issue first and say what you want to do and why.
  CoDNA has a spec in `docs/` and one architectural decision record per decision in
  `docs/adr/`; a change that contradicts one of those needs the record amended, not silently
  bypassed.

## Setting up

You need Go 1.27, Node 22, and a container runtime (podman or docker) for Postgres and
Typesense. This runs the server from source; to only try CoDNA, `./selfhost up` is one command
([deploy/selfhost/](deploy/selfhost/README.md)).

```bash
cp .env.example .env               # then set CODNA_SESSION_SECRET (openssl rand -hex 32)
make up                            # Postgres + Typesense   (CONTAINER=docker to use docker)
podman compose --profile dev up -d # Dex, only if you want MCP login to work locally
make migrate
make release                       # the web UI, then a binary with it inside (make build alone has no UI)
set -a; . ./.env; set +a           # make reads .env by itself; the binary run by hand does not
./bin/codna bootstrap              # the first person, CODNA_BOOTSTRAP_EMAIL in .env; asks for a password
make seed                          # imports docs/ as a working corpus, owned by that person
make run
```

`make help` lists every target.

Two things about a development database that are easy to trip over:

- **Recreating the database without `make reset`** (re-running migrations, re-seeding) leaves
  Typesense holding entries keyed by the old document ids, and search shows every page twice.
  Run `./bin/codna reindex` after it; the index is derived and rebuilds in seconds.
- **The `documents (space, path)` index was added to `00001_init.sql` in place**, as that file's
  header allowed before a release. A database created before it needs `make reset`, or the index
  added by hand.

**Schema changes are new migration files now.** Since 2026-10-06 a production instance holds real
data on this schema, so `00001_init.sql` is never amended again: every change is the next
`db/migrations/000NN_<what>.sql`, with a Down that reverses it. A deployed database has already
applied 00001 and would never see an edit to it.

**A migration must keep the previous release working on the new schema.** Upgrades migrate while
the old server is still serving — the Helm chart's pre-upgrade hook, the Kubernetes migrate Job, a
hosted rollout — and rolling back by image runs the old binary against the new schema. So a change
that removes or renames something comes in two halves: *expand* now, adding what the new code needs
and leaving what the old code reads; *contract* in a later release, once no supported binary reads
it. `00002_no_administrators.sql` is an expand: it adds `users.kind` and leaves `users.role` in
place, unread, for a later migration to drop. `internal/store/migrations_test.go` takes every
migration down and up again; a migration that rewrites existing rows deserves a round trip of its
own on data shaped like a real instance, as 00002 has there.

The web UI's dependencies live in `web/package.json`; `make web` and `make release` run `npm`
for you. CodeMirror stays off the reading path: it is loaded only for someone who can edit the
page in front of them, after it has rendered (`web/src/lib/editor/load.ts`), and a browser test
checks that a reader's page never fetches it. Anything a reading page imports from
`web/src/lib/editor/` must not import CodeMirror (`anchor.ts`, `diff.ts`, `load.ts` do not).
`make web-test` runs the web UI's unit tests (vitest), for what is pure logic.

## Running the tests

```bash
make test                          # Go, with -race
make e2e                           # browser tests; needs `make release && ./bin/codna serve`
```

The browser tests sign people in with passwords, so the instance they run against has web single
sign-on off and the first person's password known to them: leave `CODNA_OIDC_WEB_CLIENT_ID` empty
in `.env`, set `CODNA_BOOTSTRAP_PASSWORD=a-very-long-admin-password` before `codna bootstrap`, and
run `npx playwright install chromium` in `web/` once.

**The integration tests skip silently when Postgres is not reachable** and the packages still
report `ok`. Before trusting a green run, count what ran:

```bash
go test ./... -count=1 -v | grep -cE '^\s*--- PASS'
go test ./... -count=1 -v | grep -cE '^\s*--- SKIP'   # expect 0 with everything up
```

Each package gets its own database (`internal/testdb`), so packages can run in parallel.
The Typesense tests use a per-run collection alias for the same reason.

## Conventions the CI checks

- `gofmt` clean, `go vet` clean.
- SQL is hand-written in `db/queries/` and compiled with `sqlc generate` into
  `internal/store/sqlcgen/`. Commit the generated code; CI fails if it is stale. Use sqlc 1.31.1,
  as CI does (`go install github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1`): another version rewrites
  every generated file.
- The web UI passes `npx svelte-check --threshold error`.
- After adding, removing or upgrading a dependency, in `go.mod` or `web/package.json`, run
  `make notices` and commit what changes in `web/static/licenses/`: the licence texts of
  everything built in, which every instance serves at `/licenses/`. CI fails if they are stale.
  Read the diff: it is where a dependency's licence shows.
- A clean clone must build with no steps beyond `go build ./...`. The embedded UI directory
  holds a committed placeholder for exactly this reason; do not remove it.

## Writing code here

- Match the file you are in. Comments explain *why*, and the ones already there are the
  standard: if a decision would surprise a careful reader six months from now, say so next to it.
- Every mutation writes its outbox event in the same transaction. Nothing derived (search, the
  link graph, notifications, automations) is updated inline. See `docs/adr/0009`.
- Permission rules live in `internal/domain` as pure functions and nowhere else. A denied read is
  reported as not-found, never as forbidden.
- Anything a person reads — an HTTP error, an MCP tool result, an automation run record — goes
  through `domain.Message`, so internal error sentinels never reach them.

## Sign your commits

CoDNA uses the [Developer Certificate of Origin](https://developercertificate.org/). Add a
`Signed-off-by` line to each commit (`git commit -s`), which certifies that you wrote the change
or have the right to contribute it under the Apache-2.0 license. There is no contributor license
agreement.

## How we treat each other

Everyone taking part is expected to follow the [code of conduct](CODE_OF_CONDUCT.md).

## Reporting a security problem

Please do not open a public issue. See [SECURITY.md](SECURITY.md).
