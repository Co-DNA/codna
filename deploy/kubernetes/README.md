# Kubernetes manifests

Plain manifests, applied with kustomize. Read [../README.md](../README.md#kubernetes) first;
the three constraints there (the Secret is yours to make, migrations run as a Job, local storage
pins you to one replica) are the things that go wrong.

These steps were run as written on a local cluster (kind, Kubernetes 1.32) with the in-cluster
Postgres and Typesense: a first install, the first person, a page written and found, an upgrade.
They have not been run against a managed Postgres or behind an ingress controller.

## Install

```bash
# 1. The namespace, then the Secret, made out of band. Applying the manifests never creates
#    or changes the Secret; secret.example.yaml lists the keys it can hold.
kubectl apply -f deploy/kubernetes/00-namespace.yaml
kubectl -n codna create secret generic codna-secrets \
  --from-literal=DATABASE_URL='postgres://USER:PASSWORD@HOST:5432/codna?sslmode=require' \
  --from-literal=TYPESENSE_API_KEY='the key your Typesense was started with' \
  --from-literal=CODNA_SESSION_SECRET="$(openssl rand -hex 32)" \
  --from-literal=CODNA_SECRETS_KEY="$(openssl rand -hex 32)"

# 2. Your settings, then everything else: CODNA_PUBLIC_URL, TYPESENSE_URL and
#    CODNA_OIDC_ISSUER in 10-config.yaml, the host in 40-ingress.yaml, the release in
#    kustomization.yaml.
kubectl apply -k deploy/kubernetes/

# 3. Wait for the migration, then for the server. The server restarts a few times until the
#    Job has finished; that is expected.
kubectl -n codna wait --for=condition=complete job/codna-migrate --timeout=10m
kubectl -n codna rollout status deploy/codna

# 4. The first person. -it, for the password prompt.
kubectl -n codna exec -it deploy/codna -- codna bootstrap you@example.com
```

The first person is a person like any other: they see what they create and what is shared with
them. Running the instance — people, groups, tokens — is management's, from the same `codna`
command (`kubectl -n codna exec -it deploy/codna -- codna people list`) or with a management token;
see [../README.md](../README.md#running-the-instance).

`CODNA_SECRETS_KEY` is optional: it seals what a connection keeps secret, and without it nobody can
make a connection. Keep it with the database's backups. Every key of the Secret reaches the server
as a setting, so any other secret setting in [the settings reference](../../docs/reference/settings.md)
is one more key; a setting that is not a secret is one more line in `10-config.yaml`.

### To try it: Postgres and Typesense in the cluster

Uncomment `50-dependencies.yaml` in `kustomization.yaml`, and in step 1 make the Secret with the
database's password as one more key:

```bash
PG_PASSWORD="$(openssl rand -hex 16)"
kubectl -n codna create secret generic codna-secrets \
  --from-literal=POSTGRES_PASSWORD="$PG_PASSWORD" \
  --from-literal=DATABASE_URL="postgres://codna:$PG_PASSWORD@postgres:5432/codna?sslmode=disable" \
  --from-literal=TYPESENSE_API_KEY="$(openssl rand -hex 32)" \
  --from-literal=CODNA_SESSION_SECRET="$(openssl rand -hex 32)" \
  --from-literal=CODNA_SECRETS_KEY="$(openssl rand -hex 32)"
```

`sslmode=disable` because that Postgres has no TLS. On a cluster with no ingress controller,
`kubectl -n codna port-forward svc/codna 8080:80` reaches the instance: enough to see
`http://localhost:8080/readyz` answer. The session cookie is for HTTPS only, so people sign in
through the ingress address.

## Upgrade

A finished Job cannot be changed in place, and the migration has to finish before the new server
starts. Set the new release in `kustomization.yaml`, then run the Job alone, and the rest after it:

```bash
kubectl -n codna delete job codna-migrate --ignore-not-found
kubectl apply -k deploy/kubernetes/ -l app.kubernetes.io/component=migrate
kubectl -n codna wait --for=condition=complete job/codna-migrate --timeout=10m
kubectl apply -k deploy/kubernetes/
```

Applying everything at once while the old Job is still there is refused for the Job and rolls the
server anyway, on a schema that was not migrated. [../README.md](../README.md#upgrading) says what
each release's migrations need.

## The files

| File | What it is |
|---|---|
| `00-namespace.yaml` | The `codna` namespace |
| `10-config.yaml` | ConfigMap of the settings that are not secrets |
| `secret.example.yaml` | The keys of the `codna-secrets` Secret, as an example; **not** in the kustomization |
| `20-migrate-job.yaml` | Runs `codna migrate up`; on an upgrade it runs first, by its label |
| `30-codna.yaml` | Deployment (one replica, `Recreate`), Service, PVC for ingested originals |
| `40-ingress.yaml` | Ingress; set the host and a TLS secret |
| `50-dependencies.yaml` | Single-node Postgres and Typesense **for evaluation only**; not in the kustomization |

The image is `ghcr.io/co-dna/codna`, tagged by release; `kustomization.yaml` names the release to
run. For an image you built yourself (`make image`), add `newName:` with its repository beside the
tag. Set `CODNA_OIDC_ISSUER` in `10-config.yaml` or MCP clients cannot authenticate; the web UI
works without it.
