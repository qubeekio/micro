**English** · [Русский](README.ru.md)

![Micro · The CMS for AI agents](.github/assets/micro.jpg)

[![v1.3.0](.github/assets/release.svg?v1.3.0)](https://github.com/qubeekio/micro/releases/tag/v1.3.0) [![22 MCP tools](.github/assets/mcp.svg)](#connect-an-agent) [![Go 1.26+](.github/assets/go.svg)](#embed-the-core) [![Docker](.github/assets/docker.svg)](#docker-without-compose)

[![SQLite](.github/assets/sqlite.svg)](#databases) [![PostgreSQL](.github/assets/postgresql.svg)](#databases) [![MySQL](.github/assets/mysql.svg)](#databases) [![MariaDB](.github/assets/mariadb.svg)](#databases)

**Micro stores the content for your website.** Ask your AI assistant to draft an article, review it, then publish it when you're ready. While you work on the next edit, readers still see the last version you approved.

Your site handles the layout. Micro sends it JSON. You define the fields for each type of content in YAML. An assistant can edit those fields through MCP (Model Context Protocol), or your app can use REST. Micro itself needs no AI provider or API key.

[Quick start](#quick-start) · [Connect an agent](#connect-an-agent) · [Preview links](#preview-links) · [Linux CLI](#native-cli) · [Translations](#translations) · [Go library](#embed-the-core) · [Deployment](examples/deploy/README.md)

## Quick start

You'll publish one article locally. You need Docker with Compose, a Unix shell and curl. No website or AI client is needed for this example.

## Docker Compose

These steps create a new site. If you cloned the repository, see [Run from source](#run-from-source) instead.

Run these commands in the same terminal. `init` creates a project once. After that, use `docker compose up -d --wait` to start it again.

```sh
mkdir -m 700 my-site && cd my-site
docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/work" -w /work ghcr.io/qubeekio/micro:1.3.0 init
export MICRO_IMAGE=ghcr.io/qubeekio/micro:1.3.0
docker compose up -d --wait
curl -fsS http://127.0.0.1:8080/api/v1/articles
```

`{"items":[],"total":0}` means the API is ready. Nothing has been published yet. The [articles collection](examples/collections/articles.yaml) in `collections/articles.yaml` defines what an article can contain. Restart Micro after editing it. Compose keeps SQLite and media in a named volume, so `docker compose down` stops the service without erasing your work.

Keep `.micro.env` out of Git and chats. It contains two keys: the editor can save drafts, and the admin can publish them.

### Save a draft

```sh
APP_EDITOR_TOKEN=$(awk -F= '$1=="APP_EDITOR_TOKEN" {print $2}' .micro.env)
curl -fsS http://127.0.0.1:8081/manage/articles \
  -H "Authorization: Bearer $APP_EDITOR_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"title":"Hello","slug":"hello","notes":"Private"}'
```

Look for `id: 1`, `revision: 1` and `published: false` in the response. Open [the public article list](http://127.0.0.1:8080/api/v1/articles). It's still empty.

### Publish the article

Review the draft first. In `/1/publish`, `1` is the article ID. In `If-Match: 1`, it's the revision you reviewed. If someone edited the draft since then, Micro rejects the request. Read the new draft before trying again.

```sh
APP_TOKEN=$(awk -F= '$1=="APP_TOKEN" {print $2}' .micro.env)
curl -fsS -X POST http://127.0.0.1:8081/manage/articles/1/publish \
  -H "Authorization: Bearer $APP_TOKEN" -H 'If-Match: 1'
unset APP_TOKEN
curl -fsS http://127.0.0.1:8080/api/v1/articles
```

The last command shows exactly what your site receives. Publishing created revision 2. The private `notes` field stays out of the response.

```json
{"items":[{"id":1,"revision":2,"published":true,"data":{"slug":"hello","title":"Hello"}}],"total":1}
```

## Connect an agent

`tools/list` shows only tools available to your token and server configuration. For images, pass the `media_upload` ID to `media_render` (JPEG or WebP output). Use the rendered ID for `media_preview` and, as an admin, `media_publish`.

`media_upload` accepts a JPEG or PNG up to 10 MiB as either `base64` or a public HTTPS `url` (no redirects, non-public IP ranges blocked, validated literal IP dialed directly). To keep binary data out of agent context:

- Use the CLI against `APP_MANAGE_ADDR` (`APP_EDITOR_TOKEN` or `APP_TOKEN`; `publish` requires `APP_TOKEN`):

  ```sh
  micro media upload /path/to/cover.png
  micro media upload --url https://cdn.example.com/cover.png
  micro media render --id <original-id> --format webp --resize 512
  micro media publish --id <version-id>
  ```

- Or wrap the HTTP MCP endpoint with [examples/mcp-media-proxy/proxy.mjs](examples/mcp-media-proxy/proxy.mjs), which adds `file_path` to `media_upload` and encodes regular local JPEG/PNG files to `base64` outside the model context (`MICRO_MCP_URL`, `MICRO_MCP_AUTHORIZATION`).

In an MCP client running on the same machine, add an HTTP server at `http://127.0.0.1:8082/mcp`. Store only the value of `APP_EDITOR_TOKEN` from `.micro.env` in the client's secret store. Use it in the header `Authorization: Bearer <editor-token>`.

Try this with the article you just published:

> Find the article with slug `hello`. Change its title to “Hello from the team” and keep the URL. Save a draft and show me the ID and revision.

The agent can inspect the fields with `collection_describe`, find the article with `content_list`, read it with `content_get` and save changes with `content_patch`. Check the draft below. Your public list should still say “Hello”.

```sh
curl -fsS -H "Authorization: Bearer $APP_EDITOR_TOKEN" http://127.0.0.1:8081/manage/articles/1
```

## Preview links

To preview a draft without publishing it, set both variables in the quick-start shell. Compose passes them to Micro. Use a separate random key of at least 32 bytes and the full URL of your site's preview page (HTTPS, or HTTP on loopback only).

```sh
export APP_PREVIEW_SECRET="$(openssl rand -hex 32)"
export APP_PREVIEW_URL=https://site/preview/
docker compose up -d --wait
```

Send a POST with no body. Replace `1` in `If-Match` with the current draft revision and use your own preview URL above:

```sh
curl -fsS -X POST http://127.0.0.1:8081/manage/articles/1/preview \
  -H "Authorization: Bearer $APP_EDITOR_TOKEN" \
  -H 'If-Match: 1'
```

Or call `content_preview(collection, id, revision, locale?)` over MCP. Both return `url`, `token` and `expires_at`. Anyone with the link (`https://site/preview/#preview=TOKEN`) can read that revision for 30 minutes. Later edits do not change the preview. Deleting the record, rotating the signing key or changing which fields the schema exposes for that revision invalidates the link sooner.

Serve the [example client](examples/preview/index.html) at `/preview/` on your site, keeping the trailing slash in `APP_PREVIEW_URL`, or implement these steps in your own page:

1. Read `preview` from the URL fragment and immediately remove the fragment from the address bar.
2. Send `GET /api/v1/preview/content` with `Authorization: Bearer TOKEN` to Micro's public listener through a same-origin proxy or your backend. Direct cross-origin browser requests require CORS.
3. Render `data` with your site's template. Micro returns `collection`, `id`, `revision`, optional `locale` and `data` without private fields. Apply the API's `Cache-Control: no-store` and `X-Robots-Tag: noindex` headers to the preview page too.

## Addresses and roles

| Listener | Default URL | Access |
| --- | --- | --- |
| Public | `http://127.0.0.1:8080/api/v1/articles` | Anonymous reads of published content |
| Management REST | `http://127.0.0.1:8081/manage` | Editor or admin bearer token |
| MCP | `http://127.0.0.1:8082/mcp` | Same roles as management REST |

Editors (`APP_EDITOR_TOKEN`) can inspect schemas and history, create and edit drafts, restore revisions, translate content and prepare media. Admins (`APP_TOKEN`) can also publish and unpublish content, delete records and publish media.

Keep both private listeners off the public internet. If either is enabled, set `APP_TOKEN`. The editor token is optional. Tokens must be distinct and at least 32 bytes each. Set `APP_PUBLIC_ADDR`, `APP_MANAGE_ADDR` or `APP_MCP_ADDR` to change a bind address. Set the corresponding `APP_*_ENABLED` variable to `false` to disable a listener. Leave at least one enabled.

Native listeners bind to loopback by default. In Docker they listen on the container network; only attach trusted containers to that network. The generated Compose file publishes all ports on host loopback. `PUBLIC_PORT=8002 docker compose up -d` changes the public host port. Use TLS or an encrypted tunnel for remote access.

| Run only | Environment settings |
| --- | --- |
| Public API | `APP_MANAGE_ENABLED=false APP_MCP_ENABLED=false` |
| MCP | `APP_PUBLIC_ENABLED=false APP_MANAGE_ENABLED=false` |
| Management REST | `APP_PUBLIC_ENABLED=false APP_MCP_ENABLED=false` |

For example, `APP_PUBLIC_ENABLED=false APP_MANAGE_ENABLED=false docker compose up -d` runs just MCP. Remove unused port mappings in long-lived deployments.

## Run from source

In the repository root, copy [`.env.example`](.env.example) to `.env`. Run `openssl rand -hex 32` twice. Paste one result into `APP_TOKEN` and the other into `APP_EDITOR_TOKEN` in `.env`. Keep this file private.

```sh
docker compose up -d --build --wait
curl -fsS http://127.0.0.1:8080/api/v1/articles
```

This setup uses `examples/collections`. Skip `micro init` and use `.env` instead of `.micro.env` in the examples above.

## Docker without Compose

In the [initialized directory](#docker-compose), run this instead of `docker compose up`. It uses a separate volume for the database and media.

```sh
docker run --rm --env-file .micro.env \
  -p 127.0.0.1:8080:8080 -p 127.0.0.1:8081:8081 -p 127.0.0.1:8082:8082 \
  -v micro-data:/data -v "$PWD/collections:/config:ro" \
  ghcr.io/qubeekio/micro:1.3.0
```

Use a dedicated volume per site. If you bind a host directory to `/data`, make it writable by UID 1000.

## Databases

SQLite is the default (`/data/micro.db` in Docker). For a server database, provision a dedicated database and a user with schema migration and read/write permissions. Set `APP_DB_DRIVER` and inject `APP_DB_DSN` as a secret. Changing drivers does not transfer existing data.

| `APP_DB_DRIVER` | Tested with | Example `APP_DB_DSN` |
| --- | --- | --- |
| `sqlite` | Embedded SQLite | `/data/micro.db` |
| `postgres` | PostgreSQL 17 | `postgres://user:password@db:5432/micro?sslmode=verify-full` |
| `mysql` | MySQL 8.4 | `user:password@tcp(db:3306)/micro?charset=utf8mb4&tls=true` |
| `mariadb` | MariaDB 10.11 | `user:password@tcp(db:3306)/micro?charset=utf8mb4&tls=true` |

The network examples assume a trusted server certificate for `db`. MySQL and MariaDB share a driver. Micro creates InnoDB tables and enables `parseTime` automatically.

## Native CLI

For Debian 13, download the `linux-amd64` or `linux-arm64` archive and `SHA256SUMS` from the same [release](https://github.com/qubeekio/micro/releases). Use a new download directory. The binary needs libvips, not a Go compiler.

```sh
sudo apt-get install libvips42t64 ca-certificates
sha256sum --check --ignore-missing SHA256SUMS
tar -xzf "micro-v1.3.0-linux-$(dpkg --print-architecture).tar.gz"
sudo install -m 0755 micro /usr/local/bin/micro
mkdir -m 700 my-site && cd my-site
micro init
micro validate
micro serve
```

Run `micro serve` as the project owner. It reads tokens from `.micro.env` and uses `collections/` and `data/`. Explicit token environment variables take precedence. Setting `APP_SCHEMA_DIR` disables local project discovery; supply credentials through your service manager instead.

```sh
micro schema fields
micro schema new pages --field title:string:required
micro schema admin articles --dir collections --format ts
```

`validate` checks manifests without opening storage. `schema new` prints YAML to stdout. `schema admin` generates a private TypeScript or JSON blueprint for building an admin UI.

For existing deployments, `APP_SCHEMA_DIR` still defaults to `examples/collections` outside initialized projects. Use `micro healthcheck` to probe all enabled listeners.

### Changing a schema

Stop old instances before deploying new manifests. An already running writer with an outdated field definition will get a conflict, but restarting it with old manifests can reactivate that schema. Back up your data before removing fields.

Store large identifiers as strings. JSON writes and filters reject numbers outside ±9,007,199,254,740,991 or whose decimal value changes after a float64 round trip.

## Translations

To enable translations, add `i18n.yaml` to your manifest directory:

```yaml
i18n: {default: en, locales: [en, fr], fallback: false}
```

Set `localized: true` on each top-level field that needs a translation, such as `title`. Validate the manifests and restart the server. Create the English source records first. Use `?locale=fr` for French reads.

The CLI connects to `APP_MANAGE_ADDR` and prefers `APP_EDITOR_TOKEN` over `APP_TOKEN`. In a shell with those settings, run:

```sh
micro i18n status --collection articles --locale fr
micro i18n export --collection articles --locale fr > fr.json
# Edit only items[].data. Keep source fields and revisions intact.
micro i18n import --collection articles --locale fr < fr.json
```

Use `missing` or `outdated` in place of `status` to narrow the report. Import skips empty data and saves drafts only. An admin must publish them. Keep exports private.

Import accepts only a configured non-default locale. It checks both the translation and source revisions at write time. If either changed, export again. In REST, pass `If-Match` for the translation and `If-Source-Match` for its original on PATCH. The corresponding MCP argument is `source_revision`; embedded callers can use `core.WithSourceRevision(ctx, rev)`. A partial edit keeps the old baseline unless the same patch addresses all changed localized fields.

For a missing translation, `revision` is zero if it never existed or the last deletion revision otherwise. On creation, the CLI sends it as `If-Translation-Match` and the original revision as `If-Match`. Upgrade both CLI and server for stale-import protection. An absent optional source field and `null` are equivalent when comparing changes.

With `fallback: true`, a public filter on a localized unique field such as `slug` prefers an exact language match over a fallback. Unfiltered lists still include both records.

## Embed the core

In your Go module, install the released core with `go get github.com/qubeekio/micro/core@v1.3.0`. Build with cgo, a C compiler, pkg-config and libvips development headers. No Micro server is required.

Import `github.com/qubeekio/micro/core`. Use `core.Load()` for environment settings and `core.Open(cfg, core.Extension{})` for storage without HTTP listeners. Check errors and defer `runtime.Close()` after a successful open.

Give public handlers `runtime.Reader()` for published snapshots. Reserve `runtime.Write` for trusted code: authenticate the actor and supply the record ID and current revision for updates. Use `core.WithLocale(ctx, "fr")` to select a locale. For a custom server with listeners, use `core.Run` instead of `core.Open`.

### Embedded reads

Pass `runtime.Public()` to public handlers. Keep `runtime.Trusted()` and `runtime.Schema()` behind your own authorization: the first reads working copies and private audit data, the second returns a detached copy of the complete schema. `runtime.Reader()` remains supported.

```go
page, err := runtime.Trusted().History(ctx, "posts", id, core.HistoryOptions{Limit: 10})
if err != nil { return err }
if len(page.Items) == 0 { return core.ErrNotFound }
revision := page.Items[0].Record.Revision
record, err := runtime.Trusted().Revision(ctx, "posts", id, revision)
```

History includes deletions. Pass nonzero `page.Next` as `Before` for the next page (default 20, maximum 100). A translation uses its historical source baseline, without fallback. Run `go test ./core -run TestReadCapabilities` for a complete example on temporary storage.

Both readers support `GetMany(ctx, "posts", ids)` and `Resolve(ctx, refs)` (up to 4096 inputs, grouped by collection in chunks of 500). Missing or invisible IDs are omitted. `Lookup(ctx, "posts", "slug", "intro")` checks a unique string against the selected snapshot; public lookups reject private and conditional fields. For exports, use `Scan(ctx, "posts", core.ScanOptions{AfterID: cursor, Limit: 200})` in ascending ID order. Set `cursor = page.Next` until zero (default 100, maximum 500). Separate queries can see different commits. Run `go test ./core -run TestBatchReads`.

For a single snapshot across collections, use `runtime.Public().View(ctx, func(v *core.PublicView) error { /* read through v */ return nil })` or the trusted equivalent. Use only the supplied reader in the callback; do not retain it, nest views or call external services. SQLite uses one connection per runtime. Set a deadline and keep the callback short. See `go test ./core -run TestReadView` for a concurrent example.

### Embedded modules

Use `core.WithModule` in a custom binary to add collections without opening a second database or starting separate listeners. For example:

```go
module := core.Module{Collections: map[string]string{
    "annotations": "name: annotations\nfields:\n  note: {type: string, required: true}\n",
}}
return core.RunWith(cfg, core.WithModule(module))
```

`core.OpenWith` loads the same collections and policies without calling `Mount`. Each module validates its own relations and does not inherit site locales. Names must be unique across the host and modules. Generic REST and MCP tools cannot access module collections. This is not a sandbox: compiled modules have trusted access to the shared runtime. Keep the same set of modules on all writers and back up the database before changing it.

`Mount` borrows the runtime until shutdown. Register public handlers with `routes.Public`. `routes.Management` and `routes.MCP` apply the host's authentication; check `routes.IsAdmin` for privileged operations. When previews are enabled, authorize the caller before invoking `routes.IssuePreview` and mount `routes.ReadPreview` on a distinct GET route. See [module tests](internal/app/module_test.go).

### Transaction policies

Use `core.OpenWith(cfg, core.WithExtension(ext), core.WithPolicy(check))` for an embedded runtime or `core.RunWith` for the built-in transports. Install the same policy on every writer. `BeforeWrite` still runs before the transaction. The policy runs once per requested mutation, after validation and before commit. Its `Before` and `After` contain trusted working and published snapshots for the exact locale, without fallback. Missing snapshots are nil. Changing these copies has no effect.

```go
func check(ctx context.Context, v *core.WriteView, c core.Change) error {
    if c.Action == "publish" && c.Collection == "posts" && c.After.Live.Data["approved"] != true {
        return core.ErrForbidden
    }
    return nil
}
```

An error rolls back the entire write, including derived translation deletions. Use `v` for reads only during the callback; don't call the runtime or external services. Reads of unrelated documents do not lock them against concurrent updates. Run `go test ./core ./internal/api -run Policy`.

### Document references

```yaml
name: posts
fields:
  author: {type: relation, collection: authors, required: true}
  related: {type: relation, collection: posts, multiple: true, max: 10}
```

Declare `authors` in another manifest. Store logical IDs, e.g. `{"author":1,"related":[3,7]}`. Ordered lists accept up to 100 distinct IDs. Top-level references support `localized`, `private` and `publicWhen`; query them separately, not through search, filters or sorting. `field.Relation()` returns the target name and multiplicity without changing the 1.x Field layout. Drafts may link to drafts. Publishing requires visible targets for required public links. Remove references from both working and published versions before deleting a target. Restore rechecks references. For imports, map source IDs to local IDs before writing links. The index is derived from active revisions; `runtime.RebuildRelations(ctx)` rebuilds it under write locks. Upgrade all writers before enabling relations. Run `go test ./core -run TestRelationIntegrity`.

Read one hop at a time: `edges, err := v.Outgoing(ctx, refs, core.RelationQuery{Fields: []string{"related"}})` or `v.Incoming(ctx, refs, core.RelationQuery{FromCollection: "posts"})`. Resolve the resulting `edge.Target` or `edge.Source` references with `v.Resolve` in the same view. Up to 500 input references; page with `Offset` and `Limit` (default 100, maximum 500). Order: source collection, ID, field, visible position. Public reads, including previews, omit unavailable single targets and compact lists. Use a visited set and a budget for cycles. See `go test ./core -run TestRelationVisibility`.

### Durable events (opt in)

Upgrade and stop all old writers **before enabling** this feature. Back up the DB. `core.OpenWith(cfg, core.WithOutbox(core.OutboxConfig{}))` (or `RunWith`) enables it persistently. Do not downgrade or mix writer versions. Updated binaries refuse to reopen an enabled DB without the option. The migration also pins existing collection manifests against replacement by 1.0 writers (a SQLite trigger or a foreign key on server databases). No background service starts automatically.

```go
sub, err := runtime.Subscribe(ctx, "search")
if err != nil { return err }
return sub.Consume(ctx, apply) // apply(context.Context, core.Event) error
```

Register each stable name **before** the initial scan: a new queue receives future commits, not past history. Registrations and commits share a short database lock. Each change writes one delivery per registered name, in the same transaction. Event IDs are ordered within this database; events contain trusted metadata, not content. Consumers are independent. Delivery is at least once: deduplicate by ID and honor the handler deadline (default lease one minute). A successful handler removes that delivery. A failed head stays queued; `Consume` returns the error, so restart it with backoff. `Retry` clears the delay (default one second), not an active lease. Use `Pending` to monitor backlog and `ProcessNext` for one attempt. Don't create per-request names: abandoned queues keep accumulating events. Run `go test ./core -run Outbox`.

### Rebuild a search projection

Run `go run ./examples/embedded` from this checkout for a standalone HTTP search handler with in-memory SQLite and no external services. [The example](examples/embedded/main.go) subscribes before scanning, builds an empty replacement index, takes `sub.Checkpoint(ctx)`, and processes the queue until `sub.CaughtUp(ctx, through)` confirms delivery through that generation. During a rebuild, stop other consumers of that name. Switch only after success, then continue `Consume` on the replacement. Restart from an empty index if the build fails.

Re-read public data for every requested locale, not just the changed translation. Use the event ID as an ordered version for upserts **and deletions**, not `Record.Revision`. Real adapters need atomic version checks or equivalent serialization. The demo indexes only public scalar text, resolves IDs again before responding and rebuilds on every schema reload. On visibility changes, withdraw old results before switching schemas. `go test ./examples/embedded` exercises replay, translation fallback, unpublish, restore and field visibility.

## Contributing and security

[Contributing](CONTRIBUTING.md) · [Code of Conduct](CODE_OF_CONDUCT.md) · [Changelog](CHANGELOG.md) · [Releases](https://github.com/qubeekio/micro/releases)

Report vulnerabilities [privately](SECURITY.md), not in a public issue.

## License

This checkout is licensed under the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) and [third-party notices](THIRD_PARTY_NOTICES.md).

Built by [Qubeek.io](https://qubeek.io) · Copyright 2026 Qubeek.io.
