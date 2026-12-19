# Changelog

## v1.1.0 (2026-12-19)

- Read published or trusted snapshots, batch IDs across collections, scan by ID and inspect revision history in Go.
- Define single and multiple document references in YAML and query visible links in either direction.
- Validate changes inside the write transaction and optionally deliver changes through durable subscriptions.
- Rebuild a search projection with the [standalone Go example](examples/embedded/main.go).

Existing sites need no configuration changes. Back up the database and upgrade all writers before opting into relations or the persistent outbox. See the [upgrade notes](README.md#durable-events-opt-in).

## v1.0.0 (2026-12-18)

- Create a project with `micro init` and define collections in YAML.
- Draft, translate and review content through MCP or REST. Share a temporary preview before publishing.
- Serve published content through the public API without exposing drafts or private fields.
- Run Micro with Docker, install a Linux binary or embed the Go core. Choose SQLite, PostgreSQL, MySQL or MariaDB.

[English guide](README.md) · [Руководство на русском](README.ru.md)
