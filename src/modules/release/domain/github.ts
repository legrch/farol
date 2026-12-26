import type { ReleaseChannel } from "./version";

export const GITHUB_RELEASE_REPOSITORY = "legrch/farol";
// Historical manifests are local recovery evidence, never a second feed.
export const RETAINED_GITHUB_RELEASE_REPOSITORY = "legrch/farol-releases";
export const GITHUB_RELEASES_API = `https://api.github.com/repos/${GITHUB_RELEASE_REPOSITORY}/releases?per_page=100`;
// GitHub answers at most this many releases on a page, so only a shorter page
// ends the catalogue.
export const RELEASE_PAGE_SIZE = 100;
// The catalogue is bounded: these are the only API URLs ever asked for.
export const GITHUB_RELEASE_PAGES: readonly string[] = Array.from(
  { length: 10 },
  (_, index) =>
    index === 0
      ? GITHUB_RELEASES_API
      : `${GITHUB_RELEASES_API}&page=${index + 1}`,
);
export const RELEASE_MANIFEST_ASSET = "farol-release.json";
// One page. A published release is about 7 KiB of metadata before its notes.
export const MAX_RELEASES_JSON_BYTES = 4_194_304;
export const MAX_MANIFEST_BYTES = 16_384;
export const MAX_ARCHIVE_BYTES = 2_147_483_648;
export const FAROL_BUNDLE_ID = "io.github.legrch.farol";
// The publisher that this build trusts: SIGNING_TEAM_ID of
// tooling/signing-policy.mjs, and the same as in Go
// (apps/engine/modules/release/domain/signature). While it is empty the build is
// unsigned and no signed record or release is confirmed.
export const PINNED_TEAM: string = "";

// The last four are causes outside the release, each with its own thing to do.
export type GithubReleaseErrorCode =
  | "invalid_installed_version"
  | "invalid_release_metadata"
  | "release_catalogue_incomplete"
  | "release_not_found"
  | "invalid_manifest"
  | "release_format_newer"
  | "release_mismatch"
  | "wrong_provenance"
  | "missing_asset"
  | "oversize"
  | "network_failure"
  | "interrupted"
  | "checksum_mismatch"
  | "package_mismatch"
  | "rate_limited"
  | "release_withdrawn"
  | "disk_full"
  | "download_timed_out"
  | "stage_unavailable";

export type StoppedRequest = Extract<
  GithubReleaseErrorCode,
  | "rate_limited"
  | "release_withdrawn"
  | "disk_full"
  | "download_timed_out"
  | "stage_unavailable"
>;

export type Outcome<T> =
  | Readonly<{ ok: true; value: T }>
  | Readonly<{
      ok: false;
      code: GithubReleaseErrorCode;
      // When GitHub's limit ends; nothing is asked of it before then.
      retryAt?: number;
    }>;

export type ReleaseManifest = Readonly<{
  schema: "farol.github-release/1";
  repository: typeof GITHUB_RELEASE_REPOSITORY;
  channel: ReleaseChannel;
  product: "Farol";
  bundleId: typeof FAROL_BUNDLE_ID;
  version: string;
  buildVersion: string;
  sourceCommit: string;
  sourceTreeDigest: string;
  buildId: string;
  artifactSha256: string;
  archiveSha256: string;
  archiveName: string;
  archiveSize: number;
  platform: "darwin";
  arch: "arm64";
  signing: "unsigned";
  notarized: false;
  sourceDirty: false;
}>;

/** The second format is always signed and notarized, the first one never. */
export type SignedReleaseManifest = Omit<
  ReleaseManifest,
  "schema" | "signing" | "notarized"
> &
  Readonly<{
    schema: "farol.github-release/2";
    signing: "developer-id";
    teamId: string;
    notarized: true;
  }>;

export type RetainedReleaseManifest =
  | (Omit<ReleaseManifest, "repository"> &
      Readonly<{
        repository:
          | typeof GITHUB_RELEASE_REPOSITORY
          | typeof RETAINED_GITHUB_RELEASE_REPOSITORY;
      }>)
  | SignedReleaseManifest;

export type RetainedReleaseRecord = Readonly<{
  schema: "farol.ready-update/1";
  handle: string;
  manifest: unknown;
  operation: Readonly<{ target: RetainedReleaseTarget }> | null;
  preparation?: Readonly<{ target: RetainedReleaseTarget }> | undefined;
}>;
type RetainedReleaseTarget = Readonly<{
  digest: string;
  version: string;
  buildId: string;
}>;

export type InstalledReleaseIdentity = Readonly<{
  version: string;
  buildVersion: string;
}>;

export type ReleaseAsset = Readonly<{
  name: string;
  url: string;
  size: number;
}>;
export type FetchedJson = Readonly<{
  value: unknown;
  finalUrl: string;
  redirects: readonly string[];
}>;

export type ImportedArchive = Readonly<{
  handle: string;
  size: number;
  sha256: string;
}>;

export type PackageIdentity = Readonly<{
  product: string;
  bundleId: string;
  version: string;
  buildVersion: string;
  updateChannel: string;
  buildId: string;
  sourceCommit: string;
  sourceTreeDigest: string;
  artifactSha256: string;
  signing: string;
  notarized: boolean;
}>;

export type VerifiedPackage = Readonly<{
  identity: PackageIdentity;
  stagedAppPath: string;
  stagingRoot: string;
}>;

export type PortFailure = Readonly<{
  ok: false;
  kind:
    | "network_failure"
    | "interrupted"
    | "oversize"
    | "package_mismatch"
    | StoppedRequest;
  retryAt?: number;
}>;

export type GithubReleasePorts = Readonly<{
  // Implementations must enforce byte limits while streaming, not after buffering.
  fetchJson(
    url: string,
    maxBytes: number,
  ): Promise<Readonly<{ ok: true; value: FetchedJson }> | PortFailure>;
  // Must rehash the staged bytes and verify the extracted package with the existing package verifier.
  verifyPackage(
    handle: string,
    manifest: RetainedReleaseManifest,
  ): Promise<Readonly<{ ok: true; value: VerifiedPackage }> | PortFailure>;
}>;

/** Whether a record names the pinned team. Who may follow whom is Go's rule. */
export function trustsTeam(teamId: unknown, team: string): boolean {
  return /^[A-Z0-9]{10}$/u.test(team) && teamId === team;
}
