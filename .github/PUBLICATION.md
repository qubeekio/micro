# Publication checklist for maintainers

This checklist is not a release authorization. No workflow changes repository or package visibility.

## Before opening

- Confirm redistribution rights for source, artwork, logos, dependencies and binaries. Review [third-party obligations](../THIRD_PARTY_NOTICES.md) for the actual release image. Retain the copyright, license and notices.
- Keep the original `v1.0.0` Git and image digests unchanged. Decide explicitly whether every old release, source snapshot and GHCR version may be exposed. A package visibility change affects older versions too. If the private image must stay private, use a separate package for public builds and review the release scripts first.
- Review commit, tag and image metadata, earlier workflow logs and artifacts, caches, PRs and issues. [GitHub exposes Actions logs when a repository becomes public](https://docs.github.com/en/repositories/managing-your-repositorys-settings-and-features/managing-repository-settings/setting-repository-visibility). A new root commit does not clear these records.
- Test from a clean checkout using the [quick start](../README.md#quick-start). Check a fresh volume, not a local database. Upload the [social preview](assets/social-preview.jpg) in repository settings.
- Keep default workflow permissions read-only, Actions PR approvals disabled and `MICRO_PUBLIC_RELEASES` unset. Confirm there is a second trusted reviewer before requiring a review. Restrict write access to maintainers.

## At an explicitly authorized switch

1. Do not push tags or accept changes until controls are verified. As soon as supported, import the [branch](rulesets/branch.json), [tag creation](rulesets/tag-creation.json) and [tag immutability](rulesets/tags.json) rules via Settings → Rules → Rulesets. Do not duplicate existing rules. Recheck enforcement after changing visibility. Verify `1.x` requires an approval, squash merges and GitHub Actions checks `test`, `image`, `secrets`. Only admins may create `v1.*` tags; nobody may move or delete them.
2. Require approval for all outside collaborators' workflow runs. Enable private vulnerability reporting, secret scanning and push protection where available. Confirm that the reporting link works for an external user. Update the private-phase wording in [Contributing](../CONTRIBUTING.md) and [Security](../SECURITY.md).
3. Verify anonymous checkout, CI for a test PR, and package permissions separately. Public source does not require public binary distribution.
4. Only after both the repository and the intended GHCR package are approved and public, set the Actions repository variable `MICRO_PUBLIC_RELEASES` to `true`. A mixed state must block publication. If the package is staying private, leave the variable unset and do not attempt a tag release.
5. Use a new semantic version on the protected `1.x` history. Verify the signed-off license set, fresh image digest, release notes and anonymous pull. Never replace the private release with another build under the same version.
