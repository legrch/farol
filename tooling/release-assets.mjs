// What the public files of a release are. The feed tool and the release check
// share this, and neither imports the other for it.
import fs from "node:fs";
import { productName } from "./harness-identity.ts";
import {
  SIGNING_TEAM_ID,
  UPDATE_FEED_URL,
  UPDATE_PUBLIC_ED25519,
} from "./signing-policy.mjs";

export function regular(file, maximum) {
  const info = fs.lstatSync(file);
  if (
    !info.isFile() ||
    info.nlink !== 1 ||
    info.size <= 0 ||
    info.size > maximum
  )
    throw Error("RELEASE_ASSET_FILE_INVALID");
  return info;
}

export const releaseRepository = "legrch/farol";
export const feedName = "appcast.xml";
export const feedLimit = 16384;

export function archiveName(version) {
  return `${productName}-${version}-darwin-arm64.zip`;
}

/** The exact files of a release, each with its size limit. */
export function releaseAssets(version, signed) {
  return new Map([
    [archiveName(version), 2147483648],
    ["farol-release.json", 16384],
    ["SHA256SUMS", 1024],
    ...(signed ? [[feedName, feedLimit]] : []),
  ]);
}

export const pinnedUpdates = () => ({
  publicEdKey: UPDATE_PUBLIC_ED25519,
  feedUrl: UPDATE_FEED_URL,
});

export function signedRelease(manifest, team = SIGNING_TEAM_ID) {
  return (
    manifest.schema === "farol.github-release/2" &&
    manifest.signing === "developer-id" &&
    manifest.notarized === true &&
    typeof team === "string" &&
    /^[A-Z0-9]{10}$/u.test(team) &&
    manifest.teamId === team
  );
}
