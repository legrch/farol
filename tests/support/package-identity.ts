import {
  PINNED_TEAM,
  type RetainedReleaseManifest,
} from "../../src/modules/release/domain/github";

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

/**
 * How the scripted engine judges a package. The app asks Go
 * (`domain/verification`), which has its own table of cases.
 */
export function packageMatchesRelease(
  actual: PackageIdentity,
  expected: RetainedReleaseManifest,
  team: string = PINNED_TEAM,
): boolean {
  return (
    team === "" &&
    expected.signing === "unsigned" &&
    actual.product === expected.product &&
    actual.bundleId === expected.bundleId &&
    actual.version === expected.version &&
    actual.buildVersion === expected.buildVersion &&
    actual.updateChannel ===
      (expected.channel === "owner-beta"
        ? "github-owner-beta"
        : "github-stable") &&
    actual.buildId === expected.buildId &&
    actual.sourceCommit === expected.sourceCommit &&
    actual.sourceTreeDigest === expected.sourceTreeDigest &&
    actual.artifactSha256 === expected.artifactSha256 &&
    actual.signing === expected.signing &&
    actual.notarized === expected.notarized
  );
}
