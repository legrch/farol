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

/** The bytes of one such file, read once through one descriptor: what is judged
 * is what was read, whatever lies at that name afterwards. */
export function readRegular(file, maximum) {
  const { O_RDONLY, O_NOFOLLOW, O_NONBLOCK } = fs.constants;
  let fd;
  try {
    fd = fs.openSync(file, O_RDONLY | O_NOFOLLOW | O_NONBLOCK);
  } catch (error) {
    if (error.code !== "ELOOP") throw error;
    throw Error("RELEASE_ASSET_FILE_INVALID");
  }
  try {
    const info = fs.fstatSync(fd);
    const valid =
      info.isFile() &&
      info.nlink === 1 &&
      info.size > 0 &&
      info.size <= maximum;
    const bytes = valid ? fs.readFileSync(fd) : undefined;
    if (bytes?.length !== info.size) throw Error("RELEASE_ASSET_FILE_INVALID");
    return bytes;
  } finally {
    fs.closeSync(fd);
  }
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
