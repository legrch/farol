import { constants as fsConstants } from "node:fs";
import fs from "node:fs/promises";

import { redactConfigText } from "./redact";
import {
  BLOCK_BEGIN,
  BLOCK_END,
  insertAt,
  locateRegion,
  nestedInside,
  regionText,
  removalSpan,
  removeRegion,
  SELECTION_BEGIN,
  SELECTION_END,
  type Bytes,
} from "./region";
import {
  claimTemporary,
  releaseTemporary,
  sweepTemporaries,
  takeEach,
} from "./temporary";

// Removes what an earlier version wrote into an ordinary Codex `config.toml`;
// this one writes no such region. It never parses the file into a TOML document
// and re-serializes it, which would risk reformatting sections Farol did not
// write. It does byte surgery on marked regions, so every byte outside those
// regions is untouched, by construction.
//
// Two independent regions, each with its own marker pair and backup:
//   1. The provider block, `[model_providers.<name>]`.
//   2. The provider selection, the root-table `model_provider = "…"` and
//      `model = "…"` pair, which stood before the first table header.
//
// A region was written as
//   <one "\n" when anything precedes it> BEGIN-marker … END-marker "\n"
// and nothing else. Its removal therefore needs nothing but the current file: it
// removes the region plus the one separator Farol placed before it (only where
// that separator is provably Farol's, so two owner lines are never joined), and
// every other byte, including whatever the owner added after the apply, stays
// where it was. The backups beside the file are secondary evidence for the
// owner; they are never the source of the removal. The file's bytes travel as a
// latin1 string so the surgery is binary-safe (no UTF-8 re-encoding).

const BLOCK_BACKUP_SUFFIX = ".farol-backup";

const SELECTION_BACKUP_SUFFIX = ".farol-selection-backup";

/**
 * Marks a `config.toml` that did not exist before Farol's first apply, so a
 * rollback that leaves no bytes at all removes the file instead of leaving
 * an empty one. It is the one fact the current bytes cannot carry.
 */
const CREATED_MARKER_SUFFIX = ".farol-created";

const NO_FOLLOW = fsConstants.O_NOFOLLOW ?? 0;
const CLOSE_ON_EXEC =
  (fsConstants as typeof fsConstants & { O_CLOEXEC?: number }).O_CLOEXEC ?? 0;

/**
 * `symlink`: the path is a symbolic link, which this module never reads through
 * or renames over. `malformed`: a Farol marker is present but missing,
 * duplicated, moved off its own line, or its partner is gone, so the region's
 * extent is not knowable and nothing is written.
 */
export type FarolModelConfigRollbackResult = Readonly<{
  status: "restored" | "not_present" | "symlink" | "malformed";
}>;

type ConfigRead =
  | Readonly<{ kind: "missing" }>
  | Readonly<{ kind: "symlink" }>
  | Readonly<{ kind: "file"; bytes: Bytes; mode: number }>;

/**
 * Reads the file without ever following a symbolic link: an `lstat` first
 * for a clear answer, then `O_NOFOLLOW` on the open itself so a link
 * planted between the two calls is still refused.
 */
async function readConfig(configPath: string): Promise<ConfigRead> {
  try {
    if ((await fs.lstat(configPath)).isSymbolicLink())
      return { kind: "symlink" };
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") {
      return { kind: "missing" };
    }
    throw error;
  }
  let handle;
  try {
    handle = await fs.open(
      configPath,
      fsConstants.O_RDONLY | NO_FOLLOW | CLOSE_ON_EXEC,
    );
  } catch (error) {
    const code = (error as NodeJS.ErrnoException).code;
    if (code === "ENOENT") return { kind: "missing" };
    if (code === "ELOOP") return { kind: "symlink" };
    throw error;
  }
  try {
    const info = await handle.stat();
    if (!info.isFile()) throw new Error("FAROL_MODEL_CONFIG_NOT_A_FILE");
    const buffer = await handle.readFile();
    return {
      kind: "file",
      bytes: buffer.toString("latin1"),
      mode: info.mode & 0o777,
    };
  } finally {
    await handle.close();
  }
}

/**
 * Writes `bytes` to `target` atomically: an exclusive, no-follow temporary
 * file in the same directory, fsync, mode set on the open descriptor, then
 * rename. A symbolic link sitting at `target` is replaced by the rename,
 * never written through.
 */
async function atomicWriteNoFollow(
  target: string,
  bytes: Bytes,
  mode: number,
): Promise<void> {
  const temporary = claimTemporary(target);
  let handle;
  try {
    handle = await fs.open(
      temporary,
      fsConstants.O_WRONLY |
        fsConstants.O_CREAT |
        fsConstants.O_EXCL |
        NO_FOLLOW |
        CLOSE_ON_EXEC,
      mode,
    );
    await handle.writeFile(Buffer.from(bytes, "latin1"));
    await handle.chmod(mode);
    await handle.sync();
    await handle.close();
    handle = undefined;
    await fs.rename(temporary, target);
  } finally {
    await handle?.close().catch(() => undefined);
    await releaseTemporary(temporary);
  }
}

const BACKUPS = [BLOCK_BACKUP_SUFFIX, SELECTION_BACKUP_SUFFIX];

/** The same bytes with the token of Farol's own block withheld. */
function withoutToken(bytes: Bytes): Bytes {
  const located = locateRegion(bytes, BLOCK_BEGIN, BLOCK_END);
  if (!located.ok || !located.region) return bytes;
  const { start, end } = located.region;
  const block = redactConfigText(bytes.slice(start, end)).text;
  return `${bytes.slice(0, start)}${block}${bytes.slice(end)}`;
}

/**
 * Removes every copy of the token that is no longer the config itself: what a
 * dead write left, and the token in a backup that an earlier version made. One
 * that stays keeps no other from being removed.
 */
async function removeTokenCopies(configPath: string): Promise<void> {
  const backups = BACKUPS.map((suffix) => `${configPath}${suffix}`);
  await takeEach([
    ...[configPath, ...backups].map((target) => () => sweepTemporaries(target)),
    ...backups.map((target) => async () => {
      const backup = await readConfig(target);
      if (backup.kind !== "file") return;
      const cleaned = withoutToken(backup.bytes);
      if (cleaned !== backup.bytes)
        await atomicWriteNoFollow(target, cleaned, 0o600);
    }),
  ]);
}

async function pathExists(target: string): Promise<boolean> {
  try {
    await fs.lstat(target);
    return true;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return false;
    throw error;
  }
}

async function removeManagedRegion(
  configPath: string,
  begin: Bytes,
  end: Bytes,
  lift: Readonly<{ begin: Bytes; end: Bytes }> | undefined,
): Promise<FarolModelConfigRollbackResult> {
  const read = await readConfig(configPath);
  if (read.kind === "missing") return { status: "not_present" };
  if (read.kind === "symlink") return { status: "symlink" };
  const located = locateRegion(read.bytes, begin, end);
  if (!located.ok) return { status: "malformed" };
  if (!located.region) return { status: "not_present" };
  const region = located.region;

  let remaining = removeRegion(read.bytes, region);
  if (lift) {
    const inner = locateRegion(read.bytes, lift.begin, lift.end);
    if (!inner.ok) return { status: "malformed" };
    if (inner.region && nestedInside(inner.region, region)) {
      // An early build put the selection inside the block: keep the inner
      // region, now standing where the outer one began.
      const keep = regionText(read.bytes, inner.region);
      const { from, to } = removalSpan(read.bytes, region);
      const head = read.bytes.slice(0, from);
      const tail = read.bytes.slice(to);
      // When the cut kept the owner's own line terminator, the lifted region
      // starts a fresh line and needs no separator of its own.
      remaining =
        from > 0 && head.endsWith("\n") && from === region.start
          ? `${head}${keep}\n${tail}`
          : insertAt(`${head}${tail}`, from, keep);
    }
  }

  const createdMarker = `${configPath}${CREATED_MARKER_SUFFIX}`;
  if (remaining.length === 0 && (await pathExists(createdMarker))) {
    await fs.rm(configPath, { force: true });
    await fs.rm(createdMarker, { force: true });
  } else {
    await atomicWriteNoFollow(configPath, remaining, read.mode);
  }
  return { status: "restored" };
}

/**
 * Removes exactly the managed provider block from the file's current bytes
 * — the region and the one separator Farol placed before it, never an owner
 * line terminator (see `removalSpan`) — and leaves
 * every other byte, including anything the owner added since, untouched.
 * A file Farol created that has nothing left in it is removed. Never
 * restores a backup: a torn or moved marker is refused as `malformed`. Throws
 * when a copy of the token stays beside the config, or a file there is so young
 * that another Farol may be writing it: the block is gone then, and asking again
 * a minute later removes the rest.
 */
export async function rollbackFarolModelConfigBlock(
  configPath: string,
): Promise<FarolModelConfigRollbackResult> {
  const result = await removeManagedRegion(configPath, BLOCK_BEGIN, BLOCK_END, {
    begin: SELECTION_BEGIN,
    end: SELECTION_END,
  });
  if (result.status === "restored" || result.status === "not_present")
    await removeTokenCopies(configPath);
  return result;
}

/** Removes exactly the managed selection region. See `rollbackFarolModelConfigBlock`. */
export async function rollbackFarolModelProviderSelection(
  configPath: string,
): Promise<FarolModelConfigRollbackResult> {
  return removeManagedRegion(
    configPath,
    SELECTION_BEGIN,
    SELECTION_END,
    undefined,
  );
}
