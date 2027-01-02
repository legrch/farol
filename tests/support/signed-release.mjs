// A signed release directory with synthetic ZIP metadata. It exercises the feed
// contract only: no app, no Apple signature and no real update key.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import {
  productBundleName,
  productName,
} from "../../tooling/harness-identity.ts";
import {
  archiveName,
  releaseRepository,
} from "../../tooling/release-assets.mjs";
import { BUNDLE_ID, RESOURCES } from "../../tooling/signing-policy.mjs";

/** Writes the manifest again for the archive as it is now. */
export function publishManifest(directory, manifest, fields = {}) {
  const bytes = fs.readFileSync(path.join(directory, manifest.archiveName));
  Object.assign(
    manifest,
    {
      archiveSize: bytes.length,
      archiveSha256: createHash("sha256").update(bytes).digest("hex"),
    },
    fields,
  );
  fs.writeFileSync(
    path.join(directory, "farol-release.json"),
    JSON.stringify(manifest),
  );
}

/** Writes the ZIP and `farol-release.json`. Returns the manifest. */
export function writeSignedRelease(
  directory,
  {
    version,
    buildVersion,
    publicEdKey,
    feedUrl,
    teamId,
    sourceCommit = "a".repeat(40),
    fields = {},
    alter = () => {},
  },
) {
  const source = {
    version,
    buildVersion,
    updateChannel: "github-stable",
    builtAt: "2027-01-01T12:00:00.000Z",
    sourceCommit,
    sourceTreeDigest: "d".repeat(64),
    sourceDirty: false,
  };
  const parts = { identity: createBuildIdentity(source) };
  const manifest = {
    schema: "farol.github-release/2",
    signing: "developer-id",
    notarized: true,
    teamId,
    version,
    buildVersion,
    repository: releaseRepository,
    archiveName: archiveName(version),
    bundleId: BUNDLE_ID,
    product: productName,
    channel: "stable",
    platform: "darwin",
    arch: "arm64",
    sourceDirty: false,
    sourceCommit: source.sourceCommit,
    buildId: parts.identity.buildId,
    artifactSha256: "c".repeat(64),
    sourceTreeDigest: source.sourceTreeDigest,
  };
  parts.build = {
    version,
    buildId: manifest.buildId,
    bundleId: BUNDLE_ID,
    updates: { publicEdKey, feedUrl },
  };
  const artifact = {
    ...manifest,
    schema: 8,
    signing: { kind: manifest.signing, teamId, identifier: BUNDLE_ID },
    ...fields,
  };
  parts.plist = {
    SUFeedURL: feedUrl,
    SUPublicEDKey: publicEdKey,
    CFBundleIdentifier: BUNDLE_ID,
    CFBundleShortVersionString: version,
    CFBundleVersion: buildVersion,
    LSMinimumSystemVersion: "13.4.1",
  };
  alter(parts, source);
  execFileSync(
    "/usr/bin/python3",
    [
      "-I",
      "-c",
      `
import json, plistlib, sys, zipfile
build, info, artifact, identity = json.load(sys.stdin)
with zipfile.ZipFile(sys.argv[1],"w") as archive:
    archive.writestr("artifact.json",json.dumps(artifact))
    archive.writestr(sys.argv[2], json.dumps(build))
    archive.writestr(sys.argv[3], plistlib.dumps(info))
    archive.writestr(sys.argv[4], json.dumps(identity))
    archive.writestr("payload",bytes(range(256)))
`,
      path.join(directory, manifest.archiveName),
      `${productBundleName}/${RESOURCES}/build-manifest.json`,
      `${productBundleName}/Contents/Info.plist`,
      `${productBundleName}/${RESOURCES}/build-identity.json`,
    ],
    {
      input: JSON.stringify([
        parts.build,
        parts.plist,
        artifact,
        parts.identity,
      ]),
    },
  );
  publishManifest(directory, manifest);
  return manifest;
}
