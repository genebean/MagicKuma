# Maintaining MagicKuma

For an operational incident start with the [runbook](docs/runbook.md). For a proposed code change start with the [contributor guide](CONTRIBUTING.md).

## Review a change

1. Check the PR base. Prefer one PR against main with focused commits. If there is a stack, merge the bottom PR first, then explicitly retarget the next PR to main and wait for fresh checks. A merge into a branch that already landed does not update main.
2. Read the changelog and the operator-facing behavior before reviewing implementation details. Check whether existing configurations, credentials or persisted records need migration.
3. Use the table below to investigate failing jobs. Open the job summary for counts and its log for the failing step. Download the JUnit or coverage artifact for more detail. A skipped integration job means its prerequisites did not pass.
4. After merging, confirm the expected files are on main and the push workflow passed on that commit. Do this before tagging.

| Job | What to check |
| --- | --- |
| static | Formatting, module drift, compatibility pins, secret scan, Go advisory reachability and cross-compilation |
| unit | Replay the printed Go shuffle seed. Inspect race reports and the 90% statement threshold. |
| metrics | Compare the failing panel or rule against both query engines and the receiver's actual metric names. |
| live | Check the pinned release downloads, prior-state upgrade, actual Kuma monitor and manual check. |
| nixos | Separate flake evaluation from VM failures. Find the last guest command and inspect that unit's journal. |
| image | Check archive hashes, binary version, platform builds and image scan. No publishing credentials are needed. |

## Dependency updates

Renovate extends [the shared preset](https://github.com/genebean/.github/blob/main/renovate-base.json). It supplies the schedule timezone, labels and grouped Actions updates. Local rules group Go and the compatibility pair separately. Review the weekly flake lock diff. Never enable automatic merging for a compatibility change.

For a Kuma update check the release tag, source revision and binary or frontend checksum in ci/live.sh. For a scanner update verify ci/secrets.sh. A version-only change should fail until the matching artifacts have been independently verified. Update the current claims checked by ci/versions.py. Preserve dated audit records. Review Nix package versions separately from downloaded fixtures.

## Prepare a release

- Set VERSION to the intended numeric version without a leading v. Move the release notes under the matching heading in CHANGELOG.md. Update the [install examples](docs/install.md). Preview the exact release text with `python3 ci/release-notes.py "v$(cat VERSION)"`. The tag must match the version and changelog. Use only stable numeric tags for this workflow.
- Run the [verification suite](docs/testing.md). Check the changelog and document upgrade, backup and rollback instructions. Retain the prior release as the next upgrade fixture.
- The image job rehearses local archives, checksums and OCI output. It never tests registry write credentials. A maintainer must explicitly approve creating a release tag.
- For a reviewed release tag in the form `v0.1.0`, the release workflow repeats CI, reserves a draft, pushes the image and publishes the archives. Confirm the tag points at the reviewed main commit, verify SHA256SUMS and check both Linux image platforms.
- Verify public access by downloading an archive and pulling the exact GHCR tag without signing in. Check the package visibility if the image requires authentication.
- If publishing fails, inspect the draft and registry before retrying. Never repoint a published tag. Use a new patch release for corrections.
- To roll back a state format change, stop writers and restore matching backups and binaries together. Never remove the marker to make an older version start.
