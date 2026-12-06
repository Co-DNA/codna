# Helm chart

The same deployment as [../../kubernetes/](../../kubernetes/README.md), driven by values. Postgres
and Typesense are not in the chart: point it at ones you run.

```bash
helm install codna deploy/helm/codna \
  --namespace codna --create-namespace \
  --set config.publicURL=https://kb.example.com \
  --set config.oidc.issuer=https://login.example.com \
  --set config.typesenseURL=http://typesense:8108 \
  --set ingress.enabled=true --set ingress.host=kb.example.com \
  --set-string secrets.databaseURL='postgres://...' \
  --set-string secrets.typesenseAPIKey='the key your Typesense was started with' \
  --set-string secrets.sessionSecret="$(openssl rand -hex 32)" \
  --set-string secrets.extra.CODNA_SECRETS_KEY="$(openssl rand -hex 32)"
```

The install notes print the exact `kubectl exec … codna bootstrap` command for the first person;
the Deployment is named `<release>-codna`. That person sees what they create and what is shared
with them, like anyone else. Running the instance — people, groups, tokens — is management's, from
the same `codna` command in the pod or with a management token; see
[../../README.md](../../README.md#running-the-instance).

Migrations run as a pre-install and pre-upgrade hook Job, so the schema is in place before the
first pod starts and `helm upgrade` applies it before new pods do. The hook brings its own copy of
the two settings it needs and Helm removes both when it has finished.

`values.yaml` documents every key. Two take any setting in
[the settings reference](../../../docs/reference/settings.md) the chart does not name:
`config.extra` for one that is not a secret, `secrets.extra` for one that is.
`CODNA_SECRETS_KEY` above is such a one: it seals what a connection keeps secret, and without it
nobody can make a connection. Keep it with the database's backups.

## A Secret you manage

Prefer `secrets.existingSecret` (a Secret you keep with External Secrets, Sealed Secrets or SOPS)
over secrets on the command line. It must hold the keys `DATABASE_URL`, `TYPESENSE_API_KEY` and
`CODNA_SESSION_SECRET`, and it must exist before the install, because the migration runs first and
reads it. Every other key in it reaches the server as a setting. The chart does not see it change:
restart the Deployment after changing it.

## To try it: Postgres and Typesense in the cluster

The single-node Postgres and Typesense from the plain manifests serve the chart too. They live in
the `codna` namespace and read a Secret named `codna-secrets`:

```bash
kubectl apply -f deploy/kubernetes/00-namespace.yaml
PG_PASSWORD="$(openssl rand -hex 16)"
kubectl -n codna create secret generic codna-secrets \
  --from-literal=POSTGRES_PASSWORD="$PG_PASSWORD" \
  --from-literal=DATABASE_URL="postgres://codna:$PG_PASSWORD@postgres:5432/codna?sslmode=disable" \
  --from-literal=TYPESENSE_API_KEY="$(openssl rand -hex 32)" \
  --from-literal=CODNA_SESSION_SECRET="$(openssl rand -hex 32)" \
  --from-literal=CODNA_SECRETS_KEY="$(openssl rand -hex 32)"
kubectl apply -f deploy/kubernetes/50-dependencies.yaml

helm install codna deploy/helm/codna --namespace codna \
  --set config.publicURL=https://kb.example.com \
  --set secrets.existingSecret=codna-secrets
```

This is how the chart was tried: on a local cluster (kind, Kubernetes 1.32) with Helm 4.3, a first
install with a Secret made beforehand and one with the chart's own, the first person, an upgrade
and an uninstall. It has not been run with Helm 3, a managed Postgres or an ingress controller.

## Storage

`persistence.accessMode` defaults to `ReadWriteOnce`, which limits the release to one replica.
Switch to a `ReadWriteMany` storage class to scale out. `helm uninstall` removes the volume, and
with it the files people uploaded; the pages themselves are in Postgres.

For an image you built yourself, set `image.repository` and `image.tag`.
