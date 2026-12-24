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
    const code = (error as NodeJS.ErrnoException).code;
    if (code === "ENOENT") return [];
    if (code === "ENOTDIR") refused();
    throw error;
  }
}

// The core's lock of its Access Store, and a first store it had not yet given
// its name.
const ACCESS_LOCK = "computer-access.lock";
const ACCESS_UNPUBLISHED = ".computer-access-first.tmp";
// The marker before it has its name.
const MARKER_UNPUBLISHED = /^\.profile-[A-Za-z0-9-]{1,36}\.tmp$/u;

// Whether no core ever served this profile, judged from what is on disk. The
// core publishes its Access Store (computer/computer-access.json) before it
// keeps anything else here, and removes nothing it kept. So a profile without
// one, holding no more than what is made on the way to it, reads as never
// served. Every other name, known or not, is a former life: then a missing
// store stays missing and is refused.
//
// A served profile stripped back to exactly this cannot be told from it, unless
// its lock holds a transition mark (ownSkeleton): nothing beside go-core helps,
// as releases before the core wrote the settings document and the launch root's
// lock. Its new store holds nothing. What is served from then on is what the
// settings document says, and what only the lost files restricted is gone with
// them.
function neverServed(root: string): boolean {
  const only = (directory: string, ...allowed: string[]): boolean =>
    names(directory).every((name) => allowed.includes(name));
  const computer = path.join(root, "computer");
  return (
    names(root).every(
      (name) =>
        ["chat", "computer", "profile.json", "task"].includes(name) ||
        MARKER_UNPUBLISHED.test(name),
    ) &&
    only(path.join(root, "chat")) &&
    only(path.join(root, "task")) &&
    only(computer, "mutations", ACCESS_LOCK, ACCESS_UNPUBLISHED) &&
    only(path.join(computer, "mutations"))
  );
}

// Everything such a profile holds is this user's own and private. A link, or an
// entry of another mode or owner, is neither repaired nor written through. The
// core's lock is empty until a served profile marks its first transition in it:
// one that holds anything tells of a former life.
function ownSkeleton(root: string): void {
  const computer = path.join(root, "computer");
  for (const holder of [
    root,
    path.join(root, "chat"),
    computer,
    path.join(computer, "mutations"),
    path.join(root, "task"),
  ])
    for (const name of names(holder)) {
      const entry = path.join(holder, name);
      if (["chat", "computer", "mutations", "task"].includes(name)) {
        privateDirectory(entry);
        continue;
      }
      const stat = fs.lstatSync(entry, { bigint: true });
      if (
        !stat.isFile() ||
        stat.uid !== BigInt(process.getuid!()) ||
        (stat.mode & 0o777n) !== 0o600n ||
        (name === ACCESS_LOCK && stat.size !== 0n)
      )
        refused();
    }
}

// The marker as it stands: absent, cut short so that it says nothing, as an
// interrupted first run of an earlier release left it, or written. A written one
// is for the full check. A cut one is named, to be told from any other file.
type Marked =
  { state: "absent" | "written" } | { state: "partial"; file: string };

function marked(marker: string): Marked {
  let fd: number;
  try {
    fd = fs.openSync(
      marker,
      fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
    );
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT")
      return { state: "absent" };
    throw error;
  }
  try {
    const stat = fs.fstatSync(fd, { bigint: true });
    if (!stat.isFile()) return { state: "written" };
    const bytes = Buffer.alloc(PROFILE_MARKER_MAX + 1);
    const count = fs.readSync(fd, bytes, 0, bytes.length, 0);
    if (count > PROFILE_MARKER_MAX) return { state: "written" };
    try {
      JSON.parse(bytes.subarray(0, count).toString("utf8"));
      return { state: "written" };
    } catch {
      return { state: "partial", file: `${stat.dev}:${stat.ino}` };
    }
  } finally {
    fs.closeSync(fd);
  }
}

// A cut marker goes only while it is still the file that was judged and still
// says nothing: one that another provisioner made whole stays. Nothing holds the
// name between that look and the removal. There only the app's single-instance
// lock keeps another provisioner out.
function removeCut(marker: string, judged: string): void {
  const again = marked(marker);
  if (again.state === "partial" && again.file === judged)
    fs.rmSync(marker, { force: true });
}

// Writes and syncs the marker under a name of its own and then links it to the
// marker's, which never replaces one.
function nameProfile(root: string, marker: string, computerId: string): void {
  const temporary = path.join(root, `.profile-${randomUUID()}.tmp`);
  const fd = fs.openSync(
    temporary,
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
  try {
    fs.linkSync(temporary, marker);
  } catch (error) {
    // Another provisioner named the profile first: the link finds its marker, or
    // this run's file is already gone as a leftover of a named profile.
    const code = (error as NodeJS.ErrnoException).code;
    if (
      code !== "EEXIST" &&
      (code !== "ENOENT" || marked(marker).state !== "written")
    )
      throw error;
  } finally {
    fs.rmSync(temporary, { force: true });
  }
}

// Gives the profile its identity where it has none: of two provisioners, one
// names the profile and both read that.
function publishMarker(root: string, computerId: string): void {
  const marker = path.join(root, "profile.json");
  const found = marked(marker);
  if (found.state === "partial") removeCut(marker, found.file);
  if (found.state !== "written") nameProfile(root, marker, computerId);
  // What a killed run left unnamed goes only now that the profile is named, so
  // that no provisioner loses a file it still needs to name it.
  for (const name of names(root))
    if (MARKER_UNPUBLISHED.test(name))
      fs.rmSync(path.join(root, name), { force: true });
  // Also one that was here before, perhaps never synced, is durable before the
  // core is started.
  const fd = fs.openSync(
    marker,
    fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW,
  );
  try {
    fs.fsyncSync(fd);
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
  ownSkeleton(root);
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
  publishMarker(root, computerId);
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
