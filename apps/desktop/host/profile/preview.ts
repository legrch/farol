import fs from "node:fs";
import path from "node:path";

// Fixed owner-operated channel. It never selects the historical installed
// profile or the development profile, and has no installed updater authority.
export const OWNER_PREVIEW_IDENTITY = Object.freeze({
  environment: "owner-preview",
  displayName: "Farol Preview",
  displayEdition: "",
  applicationId: "local.farol.owner.preview",
  applicationName: "Farol Preview",
  dataDirectoryName: "Farol Preview",
  runtimePartition: "persist:farol-owner-preview-runtime",
  chatGptPartition: "persist:farol-owner-preview-chatgpt",
  runtimeIdentity: "farol-owner-preview-runtime",
  runtimeServiceName: "Farol Preview Runtime",
} as const);

/** Fixed identity calculation; this neither opens nor migrates a profile. */
export function ownerPreviewIdentity(appData: string) {
  if (!path.isAbsolute(appData) || appData.includes("\0")) {
    throw new Error("DESKTOP_APP_DATA_INVALID");
  }
  const { dataDirectoryName, ...identity } = OWNER_PREVIEW_IDENTITY;
  const userData = path.join(appData, dataDirectoryName);
  return {
    ...identity,
    userData,
    sessionData: userData,
    codexHome: path.join(userData, "farol-private", "codex-home"),
  };
}

/** Read-only admission before Electron selects or writes the Preview profile.
 * No alias adoption, directory repair, creation or profile-content reads.
 */
export function assertOwnerPreviewProfileSeparation(appData: string): void {
  const invalid = () => new Error("OWNER_PREVIEW_PROFILE_DIRECTORY_UNSAFE");
  const uid = process.getuid?.();
  if (
    uid === undefined ||
    !path.isAbsolute(appData) ||
    appData.includes("\0") ||
    path.resolve(appData) !== appData
  )
    throw invalid();
  const profile = ownerPreviewIdentity(appData).userData;
  const privateRoot = path.join(profile, "farol-private");
  // Fixed storage ancestors used by private-home, credential, state and
  // Chromium partition consumers. Inspect metadata only, without following
  // an alias or reading existing profile contents.
  const storageDirectories = [
    profile,
    privateRoot,
    ...[
      "codex-home",
      "process-home",
      "secure-mcp-connector",
      "model-endpoint",
    ].map((name) => path.join(privateRoot, name)),
    path.join(profile, "farol-state"),
    path.join(profile, "Partitions"),
    ...[
      OWNER_PREVIEW_IDENTITY.runtimePartition,
      OWNER_PREVIEW_IDENTITY.chatGptPartition,
    ].map((partition) =>
      path.join(profile, "Partitions", partition.slice("persist:".length)),
    ),
  ];
  const storage = new Set(storageDirectories);
  const directories: string[] = [];
  for (let parent = appData; ; parent = path.dirname(parent)) {
    directories.unshift(parent);
    if (parent === path.dirname(parent)) break;
  }
  try {
    for (const directory of [...directories, ...storageDirectories]) {
      let info;
      try {
        info = fs.lstatSync(directory);
      } catch (error) {
        if (
          storage.has(directory) &&
          (error as NodeJS.ErrnoException).code === "ENOENT"
        )
          continue;
        throw error;
      }
      // The canonical system temporary root is a sticky ancestor of disposable
      // tests. App-data/profile themselves must always be owned and non-writable
      // by other users; a sticky application-data root is never sufficient.
      const temporaryAncestor =
        directory !== appData &&
        directory !== profile &&
        info.uid === 0 &&
        (info.mode & 0o1000) !== 0 &&
        (directory === "/tmp" || directory === "/private/tmp");
      if (
        !info.isDirectory() ||
        info.isSymbolicLink() ||
        (info.uid !== 0 && info.uid !== uid) ||
        ((directory === appData || storage.has(directory)) &&
          info.uid !== uid) ||
        (directory === profile && (info.mode & 0o077) !== 0) ||
        ((info.mode & 0o022) !== 0 && !temporaryAncestor) ||
        fs.realpathSync.native(directory) !== directory
      )
        throw invalid();
    }
  } catch {
    throw invalid();
  }
}

/** Create only the missing fixed Preview leaf privately, after physical
 * ancestor admission. Never chmod, migrate or replace an existing profile.
 */
export function prepareOwnerPreviewProfile(appData: string): void {
  assertOwnerPreviewProfileSeparation(appData);
  const profile = ownerPreviewIdentity(appData).userData;
  try {
    fs.mkdirSync(profile, { mode: 0o700 });
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "EEXIST")
      throw new Error("OWNER_PREVIEW_PROFILE_DIRECTORY_UNSAFE");
  }
  // Recheck before Electron observes the leaf, including an EEXIST race.
  assertOwnerPreviewProfileSeparation(appData);
}
