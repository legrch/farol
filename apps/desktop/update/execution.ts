import { constants, type BigIntStats } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { randomUUID } from "node:crypto";
import { treeDigest } from "../../../src/pkg/artifact-tree-digest/digest";

export interface InstalledExecutionSnapshot {
  readonly app: string;
  readonly directory: string;
  readonly executable: string;
  readonly digest: string;
  recheck(): Promise<void>;
}
const refuse = (): never => {
  throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
};
// A capture names the process that makes it: `.capture-<pid>-<uuid>`.
const CAPTURE = /^\.capture-([1-9][0-9]{0,9})-[a-f0-9-]{36}$/u;
/** True only when the named process has certainly ended. */
function ended(pid: number): boolean {
  if (pid === process.pid) return false;
  try {
    process.kill(pid, 0);
    return false;
  } catch (error) {
    return (error as NodeJS.ErrnoException).code === "ESRCH";
  }
}
function same(a: BigIntStats, b: BigIntStats): boolean {
  // Creating our own child directories legitimately changes a directory's
  // link count. A regular executable still binds its single-link identity.
  const keys = ["dev", "ino", "mode", "uid", "gid"];
  if (!a.isDirectory()) keys.push("nlink");
  return keys.every(
    (key) => a[key as keyof BigIntStats] === b[key as keyof BigIntStats],
  );
}

// This authenticates host executable resources. It owns no update, Computer,
// grant, admission, profile migration or provider policy. Expectations come from
// the accepted baseline, never the directory being measured or a cache receipt.
export async function captureInstalledExecutionSnapshot(
  input: Readonly<{
    sourceApp: string;
    sourceExecutable: string;
    privateParent: string;
    expectedDigest: string;
    copyApp(source: string, destination: string): Promise<void>;
    physicalFiles?: typeof fs;
  }>,
): Promise<InstalledExecutionSnapshot> {
  const files = input.physicalFiles ?? fs;
  const uid = process.geteuid?.();
  if (
    uid === undefined ||
    !/^[a-f0-9]{64}$/u.test(input.expectedDigest) ||
    ![input.sourceApp, input.sourceExecutable, input.privateParent].every(
      (value) => path.isAbsolute(value) && path.resolve(value) === value,
    )
  )
    refuse();
  const relativeExecutable = path.relative(
    input.sourceApp,
    input.sourceExecutable,
  );
  if (
    relativeExecutable === "" ||
    path.isAbsolute(relativeExecutable) ||
    relativeExecutable === ".." ||
    relativeExecutable.startsWith(`..${path.sep}`)
  )
    refuse();
  const directory = async (name: string, privateMode: boolean) => {
    const info = await files.lstat(name, { bigint: true });
    if (
      !info.isDirectory() ||
      info.isSymbolicLink() ||
      info.uid !== BigInt(uid!) ||
      (info.mode & (privateMode ? 0o077n : 0o022n)) !== 0n ||
      (await files.realpath(name)) !== name
    )
      refuse();
    return info;
  };
  // A private leaf is insufficient if another account can replace an ancestor.
  for (let name = input.privateParent; ; name = path.dirname(name)) {
    const info = await files.lstat(name, { bigint: true });
    if (
      !info.isDirectory() ||
      info.isSymbolicLink() ||
      ![0n, BigInt(uid!)].includes(info.uid) ||
      ((info.mode & 0o022n) !== 0n &&
        !(info.uid === 0n && (info.mode & 0o1000n) !== 0n)) ||
      (await files.realpath(name)) !== name
    )
      refuse();
    if (name === path.dirname(name)) break;
  }
  const regularExecutable = async (name: string) => {
    const info = await files.lstat(name, { bigint: true });
    if (
      !info.isFile() ||
      info.isSymbolicLink() ||
      info.uid !== BigInt(uid!) ||
      info.nlink !== 1n ||
      (info.mode & 0o022n) !== 0n ||
      (info.mode & 0o111n) === 0n ||
      (await files.realpath(name)) !== name
    )
      refuse();
    return info;
  };
  const source = await directory(input.sourceApp, false);
  const sourceExecutable = await regularExecutable(input.sourceExecutable);
  const parent = await directory(input.privateParent, true);
  const parentStable = async () => {
    if (!same(parent, await directory(input.privateParent, true))) refuse();
  };
  const sourceStable = async () => {
    await parentStable();
    if (
      !same(source, await directory(input.sourceApp, false)) ||
      !same(sourceExecutable, await regularExecutable(input.sourceExecutable))
    )
      refuse();
  };
  // The expected image is selected independently by the trusted update owner.
  // Reading/copying bytes never invokes anything in the publicly writable slot.
  await sourceStable();
  if ((await treeDigest(input.sourceApp, files)) !== input.expectedDigest)
    refuse();
  await sourceStable();
  const root = path.join(input.privateParent, "installed-execution");
  try {
    await files.mkdir(root, { mode: 0o700 });
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
  }
  const rootIdentity = await directory(root, true);
  // A capture is published only by the call that made it. Once the process it
  // names has ended nobody will use it, and a full disk leaves one per launch.
  // Removal is best effort: a leftover never fails a capture.
  for (const name of await files.readdir(root)) {
    const maker = CAPTURE.exec(name)?.[1];
    if (!maker || !ended(Number(maker))) continue;
    const leftover = path.join(root, name);
    try {
      await directory(leftover, true);
      await files.rm(leftover, { recursive: true, force: true });
    } catch {
      // Not ours to remove, or an orphaned copier is still writing into it.
    }
  }
  const cache = path.join(root, input.expectedDigest);
  const app = path.join(cache, "Farol.app");
  const candidate = async () => {
    const cacheIdentity = await directory(cache, true);
    const appIdentity = await directory(app, true);
    if ((await treeDigest(app, files)) !== input.expectedDigest) refuse();
    if (
      !same(cacheIdentity, await directory(cache, true)) ||
      !same(appIdentity, await directory(app, true)) ||
      !same(rootIdentity, await directory(root, true))
    )
      refuse();
    return { cacheIdentity, appIdentity };
  };
  let existing = false;
  try {
    await files.lstat(cache);
    existing = true;
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
  }
  if (!existing) {
    const temporary = path.join(
      root,
      `.capture-${process.pid}-${randomUUID()}`,
    );
    await files.mkdir(temporary, { mode: 0o700 });
    const temporaryIdentity = await directory(temporary, true);
    // A failed or unknown capture is never adopted. It stays while this process
    // lives; a later launch removes it.
    const copied = path.join(temporary, "Farol.app");
    await input.copyApp(input.sourceApp, copied);
    await sourceStable();
    if (!same(temporaryIdentity, await directory(temporary, true))) refuse();
    // A public source can briefly become a symlink during cp and be restored
    // before sourceStable. Never chmod a copied pathname before qualifying it.
    const copiedIdentity = await directory(copied, false);
    const copiedHandle = await files.open(
      copied,
      constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
    );
    try {
      if (!same(copiedIdentity, await copiedHandle.stat({ bigint: true })))
        refuse();
      await copiedHandle.chmod(0o700);
      if (
        !same(
          await copiedHandle.stat({ bigint: true }),
          await directory(copied, true),
        )
      )
        refuse();
    } finally {
      await copiedHandle.close();
    }
    // Persist copied data and directory entries before publishing the cache.
    // Symlink bytes belong to their containing directory; never follow them.
    const syncCopiedTree = async (name: string): Promise<void> => {
      const before = await files.lstat(name, { bigint: true });
      if (before.isSymbolicLink()) return;
      if (
        before.uid !== BigInt(uid!) ||
        (!before.isDirectory() && !before.isFile())
      )
        refuse();
      const handle = await files.open(
        name,
        constants.O_RDONLY |
          constants.O_NOFOLLOW |
          constants.O_NONBLOCK |
          (before.isDirectory() ? constants.O_DIRECTORY : 0),
      );
      try {
        if (!same(before, await handle.stat({ bigint: true }))) refuse();
        if (before.isDirectory()) {
          for (const entry of await files.readdir(name)) {
            await syncCopiedTree(path.join(name, entry));
          }
        }
        await handle.sync();
        if (
          !same(before, await handle.stat({ bigint: true })) ||
          !same(before, await files.lstat(name, { bigint: true }))
        )
          refuse();
      } finally {
        await handle.close();
      }
    };
    await syncCopiedTree(copied);
    const temporaryHandle = await files.open(
      temporary,
      constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
    );
    try {
      if (
        !same(temporaryIdentity, await temporaryHandle.stat({ bigint: true }))
      )
        refuse();
      await temporaryHandle.sync();
      if (!same(temporaryIdentity, await directory(temporary, true))) refuse();
    } finally {
      await temporaryHandle.close();
    }
    if ((await treeDigest(copied, files)) !== input.expectedDigest) refuse();
    await sourceStable();
    if (!same(rootIdentity, await directory(root, true))) refuse();
    // Publication is attempted once. A concurrent nonempty completed cache is
    // only reusable after its full independently expected image is qualified.
    try {
      await files.rename(temporary, cache);
    } catch (error) {
      if (
        !["EEXIST", "ENOTEMPTY"].includes(
          (error as NodeJS.ErrnoException).code ?? "",
        )
      )
        throw error;
    }
    const handle = await files.open(
      root,
      constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
    );
    try {
      await handle.sync();
    } finally {
      await handle.close();
    }
  }
  const pinned = await candidate();
  await sourceStable();
  const executable = path.join(app, relativeExecutable);
  const executableInfo = await regularExecutable(executable);
  return Object.freeze({
    app,
    directory: path.join(app, "Contents/Resources/app"),
    executable,
    digest: input.expectedDigest,
    recheck: async () => {
      // Capture authenticates the public source once. This lifetime belongs
      // to the accepted private image; updater admission checks its own source.
      await parentStable();
      const current = await candidate();
      await parentStable();
      if (
        !same(pinned.cacheIdentity, current.cacheIdentity) ||
        !same(pinned.appIdentity, current.appIdentity) ||
        !same(executableInfo, await regularExecutable(executable))
      )
        refuse();
    },
  });
}
