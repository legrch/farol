import { constants } from "node:fs";
import fs from "node:fs/promises";

// Bounded reads of the owner's private host state: a file or directory that
// another user could have written, or that moves while it is read, is refused.
export const FLAGS =
  constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK;
export type Snapshot = Readonly<{
  bytes: Buffer;
  device: number;
  inode: number;
}>;

export async function snapshot(
  file: string,
  maximum: number,
): Promise<Snapshot> {
  const f = await fs.open(file, FLAGS);
  try {
    const a = await f.stat();
    if (
      !a.isFile() ||
      a.nlink !== 1 ||
      a.uid !== process.geteuid?.() ||
      (a.mode & 0o777) !== 0o600 ||
      a.size > maximum
    )
      throw Error("EMPTY_CHAT_RECOVERY_FILE_UNSAFE");
    const bytes = Buffer.alloc(maximum + 1);
    const { bytesRead } = await f.read(bytes, 0, bytes.length, 0);
    const b = await f.stat();
    const n = await fs.lstat(file);
    if (
      bytesRead !== a.size ||
      b.size !== a.size ||
      b.mtimeMs !== a.mtimeMs ||
      b.ctimeMs !== a.ctimeMs ||
      n.dev !== a.dev ||
      n.ino !== a.ino
    )
      throw Error("EMPTY_CHAT_RECOVERY_STATE_CHANGED");
    return { bytes: bytes.subarray(0, bytesRead), device: a.dev, inode: a.ino };
  } finally {
    await f.close();
  }
}
export async function unchanged(
  file: string,
  original: Snapshot,
): Promise<void> {
  const current = await snapshot(file, original.bytes.length);
  if (
    current.device !== original.device ||
    current.inode !== original.inode ||
    !current.bytes.equals(original.bytes)
  )
    throw Error("EMPTY_CHAT_RECOVERY_STATE_CHANGED");
}

export async function privateRoot(
  directory: string,
): Promise<Readonly<{ dev: number; ino: number }>> {
  const s = await fs.lstat(directory);
  if (
    !s.isDirectory() ||
    s.isSymbolicLink() ||
    s.uid !== process.geteuid?.() ||
    (s.mode & 0o777) !== 0o700 ||
    (await fs.realpath(directory)) !== directory
  )
    throw Error("EMPTY_CHAT_RECOVERY_ROOT_UNSAFE");
  return { dev: s.dev, ino: s.ino };
}
