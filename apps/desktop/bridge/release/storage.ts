import fs from "node:fs";
import path from "node:path";
import { BridgeError } from "../errors.ts";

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
