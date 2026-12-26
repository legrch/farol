import { constants } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { createHash, randomBytes } from "node:crypto";
import type { z } from "zod";
import { MAX_RECORD_BYTES, RestoreIntent, type RepairInode } from "./record";

// The guarded filesystem layer under the update records: authentication of the
// owned state directories, the bounded private record read and the atomic
// durable write. Every check fails closed and keeps its classification: only a
// verified absence reads as null, a record changing under the read is refused,
// and a write is not complete until the file and its directory are synced. The
// open flags, modes and the fsync and rename order are the stored contract that
// earlier installed builds rely on.

type RepairInodeValue = z.infer<typeof RepairInode>;

export async function canonicalOwnedDirectory(
  directory: string,
  privateMode: boolean,
): Promise<void> {
  const stat = await fs.lstat(directory);
  if (directory === "/Applications" && !privateMode) {
    if (
      !stat.isDirectory() ||
      stat.isSymbolicLink() ||
      stat.uid !== 0 ||
      (stat.mode & 0o002) !== 0 ||
      ((stat.mode & 0o020) !== 0 && stat.gid !== 80) ||
      (await fs.realpath(directory)) !== directory
    )
      throw new Error("UPDATE_PRIVATE_STATE_INVALID");
    const current = await fs.lstat(directory);
    if (
      current.dev !== stat.dev ||
      current.ino !== stat.ino ||
      current.mode !== stat.mode ||
      current.uid !== stat.uid ||
      current.gid !== stat.gid
    )
      throw new Error("UPDATE_PRIVATE_STATE_INVALID");
    return;
  }
  if (
    !stat.isDirectory() ||
    stat.isSymbolicLink() ||
    stat.uid !== process.getuid?.() ||
    (stat.mode & (privateMode ? 0o077 : 0o022)) !== 0 ||
    (await fs.realpath(directory)) !== directory
  )
    throw new Error("UPDATE_PRIVATE_STATE_INVALID");
}
export async function repairDirectoryIdentity(
  directory: string,
  expected: RepairInodeValue,
  privateMode: boolean,
): Promise<void> {
  await canonicalOwnedDirectory(directory, privateMode);
  const fd = await fs.open(
    directory,
    constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
  );
  try {
    const actual = await fd.stat({ bigint: true });
    const named = await fs.lstat(directory, { bigint: true });
    if (
      !actual.isDirectory() ||
      !named.isDirectory() ||
      actual.dev !== BigInt(expected[0]) ||
      actual.ino !== BigInt(expected[1]) ||
      actual.dev !== named.dev ||
      actual.ino !== named.ino ||
      actual.uid !== BigInt(process.getuid!()) ||
      (actual.mode & BigInt(privateMode ? 0o077 : 0o022)) !== 0n
    )
      throw new Error("UPDATE_REPAIR_PHYSICAL_PAIR_CHANGED");
  } finally {
    await fd.close();
  }
}
export async function privateDirectory(directory: string): Promise<void> {
  // Electron has already created its profile. Refuse redirected parents before
  // creating any updater state, rather than recursively traversing an alias.
  await canonicalOwnedDirectory(path.dirname(directory), false);
  try {
    await fs.mkdir(directory, { mode: 0o700 });
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
  }
  await canonicalOwnedDirectory(directory, true);
}
export async function readRecord(
  file: string,
  privateMode = true,
  observeDigest?: (digest: string) => void,
  maximumBytes = MAX_RECORD_BYTES,
  observeBytes?: (bytes: Buffer) => void,
): Promise<unknown | null> {
  let before;
  let value: unknown;
  let digest: string;
  let observedBytes: Buffer | undefined;
  try {
    before = await fs.lstat(file);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return null;
    throw error;
  }
  if (
    !before.isFile() ||
    before.isSymbolicLink() ||
    before.nlink !== 1 ||
    before.uid !== process.getuid?.() ||
    (before.mode & (privateMode ? 0o077 : 0o022)) !== 0 ||
    before.size > maximumBytes
  )
    throw new Error("UPDATE_RECORD_INVALID");
  const fd = await fs.open(
    file,
    constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
  );
  try {
    const opened = await fd.stat();
    if (
      !opened.isFile() ||
      opened.dev !== before.dev ||
      opened.ino !== before.ino
    )
      throw new Error("UPDATE_RECORD_CHANGED");
    const buffer = Buffer.alloc(maximumBytes + 1);
    let bytesRead = 0;
    while (bytesRead < buffer.length) {
      const chunk = await fd.read(
        buffer,
        bytesRead,
        buffer.length - bytesRead,
        bytesRead,
      );
      if (chunk.bytesRead === 0) break;
      bytesRead += chunk.bytesRead;
    }
    const after = await fd.stat();
    if (
      bytesRead !== before.size ||
      after.size !== before.size ||
      after.mtimeMs !== before.mtimeMs ||
      after.ctimeMs !== before.ctimeMs
    )
      throw new Error("UPDATE_RECORD_CHANGED");
    const bytes = buffer.subarray(0, bytesRead);
    value = parseStrictJson(bytes);
    digest = createHash("sha256").update(bytes).digest("hex");
    if (observeBytes) observedBytes = Buffer.from(bytes);
  } finally {
    await fd.close();
  }
  const named = await fs.lstat(file);
  if (
    named.dev !== before.dev ||
    named.ino !== before.ino ||
    named.size !== before.size ||
    named.mtimeMs !== before.mtimeMs ||
    named.ctimeMs !== before.ctimeMs ||
    named.mode !== before.mode ||
    named.uid !== before.uid ||
    named.nlink !== 1
  )
    throw new Error("UPDATE_RECORD_CHANGED");
  observeDigest?.(digest!);
  observeBytes?.(observedBytes!);
  return value;
}
// The one decoder for every update record, which is why every reader that
// authorizes a cleanup, an unlink or an admission decodes as strictly as the
// repair tool's `strict_json` (fatal UTF-8, no repeated key). Invalid UTF-8
// would decode to U+FFFD and a repeated key would let the last one win. A
// leading byte-order mark is kept by the decoder (`ignoreBOM`) and refused, as
// Python's `json.loads` refuses it. A top-level JSON null is refused too: every
// writer emits an object, and a present file that reads as `null` would be
// indistinguishable from an absent one, which `readRecord` reports as `null`.
// Any of these, and any JSON syntax error (truncation, trailing bytes, an empty
// file), makes a present record invalid. Writers (JSON.stringify, the
// repair tool, the Go helpers) never produce one, so this only refuses damaged
// or forged bytes.
function parseStrictJson(bytes: Buffer): unknown {
  let text: string;
  try {
    text = new TextDecoder("utf-8", { fatal: true, ignoreBOM: true }).decode(
      bytes,
    );
  } catch {
    throw new Error("UPDATE_RECORD_INVALID");
  }
  if (text.charCodeAt(0) === 0xfeff) throw new Error("UPDATE_RECORD_INVALID");
  let value: unknown;
  try {
    value = JSON.parse(text) as unknown;
  } catch {
    // Truncated or garbled JSON, trailing bytes and an empty file are damage to
    // a present record like any other, not an unclassified parse error.
    throw new Error("UPDATE_RECORD_INVALID");
  }
  if (value === null || hasDuplicateKeys(text))
    throw new Error("UPDATE_RECORD_INVALID");
  return value;
}
// The restore intent is the recovery fence, so presence is not the value the
// reader returns: readRecord yields null both for a missing file and for a
// present file holding JSON null. Only a verified absence (ENOENT) is "no
// restore pending"; a present record that is not an intent is invalid.
export async function readRestoreIntent(
  file: string,
  read: typeof readRecord,
  absent: (file: string) => Promise<boolean>,
): Promise<z.infer<typeof RestoreIntent> | null> {
  const raw = await readPresentRecord(file, read, absent);
  if (raw === null) return null;
  const parsed = RestoreIntent.safeParse(raw);
  if (!parsed.success) throw new Error("UPDATE_RECORD_INVALID");
  return parsed.data;
}
// The cleanup marker fences updates while a verifier extraction may be on disk,
// so it needs the same presence rule as the restore intent (only a verified
// absence is "no marker"; JSON null is present and invalid) on top of the
// strict decoding every record gets. A NUL or other control character in a
// path field is invalid as well; that is stricter than the repair tool, which
// refuses NUL and backslash but accepts the other control characters. Beyond that its content is returned unjudged:
// only the engine settles a marker.
export async function readCleanupMarker(
  file: string,
  read: typeof readRecord,
  absent: (file: string) => Promise<boolean>,
): Promise<unknown | null> {
  const value = await readPresentRecord(file, read, absent);
  if (
    typeof value === "object" &&
    value !== null &&
    !Array.isArray(value) &&
    (["handle", "operationRoot"] as const).some((field) => {
      const item = (value as Record<string, unknown>)[field];
      return typeof item === "string" && CONTROL.test(item);
    })
  )
    throw new Error("UPDATE_RECORD_INVALID");
  return value;
}
const CONTROL = /[\u0000-\u001f\u007f]/u;
// `text` already parsed as JSON, so this only walks its structure: it keeps one
// key set per open object and decodes each key through JSON.parse so that
// escaped spellings of the same key collide.
function hasDuplicateKeys(text: string): boolean {
  type Frame = { keys: Set<string> | null; expectKey: boolean };
  const stack: Frame[] = [];
  let index = 0;
  while (index < text.length) {
    const char = text[index]!;
    if (char === "{") stack.push({ keys: new Set(), expectKey: true });
    else if (char === "[") stack.push({ keys: null, expectKey: false });
    else if (char === "}" || char === "]") stack.pop();
    else if (char === ",") {
      const top = stack[stack.length - 1];
      if (top?.keys) top.expectKey = true;
    } else if (char === '"') {
      let end = index + 1;
      while (text[end] !== '"') end += text[end] === "\\" ? 2 : 1;
      const top = stack[stack.length - 1];
      if (top?.keys && top.expectKey) {
        const key = JSON.parse(text.slice(index, end + 1)) as string;
        if (top.keys.has(key)) return true;
        top.keys.add(key);
        top.expectKey = false;
      }
      index = end;
    }
    index += 1;
  }
  return false;
}
// The retained-download records are fences too: download-pending.json says a
// download may have left a stage behind, and ready.json says an archive is
// retained for install. Both need the presence rule above, so a present file
// holding JSON null is never read as "no download" or "nothing prepared". They
// decode as strictly as every record (`readRecord` refuses invalid UTF-8 and a
// repeated key), so every present-but-invalid reader agrees. The content is not
// judged here; the caller parses it with its own schema.
export async function readDownloadPending(
  file: string,
  read: typeof readRecord,
  absent: (file: string) => Promise<boolean>,
): Promise<unknown | null> {
  return readPresentRecord(file, read, absent);
}
export async function readReadyRecord(
  file: string,
  read: typeof readRecord,
  absent: (file: string) => Promise<boolean>,
): Promise<unknown | null> {
  return readPresentRecord(file, read, absent);
}
// Null means a verified absence (ENOENT) and nothing else. A present record
// that cannot be read or parsed, or that holds JSON null, is invalid evidence,
// not a generic startup failure. Errors that already carry an update code keep
// it.
async function readPresentRecord(
  file: string,
  read: typeof readRecord,
  absent: (file: string) => Promise<boolean>,
): Promise<unknown | null> {
  let raw: unknown;
  try {
    raw = await read(file);
  } catch (error) {
    throw error instanceof Error && /^UPDATE_[A-Z_]+$/u.test(error.message)
      ? error
      : new Error("UPDATE_RECORD_INVALID");
  }
  if (raw === null) {
    if (await absent(file)) return null;
    throw new Error("UPDATE_RECORD_INVALID");
  }
  return raw;
}
/** A write found no room: the disk or the user's quota is used up. */
export function diskFull(error: unknown): boolean {
  const code = (error as NodeJS.ErrnoException | null)?.code;
  return code === "ENOSPC" || code === "EDQUOT";
}

/** A record as `writeRecord` leaves it. */
export const recordBytes = (value: unknown) => `${JSON.stringify(value)}\n`;

export async function writeRecord(
  file: string,
  value: unknown,
  beforeEffect: () => void = () => undefined,
  expectedDigest?: string,
  publish?: (temporary: string) => Promise<void>,
): Promise<void> {
  const bytes = recordBytes(value);
  if (Buffer.byteLength(bytes) > MAX_RECORD_BYTES)
    throw new Error("UPDATE_RECORD_OVERSIZED");
  const temporary = `${file}.${randomBytes(12).toString("hex")}`;
  beforeEffect();
  const fd = await fs.open(temporary, "wx", 0o600);
  let handedOff = false;
  try {
    try {
      beforeEffect();
      await fd.writeFile(bytes);
      beforeEffect();
      await fd.sync();
    } finally {
      await fd.close();
    }
    beforeEffect();
    if (expectedDigest !== undefined) {
      // The profile owner serializes writers. Check the original bytes again
      // after syncing the temporary file, just before replacing the name.
      let observed: string | null = null;
      await readRecord(file, true, (digest) => {
        observed = digest;
      });
      if (observed !== expectedDigest)
        throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
      beforeEffect();
    }
    if (publish) {
      handedOff = true;
      await publish(temporary);
    } else await fs.rename(temporary, file);
  } catch (error) {
    // Once Go owns publication, a lost reply may hide a completed rename.
    if (handedOff) throw error;
    // Not renamed: the name is this call's own and nobody reads it, and on a
    // full disk what it holds is room the next attempt needs.
    await fs.unlink(temporary).catch(() => undefined);
    throw error;
  }
  beforeEffect();
  const parent = await fs.open(
    path.dirname(file),
    constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
  );
  try {
    beforeEffect();
    await parent.sync();
    beforeEffect();
  } finally {
    await parent.close();
  }
}
