# Coding agents working on Micro

Use this guide when changing Micro itself. To connect an assistant to a running site, see [Connect an agent](README.md#connect-an-agent) or [Как подключить агента](README.ru.md#как-подключить-агента).

## Where to start

| If you're changing… | Start here |
| --- | --- |
| Startup or `micro init` | `cmd/micro` |
| Schema commands or the management client | `cli` |
| The Go API used by other applications | `core` |
| Collection schemas and validation | `internal/core` and `examples/collections` |
| Revisions, publishing or database queries | `internal/store` |
| HTTP endpoints, MCP tools or permissions | `internal/api` and `internal/mcp` |

Keep the Go API and stored data compatible with `1.x`. Check callers before changing exported types or extension hooks. Keep implementation details in `internal`.

## What to test

Use a temporary database and sample content. Never run tests against a live site. Keep credentials, customer data and site-specific schemas out of commits and release images.

- **Publishing:** Publish an article, then edit it. Anonymous readers should still see the published text. Neither public responses nor signed previews may include private fields.
- **Permissions:** Try the same operation through REST and MCP. An editor can save a draft but cannot publish it. An admin can publish it.
- **Revisions:** Have two editors load the same draft. After the first saves, the second save must fail rather than overwrite the newer edit.
- **Translations:** Check missing translations, changes to the source after translation, and what readers see before and after publication.
- **Storage and schemas:** Test both a fresh database and one containing existing records.

## Before submitting

Check the working tree before editing and preserve unrelated changes. Add a regression test for each fix.

- For Go changes, run `make fmt`, `make check` and `make build` from the repository root.
- For image changes, also run `make docker`. Keep site schemas mounted read-only at `/config` and data on a separate volume at `/data`. Use versioned image tags, never `latest`.
- For documentation changes, verify examples against the CLI and its defaults. Keep the [English](README.md) and [Russian](README.ru.md) guides in sync.

Review the diff and report any failed or skipped checks. See [Contributing](CONTRIBUTING.md) for setup and pull request conventions. Only commit, push, tag, publish images, change visibility or deploy when explicitly asked.
