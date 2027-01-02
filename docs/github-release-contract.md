# GitHub release contract

New binary releases and producer manifest validation use the single selected `legrch/farol` repository. Historical `legrch/farol-releases` records remain local recovery evidence. This contract does not create a release, install an app or authorize publication of private source/history. From 0.6.0 a signed Farol reads the [update feed](development/appcast.md#where-the-feed-lives) of the Latest release and [updates itself](guides/updates.md).

## Producer contract

Before publishing, the platform record that `tooling/shell-platform.json` names must have its native qualification on macOS. The packaging gate compares only the hashes, so a record without one passes it; `tooling/release-candidate.mjs` then refuses to prepare or publish the release while the record's id says `NOT-QUALIFIED`. [The process reference](reference/modules/computer/infra/process.md) says which records are qualified.

Publish an accepted release under `v<version>`, with a single `farol-release.json` asset and a single `Farol-<version>-darwin-arm64.zip` asset. A signed release (format 2) also has a single `appcast.xml` asset, signed with the pinned update key for the package in that ZIP; an unsigned release has none. Installed copies read `https://github.com/legrch/farol/releases/latest/download/appcast.xml`, so a signed stable release without it leaves them without an answer. The release also carries `SHA256SUMS`. The assets must be fully uploaded before the release is exposed to the intended channel. Changed bytes require a new version. The manifest is strict JSON with these fields:

| Field                                         | Meaning                                                                                            |
| --------------------------------------------- | -------------------------------------------------------------------------------------------------- |
| `schema`                                      | `farol.github-release/1` for unsigned releases or `farol.github-release/2` for signed releases     |
| `repository`                                  | `legrch/farol`                                                                                     |
| `channel`                                     | `stable` or `owner-beta`                                                                           |
| `product`, `bundleId`                         | `Farol`, `io.github.legrch.farol` (current package identity)                                       |
| `version`, `buildVersion`                     | SemVer and positive decimal macOS build version                                                    |
| `sourceCommit`, `sourceTreeDigest`, `buildId` | Exact source SHA-1, 64-hex source tree digest, and 64-hex build ID                                 |
| `artifactSha256`                              | Existing package verifier's digest of the extracted `.app` tree, **not** the ZIP digest            |
| `archiveSha256`, `archiveName`, `archiveSize` | Digest, fixed asset name, and exact byte count of the downloadable ZIP                             |
| `platform`, `arch`                            | `darwin`, `arm64`                                                                                  |
| `signing`, `notarized`, `sourceDirty`         | Format 1 requires `unsigned`, `false`, `false`. Format 2 requires `developer-id`, `true`, `false`. |
| `teamId`                                      | Required only in format 2, equal to the pinned team. Format 1 omits it.                            |

Stable packages use `github-stable`; retained owner-beta packages use `github-owner-beta`. Every new version must exceed the highest macOS build number across both channels. The producer creates this release manifest only from a clean, accepted package and proves the copied source/build/package fields against its package attestation. Packages contain `Farol.app`; schemas 7 and 8 also require the embedded Go/core artifact checks. The bundle identifier is `io.github.legrch.farol`.

The [install command](start/installation.md) reads this manifest and `SHA256SUMS` and checks the archive's size and digest before it unpacks it.
