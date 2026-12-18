# Deployment examples — Micro 1.0.0

Choose Kubernetes or systemd. Both use a single SQLite writer. Keep management
(8081) and MCP (8082) on loopback; use an authenticated tunnel for remote access.
Set `APP_MANAGE_ENABLED` or `APP_MCP_ENABLED` to `false` if unused.

## Kubernetes

In [kustomization.yaml](kubernetes/kustomization.yaml), set `newName` and `newTag`
to your own private build. Supply two Secrets outside Git in the same namespace:
`micro-registry` for image pulls and `micro-tokens` with distinct random
`APP_TOKEN` and `APP_EDITOR_TOKEN` values (at least 32 bytes each).

Render the directory, **not** the raw Deployment. Kustomize builds a read-only
ConfigMap for `/config`. Use a default StorageClass with SQLite-compatible file
locking for `/data`. Keep one replica and `Recreate`; upgrades interrupt service.
The ClusterIP serves only `:8080`. The pod overrides the container's `:8081` and
`:8082` bindings so other pods cannot connect directly to those ports.

Local checks from the repository root (no cluster required):

```sh
APP_SCHEMA_DIR=examples/deploy/kubernetes/collections ./micro validate
kubectl kustomize examples/deploy/kubernetes
```

## Debian 13 with systemd

Install the native Linux binary at `/usr/local/bin/micro` with the libvips
runtime (`libvips42t64`). Create a `micro` system user and group without login.
Run `micro init` in an empty private directory outside Git. Copy its
`collections/articles.yaml` to `/etc/micro/collections/articles.yaml` (readable
by `micro`) and `.micro.env` to `/etc/micro/.micro.env` (root-owned, mode 0600,
tokens only). Leave the generated `data/` unused: systemd creates `/var/lib/micro`.
Check [the unit](systemd/micro.service) with
`systemd-analyze verify examples/deploy/systemd/micro.service` before installing it
under `/etc/systemd/system/`.

## nginx on the systemd host

Replace the hostname and certificate paths in [micro.conf](nginx/micro.conf),
include it in the `http` context and run `nginx -t` before reloading. Only article
reads reach port 8080. Check HTTPS on your host: `GET /api/v1/articles` should
return 200; `/manage`, `/mcp` and `/api/v1/preview/content` should return 404.
