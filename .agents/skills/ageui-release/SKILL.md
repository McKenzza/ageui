---
name: ageui-release
description: Prepare or publish a versioned release of AgeUI in McKenzza/ageui. Use for AgeUI release requests that update the in-app changelog, build binaries, or publish with GitHub CLI.
---

# Release AgeUI

[Code map · operations](../../../docs/development/code-map.md#operations)

Work in the AgeUI repository. Check the version requested by the user, the Git status, the push destination, and the published releases and tags. If a release or tag already exists, inspect its commit before proceeding. Preserve user changes and never overwrite an existing release or move a tag.

Add a release section at the top of `frontend/static/changelog.html` with the version, release date, and user-facing changes. Keep earlier entries. Use Git history since the preceding published release. For the first release, summarize the capabilities users receive. Mention any deployment changes that affect an upgrade.

Run `make release-check` (see `scripts/README.md`) and verify the changelog route is present in the frontend. Commit the changelog and publish the commit to the confirmed branch when publication is authorized. Build from the commit used for the tag with `make VERSION=vX.Y.Z`. Verify that both versioned binaries report the requested version with `--version`. State the target OS and architecture of the binaries in the release notes.

When the user asks to publish, use `gh release create <version> <backend-binary> <frontend-binary> --repo McKenzza/ageui --target <full-commit-sha> --title "AgeUI <version>" --notes-file <path>`. Use the same user-facing summary as the app and add any relevant installation details. Apply draft or prerelease flags only when the requested release calls for them. If a previous tag no longer exists, omit it from the command. If the tag exists at the intended commit, use `--verify-tag`. If GitHub CLI authentication fails, report it and preserve the release notes and binaries for retry.

Verify the published tag, release URL, and both uploaded assets with `gh release view`. Report the URL and the exact commit used for the build.
