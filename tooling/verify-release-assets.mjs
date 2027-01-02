// Check only the public handoff. The existing archive producer owns package
// authentication, extraction and physical identity verification.
import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { execFileSync } from "node:child_process";
import { pathToFileURL } from "node:url";
import { verifyReleaseFeed } from "./appcast.mjs";
import {
  archiveName,
  feedName,
  pinnedUpdates,
  regular,
  releaseAssets,
  releaseRepository,
  signedRelease,
} from "./release-assets.mjs";
import { assertAboveLastUnsigned, SIGNING_TEAM_ID } from "./signing-policy.mjs";

export async function verifyReleaseAssets(
  directory,
  { version, head, team = SIGNING_TEAM_ID, updates = pinnedUpdates() },
) {
  const manifestPath = path.join(directory, "farol-release.json");
  regular(manifestPath, 16384);
  const manifest = JSON.parse(fs.readFileSync(manifestPath, "utf8"));
  if (!manifest || typeof manifest !== "object")
    throw Error("RELEASE_ASSET_IDENTITY_INVALID");
  const archive = archiveName(version);
  const unsigned =
    manifest.schema === "farol.github-release/1" &&
    manifest.signing === "unsigned" &&
    manifest.notarized === false &&
    !Object.hasOwn(manifest, "teamId");
  const signed = signedRelease(manifest, team);
  if (
    !(unsigned || signed) ||
    manifest.repository !== releaseRepository ||
    manifest.version !== version ||
    manifest.sourceCommit !== head ||
    manifest.sourceDirty !== false ||
    manifest.platform !== "darwin" ||
    manifest.arch !== "arm64" ||
    manifest.archiveName !== archive ||
    !/^[a-f0-9]{64}$/u.test(manifest.archiveSha256 ?? "")
  )
    throw Error("RELEASE_ASSET_IDENTITY_INVALID");
  if (signed) assertAboveLastUnsigned(manifest);
  const entries = fs
    .readdirSync(directory)
    .filter((name) => name !== "private")
    .sort();
  if (signed && !entries.includes(feedName))
    throw Error("RELEASE_FEED_REQUIRED");
  const assets = releaseAssets(version, signed);
  if (JSON.stringify(entries) !== JSON.stringify([...assets.keys()].sort()))
    throw Error("RELEASE_ASSET_SET_INVALID");
  if (signed) regular(path.join(directory, feedName), assets.get(feedName));
  regular(path.join(directory, "SHA256SUMS"), 1024);
  const sums = fs.readFileSync(path.join(directory, "SHA256SUMS"), "utf8");
  if (sums !== `${manifest.archiveSha256}  ${archive}\n`)
    throw Error("RELEASE_CHECKSUMS_INVALID");
  const archivePath = path.join(directory, archive);
  const info = regular(archivePath, 2147483648);
  if (info.size !== manifest.archiveSize)
    throw Error("RELEASE_ARCHIVE_SIZE_INVALID");
  const hash = createHash("sha256");
  for await (const chunk of fs.createReadStream(archivePath))
    hash.update(chunk);
  if (hash.digest("hex") !== manifest.archiveSha256)
    throw Error("RELEASE_ARCHIVE_DIGEST_INVALID");
  // Last: it reads the package in the archive whose digest now holds.
  if (signed) verifyReleaseFeed(directory, { team, updates });
  return [...assets.keys()];
}

if (
  process.argv[1] &&
  import.meta.url === pathToFileURL(process.argv[1]).href
) {
  if (process.argv.length !== 3)
    throw Error("RELEASE_ASSET_DIRECTORY_REQUIRED");
  const { version } = JSON.parse(fs.readFileSync("package.json", "utf8"));
  const head = execFileSync("git", ["rev-parse", "HEAD"], {
    encoding: "utf8",
  }).trim();
  console.log(
    JSON.stringify(
      await verifyReleaseAssets(process.argv[2], { version, head }),
    ),
  );
}
