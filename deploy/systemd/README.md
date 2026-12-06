# systemd

For a VM or bare metal, with no containers. The full walkthrough is in
[../README.md](../README.md#vm--bare-metal); in short:

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin codna
sudo install -m 0755 codna /usr/local/bin/codna
sudo mkdir -p /etc/codna /var/lib/codna
sudo install -m 0640 -o root -g codna codna.env.example /etc/codna/codna.env
sudo "${EDITOR:-vi}" /etc/codna/codna.env          # DATABASE_URL, secrets, CODNA_OIDC_ISSUER
sudo install -m 0644 codna.service /etc/systemd/system/
sudo systemctl daemon-reload && sudo systemctl enable --now codna

# the first person, with the service's own environment
sudo -u codna bash -c 'set -a; . /etc/codna/codna.env; codna bootstrap you@example.com'
```

The first person is a person like any other: they see what they create and what is shared with
them. Run the instance — people, groups, tokens — the same way, as management
(`codna people list`, `codna groups add ops dana@example.com`, `codna tokens create console`); see
[../README.md](../README.md#running-the-instance).

| File | What it is |
|---|---|
| `codna.service` | The unit. Runs `codna migrate up` in `ExecStartPre`, so a deploy is: replace the binary, restart |
| `codna.env.example` | What a VM sets, with `CHANGEME` where a secret belongs; the rest are in [settings](../../docs/reference/settings.md). Keep the real file mode 0640, root:codna |

The unit is sandboxed (`ProtectSystem=strict`, no capabilities, a syscall filter). Bind to
`127.0.0.1` and put nginx or Caddy in front for TLS.
