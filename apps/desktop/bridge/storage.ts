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

// The names in a directory, none where there is no directory.
function names(directory: string): string[] {
  try {
    return fs.readdirSync(directory);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw error;
  }
}

// The core's lock of its Access Store, and a first store it had not yet given
// its name.
const ACCESS_LOCK = "computer-access.lock";
const ACCESS_UNPUBLISHED = ".computer-access-first.tmp";

// Whether no core ever served this profile, proven from what is on disk. The
// core publishes its Access Store (computer/computer-access.json) before it
// keeps anything else here, and removes nothing it kept. So a profile without
// one, holding no more than what is made on the way to it, has no former life
// and no authority to lose. Every other name, known or not, is a former life:
// then a missing store stays missing and is refused. The run marker and the
// settings document prove nothing, as both can be older than the first start.
function neverServed(root: string): boolean {
  const only = (directory: string, ...allowed: string[]): boolean =>
    names(directory).every((name) => allowed.includes(name));
  const computer = path.join(root, "computer");
  return (
    only(root, "chat", "computer", "profile.json", "task") &&
    only(path.join(root, "chat")) &&
    only(path.join(root, "task")) &&
    only(computer, "mutations", ACCESS_LOCK, ACCESS_UNPUBLISHED) &&
    only(path.join(computer, "mutations"))
  );
}

// The marker as an interrupted first run may have left it: absent, or cut short
// so that it says nothing. Anything else is for the full check.
function unwritten(marker: string): boolean {
  let fd: number;
  try {
    fd = fs.openSync(
      marker,
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
    );
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return true;
    throw error;
  }
  try {
    if (!fs.fstatSync(fd, { bigint: true }).isFile()) return false;
    const bytes = Buffer.alloc(PROFILE_MARKER_MAX + 1);
    const count = fs.readSync(fd, bytes, 0, bytes.length, 0);
    if (count > PROFILE_MARKER_MAX) return false;
    try {
      JSON.parse(bytes.subarray(0, count).toString("utf8"));
      return false;
    } catch {
      return true;
    }
  } finally {
    fs.closeSync(fd);
  }
}

// Makes what a profile no core has served still lacks: its directories and its
// marker, durable before the core is started over them.
function provision(
  stateRoot: string,
  parent: fs.BigIntStats,
  root: string,
  directory: fs.BigIntStats,
  computerId: string,
): void {
  const computerPath = path.join(root, "computer");
  for (const child of [
    computerPath,
    path.join(computerPath, "mutations"),
    path.join(root, "chat"),
    path.join(root, "task"),
  ]) {
    try {
      fs.mkdirSync(child, { mode: 0o700 });
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
    }
    privateDirectory(child);
  }
  const marker = path.join(root, "profile.json");
  if (unwritten(marker)) {
    fs.rmSync(marker, { force: true });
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
          profileId: randomUUID(),
          computerId,
        }) + "\n",
      );
      fs.fsyncSync(fd);
    } finally {
      fs.closeSync(fd);
    }
  }
  for (const [held, before] of [
    [computerPath, privateDirectory(computerPath)],
    [root, directory],
    [stateRoot, parent],
  ] as const) {
    const fd = fs.openSync(
      held,
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW,
    );
    try {
      const open = fs.fstatSync(fd, { bigint: true });
      if (open.dev !== before.dev || open.ino !== before.ino) refused();
      fs.fsyncSync(fd);
      unchanged(held, before);
    } finally {
      fs.closeSync(fd);
    }
  }
}

// Host resource provisioning only, below the already selected private desktop
// state root. It creates no approval, task or journal. It asks the core to
// create until one has published its Access Store here, and then only to open:
// a store that was lost is never made again.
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
  const first = !existingOnly && (created || neverServed(root));
  if (first) {
    // Nothing of a newer build's profile is made or rewritten.
    refuseProfileNewerThanBuild(stateRoot);
    provision(stateRoot, parent, root, directory, computerId);
  }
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
      Object.keys(record).sort().join(",") !== "computerId,profileId,schema" ||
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
    storeMode: first ? "create" : "open",
    settingsMutations: settingsMutations && !existingOnly,
  });
}
