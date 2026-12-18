# Contributing to Micro

Submit only work you have the right to contribute under the Apache License, Version 2.0 (Apache-2.0). Identify third-party material and preserve its license notices.

Follow the [Code of Conduct](CODE_OF_CONDUCT.md). Report suspected vulnerabilities privately as described in the [security policy](SECURITY.md), never in an issue or pull request. Use synthetic examples without credentials, customer data or private manifests.

## Submit a change

1. Branch from `1.x` and keep the change focused on one problem.
2. Add tests for the changed behavior. For fixes, include a case that fails before the fix. Update affected examples and document any migration steps.
3. Run the checks below. Open a pull request against `1.x` with the reason for the change, how to verify it and any compatibility risks.
4. Use Conventional Commits for commit subjects and the pull request title. After review and successful checks, **squash merge** so the title becomes the single commit subject on `1.x`.

Examples:

```text
fix(store): reject stale translation revisions
feat(cli): export translation drafts
docs(readme): explain manifest mounts
```

Keep the `1.x` API and stored data backward compatible. Discuss breaking changes with maintainers before implementation.

## Local checks

For native builds install Go 1.26+ (the preferred toolchain is in `go.mod`), Make, a C compiler, pkg-config and libvips development headers. For container builds use Docker with Compose v2.

```sh
git clone https://github.com/qubeekio/micro.git
cd micro
make build VERSION=dev
./micro validate
make docker VERSION=dev
```

To test the [installation instructions](README.md#docker-compose), replace the release image with `micro:local` and start in a fresh directory outside the clone. The root Compose file is for development: it builds from source and mounts `examples/collections` instead of initializing a new project.

Run checks from the repository root:

| Command | Purpose |
| --- | --- |
| `make fmt` | Format Go source. Review the resulting diff. |
| `make check` | Check formatting, run vet and test with and without the race detector. |
| `make build` | Build the `./micro` executable. |
| `make docker` | Build the local container image when testing packaging changes. |

Use temporary storage and local test servers. Never test against live data or a real management endpoint. For storage changes, test both fresh databases and upgrades with synthetic records. For documentation changes, verify examples against the actual commands and defaults.

## Releases

Maintainers release from `1.x` using semantic version tags. Git tag `vX.Y.Z` maps to `ghcr.io/qubeekio/micro:X.Y.Z`. The pipeline builds a single Linux amd64/arm64 image index and attaches Debian 13 binaries for both architectures with SHA256SUMS. Test packaging without pushing via `bash .github/native.sh v1.0.0 /tmp/micro-dist` (use a fresh directory, a multi-platform Buildx builder and `sha256sum`). The image tag omits the leading `v`. Never publish `latest` or overwrite an existing version. Merging a pull request does not authorize a release.
