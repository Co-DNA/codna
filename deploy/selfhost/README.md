# Self-hosting in one command

```bash
git clone https://github.com/Co-DNA/codna && cd codna
./selfhost up
```

That is a whole CoDNA: the server, its Postgres and its search engine, an identity provider for
people and their AI tools to sign in through, and a web server in front. All it needs is Docker
(or Podman) with Compose and 2 GB of memory to spare: it uses a little over 1 GB at rest, more
than half of it the identity provider's. The first time takes a few minutes, most of it
downloading images and building CoDNA from the clone; after that it starts in under a minute.

It asks three things:

| Question | What to answer |
|---|---|
| **Address** | `localhost:8080` to try it on this machine, over plain HTTP. Or a domain name, such as `kb.example.com`, for a server: it then serves HTTPS, and gets and renews the certificate itself. |
| **Organisation** | The name people see on the sign-in page and that AI tools are told. |
| **Your email** | The first person. It prints a password that works once; signing in asks you to choose your own. |

The same answers can be given as flags, for a script:

```bash
./selfhost up --address kb.example.com --org "Acme" --email dana@acme.com --name "Dana"
```

Run `./selfhost up` again at any time. It keeps what it wrote, applies what changed, and starts
what is stopped.

## Registering it

The first time, once CoDNA is running, `./selfhost up` asks one more thing: whether to register
this CoDNA with codna.me. It is optional, the answer to anything but `y` is no, and nothing about
CoDNA changes either way. Registered, you are written to when a security fix or a new version is
out, and you can ask for help.

On yes, the script sends this to `https://codna.me/api/installs`, once:

| Sent | From |
|---|---|
| Your email, and your name if you gave one | the first person |
| The organisation's name | as you answered |
| The address | where this CoDNA answers |
| The version | the commit the clone is at |

codna.me then emails that address a link, and the registration counts only once it is followed;
one nobody follows is deleted after a day. Nothing else is sent, and nothing is sent later: it is
this script that sends it, not CoDNA, which has no knowledge of codna.me at all.

- With nobody at the terminal, as in a script, it is not asked and nothing is sent.
  `./selfhost up --register` says yes unasked, and `--no-register` says no.
- `./selfhost register` does it at any time, and shows what it sends first.
- To be taken off the list, write to privacy@codna.me.

## A server

- **Point the name at the machine first**, and open ports 80 and 443. The certificate is asked
  for when it starts, and a name that does not reach the machine gets none.
- **An IP address will not do.** It cannot have a certificate, and AI tools that connect from the
  internet (claude.ai, ChatGPT) need HTTPS.
- `--acme-email` gives the certificate authority an address to warn at. It is optional.
- **The identity provider's admin console is not served at the instance's address**, to anyone.
  From your own machine: `ssh -L 9080:127.0.0.1:9080 <the server>`, then open
  `http://localhost:9080/id/admin/`. The account is `admin`, and its password is
  `KEYCLOAK_ADMIN_PASSWORD` in `.selfhost/selfhost.env`. It signs you in at the instance's public
  address and comes back. On a laptop trial it is at `/id/admin/` of the instance's address.
  Keycloak calls this account temporary and says so at the top of the console: make an admin
  account of your own there, then delete it.
- **Behind a load balancer**, the balancer must pass port 80 through, not redirect it, since the
  certificate authority asks for its proof there, and send HTTPS on to port 443 under the
  instance's own name.
- **On Rocky, AlmaLinux or RHEL 10**, a minimal install lacks what Docker sets its network up
  with, and Docker does not start: `dnf install iptables-nft`, then restart `firewalld` and
  `docker`.

## People

One place holds who can sign in: the identity provider. Whoever can sign in there has an account
in CoDNA from their first sign-in to the web, and from then on signs in to their AI tool with the
same password. An AI tool connected before that first sign-in is refused, and says to sign in to
CoDNA in a browser once.

```bash
./selfhost add-person sam@acme.com "Sam"    # prints a password that works once
./selfhost password sam@acme.com            # a new one, for someone who lost theirs
```

There is no mail server here, so nothing is emailed: send the password yourself. It works once.
The password a person then chooses is at least 12 characters, and not their email.
Signing in with it asks for a new one, which only that person knows.

A person in CoDNA sees what they made and what was shared with them; nobody sees everything
([docs/adr/0013](../../docs/adr/0013-no-administrators.md)). Groups, taking someone's access away
and the rest of running the instance are the `codna` command's, inside the running container:

```bash
# podman compose, if that is what you use
docker compose -p codna-selfhost exec codna codna groups create Ops
docker compose -p codna-selfhost exec codna codna groups add ops sam@acme.com
docker compose -p codna-selfhost exec codna codna people deactivate sam@acme.com
```

[Running the instance](../README.md#running-the-instance) lists them all. To stop someone signing
in at all, also disable them in the identity provider's admin console.

## AI tools

Sign in, then open **Connect an AI agent**: it gives the address and the steps for Claude,
ChatGPT, Claude Code and the others. They need nothing set up for them here. Each registers
itself with the identity provider and signs its person in
([docs/connect.md](../../docs/connect.md)).

On a laptop trial, only tools on the same machine reach it: Claude Code, Codex, the desktop apps.
claude.ai and ChatGPT connect from the internet, so they need a server with a domain name.

## Looking after it

```bash
./selfhost status           # what is running, and whether CoDNA is ready
./selfhost logs codna       # or keycloak, caddy, postgres, typesense
./selfhost backup           # into a new folder in .selfhost/backups, or in a directory you name
./selfhost down             # stop; the data stays
```

- **Back it up, and copy the backup off the machine.** Each backup is a folder of its own, which
  only you can open, made inside the directory named; that directory is left as it was. It holds
  three files, none of them encrypted: both databases
  (CoDNA's, and the identity provider's, which is who can sign in), the files behind pages, and
  the secrets. Without `CODNA_SECRETS_KEY` from the secrets, the addresses and keys that
  connections keep cannot be read.
- **To upgrade:** `./selfhost backup`, `git pull`, `./selfhost up`. It rebuilds CoDNA and applies
  the schema changes before the new build starts.
- **To change a setting**, put it in `.selfhost/codna.extra.env`, one `KEY=value` a line, and run
  `./selfhost up`. [Every setting](../../docs/reference/settings.md) is listed. `codna.env` beside
  it is rewritten each time.
- **To change the address or the organisation's name**, give it again: `./selfhost up --address
  kb.example.com`. AI tools connected at the old address need connecting again.
- **To remove everything**, data included: `./selfhost down`, then
  `docker compose -p codna-selfhost down --volumes`, then delete `.selfhost/`.

## What it sets up

Five containers, in one Compose project called `codna-selfhost`
([compose.yaml](compose.yaml)):

| Container | What it is |
|---|---|
| `caddy` | The only one reachable from outside. It sends `/id` to the identity provider and the rest to CoDNA. On a laptop it listens on this machine alone. |
| `codna` | CoDNA, built from this clone. It runs with its files read-only and no Linux capabilities. |
| `postgres` | Two databases: CoDNA's, and the identity provider's. |
| `typesense` | The search index. It is rebuilt from Postgres and needs no backup. |
| `keycloak` | The identity provider, with one realm, `codna`, made by [keycloak-setup.py](keycloak-setup.py) as CoDNA needs it. |

Two more run once on every `up` and exit: `migrate`, which applies the schema, and `idp-setup`,
which brings the realm to what the script says.

Everything written for this instance is in `.selfhost/`, which git ignores:

| File | What it holds |
|---|---|
| `selfhost.env` | Your answers, and every secret, made here and shown to nobody. |
| `codna.env` | CoDNA's settings, written from the above each time. |
| `codna.extra.env` | Settings of your own. Never rewritten. |
| `Caddyfile`, `compose.override.yaml` | What the address needs: the port on a laptop, the certificate on a server. |

## Checking it still works

[smoke.sh](smoke.sh) sets up a throwaway instance on its own port, asks whether it is ready, plays
an AI tool up to the point where a person signs in, tries the commands above, and removes it all.
Run it after changing anything here.

## What it is not

One machine, one of everything, with no failover. For more than that, the same binary runs on
[Kubernetes](../kubernetes/) or under [systemd](../systemd/) beside a Postgres, a Typesense and an
identity provider you already run: see [Deploying CoDNA](../README.md).
