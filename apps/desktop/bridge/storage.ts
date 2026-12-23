import fs from "node:fs";
import path from "node:path";
import { randomUUID } from "node:crypto";
import { BridgeError } from "./client.ts";

export type NativeProfileStorage = Readonly<{
  profileId: string;
  root: string;
  storeMode: "create" | "open";
  settingsMutations: boolean;
}>;
const ID = /^[A-Za-z0-9._:/-]{1,120}$/u;
// The highest profile schema this build reads. A higher one was written by a
// newer Farol: it is refused with its own code and never rewritten.
const NEWEST_PROFILE_SCHEMA = 2;
// Canonical decimal, any number of digits: a huge version is still newer.
const PROFILE_SCHEMA = /^farol-native-profile\/([1-9][0-9]*)$/u;
function schemaIsNewer(schema: unknown): boolean {
  const match = typeof schema === "string" ? PROFILE_SCHEMA.exec(schema) : null;
  return match !== null && BigInt(match[1]!) > BigInt(NEWEST_PROFILE_SCHEMA);
}
function refused(): never {
  throw new BridgeError("refused", "native_profile_storage_invalid");
}
function newerThanBuild(): never {
  throw new BridgeError("refused", "FAROL_PROFILE_NEWER_THAN_BUILD");
}
function privateDirectory(directory: string): fs.BigIntStats {
  const stat = fs.lstatSync(directory, { bigint: true });
  if (
    !stat.isDirectory() ||
    stat.isSymbolicLink() ||
    stat.uid !== BigInt(process.getuid!()) ||
    (stat.mode & 0o777n) !== 0o700n ||
    fs.realpathSync(directory) !== directory
  )
    refused();
  return stat;
}
function unchanged(directory: string, before: fs.BigIntStats): void {
  const after = privateDirectory(directory);
  if (before.dev !== after.dev || before.ino !== after.ino) refused();
}

// Read-only probe for the very start of desktop startup, before any admission
// or write. It refuses a profile written by a newer build, and a marker larger
// than the full check accepts. Every other state (absent, unusual, not a
// regular file, not reachable without following a link) is left to the full
// check that follows; the probe never blocks on a special file.
const PROFILE_MARKER_MAX = 4096;
function plainDirectory(directory: string): void {
  const stat = fs.lstatSync(directory, { bigint: true });
  if (
    !stat.isDirectory() ||
    stat.isSymbolicLink() ||
    fs.realpathSync(directory) !== directory
  )
    refused();
}
export function refuseProfileNewerThanBuild(stateRoot: string): void {
  let fd: number;
  try {
    // No link anywhere on the way. Ownership and mode are not required here:
    // a newer marker is refused even after a restore left loose permissions.
    plainDirectory(stateRoot);
    plainDirectory(path.join(stateRoot, "go-core"));
    fd = fs.openSync(
      path.join(stateRoot, "go-core", "profile.json"),
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
    );
  } catch {
    return;
  }
  let schema: unknown;
  try {
    const before = fs.fstatSync(fd, { bigint: true });
    if (!before.isFile()) return;
    if (before.size > BigInt(PROFILE_MARKER_MAX)) refused();
    const bytes = Buffer.alloc(PROFILE_MARKER_MAX + 1);
    const count = fs.readSync(fd, bytes, 0, bytes.length, 0);
    if (count > PROFILE_MARKER_MAX) refused();
    try {
      schema = (
        JSON.parse(bytes.subarray(0, count).toString("utf8")) as {
          schema?: unknown;
        } | null
      )?.schema;
    } catch {
      return;
    }
  } finally {
    fs.closeSync(fd);
  }
  if (schemaIsNewer(schema)) newerThanBuild();
}

// The Computer identity an earlier start recorded for this native profile, read
// before the core runs: a first run that stopped between the profile and the
// settings must name the same Computer again. Anything unreadable is left to
// the full check, which refuses it.
export function recordedComputerId(stateRoot: string): string | null {
  let fd: number | undefined;
  try {
    plainDirectory(stateRoot);
    plainDirectory(path.join(stateRoot, "go-core"));
    fd = fs.openSync(
      path.join(stateRoot, "go-core", "profile.json"),
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
    );
    if (!fs.fstatSync(fd, { bigint: true }).isFile()) return null;
    const bytes = Buffer.alloc(PROFILE_MARKER_MAX + 1);
    const count = fs.readSync(fd, bytes, 0, bytes.length, 0);
    const recorded = (
      JSON.parse(bytes.subarray(0, count).toString("utf8")) as {
        computerId?: unknown;
      } | null
    )?.computerId;
    return typeof recorded === "string" && ID.test(recorded) ? recorded : null;
  } catch {
    return null;
  } finally {
    if (fd !== undefined) fs.closeSync(fd);
  }
}

// Host resource provisioning only, below the already selected private desktop
// state root. It creates no approval, task or journal and never retries create
// after a failed open. Partial initialization is retained and refuses next launch.
export function openNativeProfileStorage(
  stateRoot: string,
  computerId: string,
): NativeProfileStorage {
  return selectNativeProfileStorage(stateRoot, computerId, false);
}

// Recovery selects an existing identity only. No provisioning, repair or journal
// access is performed; version-2 metadata cannot enable a mutation writer here.
export function openExistingNativeProfileStorage(
  stateRoot: string,
  computerId: string,
): NativeProfileStorage {
  return selectNativeProfileStorage(stateRoot, computerId, true);
}

function selectNativeProfileStorage(
  stateRoot: string,
  computerId: string,
  existingOnly: boolean,
): NativeProfileStorage {
  // The hosts the core qualifies a profile on.
  if (
    (process.platform !== "darwin" && process.platform !== "linux") ||
    typeof process.getuid !== "function" ||
    !path.isAbsolute(stateRoot) ||
    path.resolve(stateRoot) !== stateRoot ||
    stateRoot.includes("\0") ||
    !ID.test(computerId)
  )
    refused();
  const parent = privateDirectory(stateRoot);
  const root = path.join(stateRoot, "go-core");
  let created = false;
  if (!existingOnly) {
    try {
      fs.mkdirSync(root, { mode: 0o700 });
      created = true;
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
    }
  }
  unchanged(stateRoot, parent);
  const directory = privateDirectory(root);
  const marker = path.join(root, "profile.json");
  let profileId: string;
  let settingsMutations = false;
  if (created) {
    fs.mkdirSync(path.join(root, "computer"), { mode: 0o700 });
    fs.mkdirSync(path.join(root, "computer", "mutations"), { mode: 0o700 });
    fs.mkdirSync(path.join(root, "chat"), { mode: 0o700 });
    fs.mkdirSync(path.join(root, "task"), { mode: 0o700 });
    profileId = randomUUID();
    const fd = fs.openSync(
      marker,
      fs.constants.O_WRONLY |
        fs.constants.O_CREAT |
        fs.constants.O_EXCL |
        fs.constants.O_NOFOLLOW,
      0o600,
    );
    try {
      fs.writeFileSync(
        fd,
        JSON.stringify({
          schema: "farol-native-profile/2",
          profileId,
          computerId,
        }) + "\n",
      );
      fs.fsyncSync(fd);
    } finally {
      fs.closeSync(fd);
    }
    const computerPath = path.join(root, "computer");
    const computer = privateDirectory(computerPath);
    const computerFd = fs.openSync(
      computerPath,
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW,
    );
    try {
      const held = fs.fstatSync(computerFd, { bigint: true });
      if (held.dev !== computer.dev || held.ino !== computer.ino) refused();
      fs.fsyncSync(computerFd);
      unchanged(computerPath, computer);
    } finally {
      fs.closeSync(computerFd);
    }
    settingsMutations = true;
    const directoryFd = fs.openSync(
      root,
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW,
    );
    try {
      const held = fs.fstatSync(directoryFd, { bigint: true });
      if (held.dev !== directory.dev || held.ino !== directory.ino) refused();
      fs.fsyncSync(directoryFd);
    } finally {
      fs.closeSync(directoryFd);
    }
    const parentFd = fs.openSync(
      stateRoot,
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW,
    );
    try {
      const held = fs.fstatSync(parentFd, { bigint: true });
      if (held.dev !== parent.dev || held.ino !== parent.ino) refused();
      fs.fsyncSync(parentFd);
    } finally {
      fs.closeSync(parentFd);
    }
  } else {
    const fd = fs.openSync(
      marker,
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
    );
    try {
      const before = fs.fstatSync(fd, { bigint: true });
      if (
        !before.isFile() ||
        before.nlink !== 1n ||
        before.uid !== BigInt(process.getuid()) ||
        (before.mode & 0o777n) !== 0o600n ||
        before.size > 4096n
      )
        refused();
      const bytes = Buffer.alloc(4097);
      const count = fs.readSync(fd, bytes, 0, bytes.length, 0);
      const after = fs.fstatSync(fd, { bigint: true });
      if (
        BigInt(count) !== before.size ||
        before.size !== after.size ||
        before.mtimeNs !== after.mtimeNs ||
        before.ctimeNs !== after.ctimeNs ||
        before.nlink !== after.nlink
      )
        refused();
      const value: unknown = JSON.parse(
        bytes.subarray(0, count).toString("utf8"),
      );
      if (value === null || typeof value !== "object" || Array.isArray(value))
        refused();
      const record = value as Record<string, unknown>;
      if (schemaIsNewer(record.schema)) newerThanBuild();
      if (
        Object.keys(record).sort().join(",") !==
          "computerId,profileId,schema" ||
        (record.schema !== "farol-native-profile/1" &&
          record.schema !== "farol-native-profile/2") ||
        record.computerId !== computerId ||
        typeof record.profileId !== "string" ||
        !ID.test(record.profileId)
      )
        refused();
      profileId = record.profileId;
      settingsMutations = record.schema === "farol-native-profile/2";
    } finally {
      fs.closeSync(fd);
    }
  }
  privateDirectory(path.join(root, "computer"));
  privateDirectory(path.join(root, "chat"));
  // Existing missing Task storage fails here; open never provisions or repairs it.
  privateDirectory(path.join(root, "task"));
  // Version 1 stays readable without gaining a mutation writer or migration.
  // Version 2 never recreates a lost/invalid journal child on open.
  if (settingsMutations && !existingOnly)
    privateDirectory(path.join(root, "computer", "mutations"));
  unchanged(root, directory);
  unchanged(stateRoot, parent);
  return Object.freeze({
    profileId,
    root,
    storeMode: created ? "create" : "open",
    settingsMutations: settingsMutations && !existingOnly,
  });
}
