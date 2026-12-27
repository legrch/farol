import fs from "node:fs";
import path from "node:path";
import { BridgeError } from "./client.ts";

// The desktop's read-only looks at a native profile. The engine alone names,
// makes and opens one (pkg/profile).
export type NativeProfileStorage = Readonly<{
  profileId: string;
  root: string;
  storeMode: "open";
  settingsMutations: false;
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
// regular file, not reachable without following a link) is left to the
// engine's full check that follows; the probe never blocks on a special file.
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

// What the marker of the profile says, or null where it is not reachable
// without following a link, is no regular file or says nothing.
function readMarker(
  stateRoot: string,
): { schema?: unknown; computerId?: unknown } | null {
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
    return JSON.parse(bytes.subarray(0, count).toString("utf8")) as {
      schema?: unknown;
      computerId?: unknown;
    } | null;
  } catch {
    return null;
  } finally {
    if (fd !== undefined) fs.closeSync(fd);
  }
}

// The Computer identity an earlier start recorded for this native profile, read
// before the core runs: a first run that stopped between the profile and the
// settings must name the same Computer again. Anything unreadable is left to
// the engine's check, which refuses it.
export function recordedComputerId(stateRoot: string): string | null {
  const recorded = readMarker(stateRoot)?.computerId;
  return typeof recorded === "string" && ID.test(recorded) ? recorded : null;
}

// Whether the profile the engine opened has mutation storage: a version 1
// profile keeps its read-only route.
export function profileHasMutations(stateRoot: string): boolean {
  return readMarker(stateRoot)?.schema === "farol-native-profile/2";
}

// The closed update tool selects an existing identity only, and goes with this
// function. Nothing is made or repaired, and no mutation writer is enabled.
export function openExistingNativeProfileStorage(
  stateRoot: string,
  computerId: string,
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
  const directory = privateDirectory(root);
  let profileId: string;
  const fd = fs.openSync(
    path.join(root, "profile.json"),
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
      Object.keys(record).sort().join(",") !== "computerId,profileId,schema" ||
      (record.schema !== "farol-native-profile/1" &&
        record.schema !== "farol-native-profile/2") ||
      record.computerId !== computerId ||
      typeof record.profileId !== "string" ||
      !ID.test(record.profileId)
    )
      refused();
    profileId = record.profileId;
  } finally {
    fs.closeSync(fd);
  }
  privateDirectory(path.join(root, "computer"));
  privateDirectory(path.join(root, "chat"));
  privateDirectory(path.join(root, "task"));
  unchanged(root, directory);
  unchanged(stateRoot, parent);
  return Object.freeze({
    profileId,
    root,
    storeMode: "open",
    settingsMutations: false,
  });
}
