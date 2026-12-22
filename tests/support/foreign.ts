import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";

// A workspace root another user owns, for a case that expects the helper to
// refuse it. Such a case asks for writes, so the root must stay harmless if the
// refusal were missing. Root can write anywhere and owns the system folders:
// it gets a disposable folder handed to another uid. Anyone else gets a system
// folder shown to be another user's and closed to group and others. Nothing is
// returned unless that holds.

// nobody, by convention; only its difference from the executing uid matters.
const OTHER_UID = 65_534;

export type ForeignHost = Readonly<{
  uid: number | undefined;
  systemDirectory: string;
  temporaryDirectory: string;
  lstat(
    directory: string,
  ): Promise<Readonly<{ uid: number; mode: number; isDirectory(): boolean }>>;
  chown(directory: string, uid: number, gid: number): Promise<void>;
}>;

const executingHost = (): ForeignHost => ({
  uid: process.geteuid?.(),
  systemDirectory: process.platform === "darwin" ? "/Library" : "/usr",
  temporaryDirectory: os.tmpdir(),
  lstat: (directory) => fs.lstat(directory),
  chown: (directory, uid, gid) => fs.chown(directory, uid, gid),
});

const unproven = () => new Error("FOREIGN_ROOT_UNPROVEN");

export async function foreignRoot(
  host: ForeignHost = executingHost(),
): Promise<Readonly<{ root: string; dispose(): Promise<void> }>> {
  const { uid } = host;
  if (uid === undefined) throw unproven();
  if (uid !== 0) {
    const found = await host.lstat(host.systemDirectory);
    if (!found.isDirectory() || found.uid === uid || found.mode & 0o022)
      throw unproven();
    return { root: host.systemDirectory, dispose: async () => {} };
  }
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(host.temporaryDirectory, "farol-foreign-")),
  );
  const dispose = () => fs.rm(root, { recursive: true, force: true });
  try {
    await host.chown(root, OTHER_UID, OTHER_UID);
    const found = await host.lstat(root);
    if (!found.isDirectory() || found.uid === uid) throw unproven();
  } catch (error) {
    await dispose();
    throw error;
  }
  return { root, dispose };
}
