import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { captureInstalledExecutionSnapshot } from "./execution";
import { treeDigest } from "../../../src/pkg/artifact-tree-digest/digest";

// Real disposable filesystem and a tiny shell canary, not an installed Electron
// image, another account, a production profile or native update acceptance.
let root: string;
let app: string;
let parent: string;
let executable: string;
let digest: string;
let copy: ReturnType<
  typeof vi.fn<(source: string, destination: string) => Promise<void>>
>;
const capture = () =>
  captureInstalledExecutionSnapshot({
    sourceApp: app,
    sourceExecutable: executable,
    privateParent: parent,
    expectedDigest: digest,
    copyApp: copy,
    physicalFiles: fs,
  });
beforeEach(async () => {
  root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-execution-image-")),
  );
  app = path.join(root, "public/Farol.app");
  parent = path.join(root, "private");
  executable = path.join(app, "Contents/MacOS/runtime");
  // Explicit modes: the capture refuses a group-writable bundle, and a umask of
  // 002 would otherwise make one.
  await fs.mkdir(path.dirname(executable), { recursive: true, mode: 0o755 });
  await fs.mkdir(path.join(app, "Contents/Resources/app"), {
    recursive: true,
    mode: 0o755,
  });
  await fs.mkdir(parent, { mode: 0o700 });
  await fs.writeFile(
    executable,
    '#!/bin/sh\ncat "$(dirname "$0")/../Resources/app/payload"\n',
    { mode: 0o755 },
  );
  await fs.writeFile(
    path.join(app, "Contents/Resources/app/payload"),
    "accepted",
  );
  digest = await treeDigest(app);
  copy = vi.fn((source: string, destination: string) =>
    fs.cp(source, destination, {
      recursive: true,
      force: false,
      errorOnExist: true,
      verbatimSymlinks: true,
    }),
  );
});
afterEach(async () => {
  vi.restoreAllMocks();
  await fs.rm(root, { recursive: true, force: true });
});

describe("authenticated private installed execution image", () => {
  it("executes accepted private bytes even after the public script changes", async () => {
    const image = await capture();
    expect(image.digest).toBe(digest);
    expect(image.executable).toContain(parent + "/installed-execution/");
    await fs.writeFile(
      path.join(app, "Contents/Resources/app/payload"),
      "substituted",
    );
    await image.recheck();
    const { stdout } = await promisify(execFile)(image.executable, [], {
      env: { PATH: "/usr/bin:/bin" },
    });
    expect(stdout).toBe("accepted");
  });
  it("syncs copied data and containing directories before cache publication", async () => {
    let copied = "";
    const synced = new Set<string>();
    const open = fs.open.bind(fs);
    const rename = fs.rename.bind(fs);
    copy.mockImplementationOnce(async (source, destination) => {
      copied = destination;
      await fs.cp(source, destination, {
        recursive: true,
        verbatimSymlinks: true,
      });
    });
    vi.spyOn(fs, "open").mockImplementation(async (...args) => {
      const handle = await open(...args);
      const sync = handle.sync.bind(handle);
      handle.sync = async () => {
        await sync();
        synced.add(String(args[0]));
      };
      return handle;
    });
    vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
      if (String(from).includes("/.capture-")) {
        for (const file of [
          "Contents/MacOS/runtime",
          "Contents/Resources/app/payload",
          "Contents/MacOS",
          "Contents/Resources/app",
          "Contents/Resources",
          "Contents",
          "",
        ]) {
          expect(synced.has(path.join(copied, file))).toBe(true);
        }
        expect(synced.has(path.dirname(copied))).toBe(true);
      }
      await rename(from, to);
    });
    await capture();
  });
  it.each(["Contents/Resources/app/payload", "Contents/Resources/app"])(
    "retains an unpublished capture when syncing %s fails",
    async (failed) => {
      let copied = "";
      const open = fs.open.bind(fs);
      copy.mockImplementationOnce(async (source, destination) => {
        copied = destination;
        await fs.cp(source, destination, {
          recursive: true,
          verbatimSymlinks: true,
        });
      });
      vi.spyOn(fs, "open").mockImplementation(async (...args) => {
        const handle = await open(...args);
        if (copied && String(args[0]) === path.join(copied, failed)) {
          handle.sync = async () => {
            throw Object.assign(new Error("sync failed"), { code: "EIO" });
          };
        }
        return handle;
      });
      await expect(capture()).rejects.toMatchObject({ code: "EIO" });
      await expect(
        fs.lstat(path.join(parent, "installed-execution", digest)),
      ).rejects.toMatchObject({ code: "ENOENT" });
      expect(
        (await fs.readdir(path.join(parent, "installed-execution"))).filter(
          (name) => name.startsWith(".capture-"),
        ),
      ).toHaveLength(1);
      expect(await treeDigest(app)).toBe(digest);
    },
  );
  it("removes on a later launch what a full disk left of a capture", async () => {
    const captures = path.join(parent, "installed-execution");
    copy.mockImplementationOnce(async (_source, destination) => {
      await fs.mkdir(destination);
      await fs.writeFile(path.join(destination, "partial"), "half");
      throw Object.assign(new Error("disk full"), { code: "ENOSPC" });
    });
    await expect(capture()).rejects.toMatchObject({ code: "ENOSPC" });
    const [left] = await fs.readdir(captures);
    expect(left).toMatch(new RegExp(`^\\.capture-${process.pid}-`, "u"));
    // As a later launch finds it: the process it names is gone.
    const dead = 4_000_001;
    const id = left!.slice(`.capture-${process.pid}-`.length);
    await fs.rename(
      path.join(captures, left!),
      path.join(captures, `.capture-${dead}-${id}`),
    );
    const kill = process.kill.bind(process);
    vi.spyOn(process, "kill").mockImplementation((pid, signal) => {
      if (pid === dead)
        throw Object.assign(new Error("no process"), { code: "ESRCH" });
      return kill(pid, signal);
    });
    await capture();
    expect(await fs.readdir(captures)).toEqual([digest]);
    // A completed cache does not keep a later leftover either.
    await fs.mkdir(path.join(captures, `.capture-${dead}-${id}`), {
      mode: 0o700,
    });
    await capture();
    expect(await fs.readdir(captures)).toEqual([digest]);
    expect(copy).toHaveBeenCalledTimes(2);
  });
  it("keeps every capture it cannot prove unused and its own", async () => {
    const captures = path.join(parent, "installed-execution");
    await fs.mkdir(captures, { mode: 0o700 });
    const outside = path.join(root, "unrelated-directory");
    await fs.mkdir(outside, { mode: 0o700 });
    await fs.writeFile(path.join(outside, "canary"), "unchanged");
    const dead = 4_000_001;
    const other = 4_000_002;
    const id = "11111111-1111-4111-8111-111111111111";
    const kept = [
      `.capture-${process.pid}-${id}`,
      `.capture-${process.ppid}-${id}`,
      `.capture-${other}-${id}`,
      // An earlier version named no process, so nothing can prove it unused.
      `.capture-${id}`,
    ];
    for (const name of kept)
      await fs.mkdir(path.join(captures, name), { mode: 0o700 });
    const open = `.capture-${dead}-22222222-2222-4222-8222-222222222222`;
    await fs.mkdir(path.join(captures, open), { mode: 0o755 });
    const link = `.capture-${dead}-${id}`;
    await fs.symlink(outside, path.join(captures, link));
    const kill = process.kill.bind(process);
    vi.spyOn(process, "kill").mockImplementation((pid, signal) => {
      if (pid === dead)
        throw Object.assign(new Error("no process"), { code: "ESRCH" });
      if (pid === other)
        throw Object.assign(new Error("not ours"), { code: "EPERM" });
      return kill(pid, signal);
    });
    await capture();
    expect((await fs.readdir(captures)).sort()).toEqual(
      [...kept, open, link, digest].sort(),
    );
    expect(await fs.readFile(path.join(outside, "canary"), "utf8")).toBe(
      "unchanged",
    );
  });
  it("reuses only a fully authenticated private image", async () => {
    const first = await capture();
    const second = await capture();
    expect(second.executable).toBe(first.executable);
    expect(copy).toHaveBeenCalledTimes(1);
    await second.recheck();
  });
  it.each(["Contents/MacOS/runtime", "Contents/Resources/app/payload"])(
    "rejects changed public %s before copying or executing it",
    async (file) => {
      await fs.appendFile(path.join(app, file), "hostile");
      await expect(capture()).rejects.toThrow(
        "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
      );
      expect(copy).not.toHaveBeenCalled();
    },
  );
  it("rejects displacement during capture and retains the failed capture", async () => {
    copy.mockImplementationOnce(async (source: string, destination: string) => {
      await fs.cp(source, destination, { recursive: true });
      await fs.rename(source, source + ".displaced");
      await fs.cp(source + ".displaced", source, { recursive: true });
    });
    await expect(capture()).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
    expect(
      (await fs.readdir(path.join(parent, "installed-execution"))).some(
        (name) => name.startsWith(".capture-"),
      ),
    ).toBe(true);
  });
  it("refuses a transiently copied root symlink without changing its target", async () => {
    const outside = path.join(root, "unrelated-directory");
    await fs.mkdir(outside, { mode: 0o755 });
    await fs.writeFile(path.join(outside, "canary"), "unchanged");
    const before = await fs.lstat(outside, { bigint: true });
    let copied = "";
    copy.mockImplementationOnce(async (source: string, destination: string) => {
      const retained = source + ".retained";
      await fs.rename(source, retained);
      await fs.symlink(outside, source);
      try {
        await fs.cp(source, destination, {
          recursive: true,
          verbatimSymlinks: true,
        });
        copied = destination;
      } finally {
        await fs.unlink(source);
        await fs.rename(retained, source);
      }
    });
    await expect(capture()).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
    expect((await fs.lstat(copied)).isSymbolicLink()).toBe(true);
    expect(await fs.readlink(copied)).toBe(outside);
    const after = await fs.lstat(outside, { bigint: true });
    expect(after.mode).toBe(before.mode);
    expect(after.ctimeNs).toBe(before.ctimeNs);
    expect(await fs.readFile(path.join(outside, "canary"), "utf8")).toBe(
      "unchanged",
    );
    expect(await treeDigest(app)).toBe(digest);
  });
  it("rejects copying different bytes even when the source stays unchanged", async () => {
    copy.mockImplementationOnce(async (source: string, destination: string) => {
      await fs.cp(source, destination, { recursive: true });
      await fs.writeFile(
        path.join(destination, "Contents/Resources/app/payload"),
        "hostile",
      );
    });
    await expect(capture()).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
  });
  it("rejects a modified private image and never overwrites it", async () => {
    const image = await capture();
    await fs.writeFile(path.join(image.directory, "payload"), "hostile");
    await expect(image.recheck()).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
    await expect(capture()).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
    expect(copy).toHaveBeenCalledTimes(1);
  });
  it("keeps accepted execution available after the public bundle is replaced", async () => {
    const image = await capture();
    await fs.rename(app, app + ".displaced");
    await fs.cp(app + ".displaced", app, { recursive: true });
    await fs.writeFile(
      path.join(app, "Contents/Resources/app/payload"),
      "replacement",
    );
    await image.recheck();
    const { stdout } = await promisify(execFile)(image.executable, [], {
      env: { PATH: "/usr/bin:/bin" },
    });
    expect(stdout).toBe("accepted");
    await expect(capture()).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
    expect(copy).toHaveBeenCalledTimes(1);
  });
  it("keeps accepted execution available after the public bundle is removed", async () => {
    const image = await capture();
    await fs.rename(app, app + ".displaced");
    await image.recheck();
    const { stdout } = await promisify(execFile)(image.executable, [], {
      env: { PATH: "/usr/bin:/bin" },
    });
    expect(stdout).toBe("accepted");
    expect(copy).toHaveBeenCalledTimes(1);
  });
  it("still refuses displacement of the private parent after capture", async () => {
    const image = await capture();
    await fs.rename(parent, parent + ".displaced");
    await fs.cp(parent + ".displaced", parent, { recursive: true });
    await expect(image.recheck()).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
  });
  it("refuses a missing or aliased executable before creating a cache", async () => {
    await fs.rename(executable, executable + ".real");
    await expect(capture()).rejects.toMatchObject({ code: "ENOENT" });
    await fs.symlink("runtime.real", executable);
    await expect(capture()).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
    expect(copy).not.toHaveBeenCalled();
  });
  it("refuses an existing incomplete cache rather than adopting or deleting it", async () => {
    await fs.mkdir(path.join(parent, "installed-execution", digest), {
      recursive: true,
      mode: 0o700,
    });
    await expect(capture()).rejects.toThrow();
    expect(copy).not.toHaveBeenCalled();
  });
  it("rejects a source alias, an outside executable and a public private-parent", async () => {
    const alias = path.join(root, "alias.app");
    await fs.symlink(app, alias);
    await expect(
      captureInstalledExecutionSnapshot({
        sourceApp: alias,
        sourceExecutable: executable,
        privateParent: parent,
        expectedDigest: digest,
        copyApp: copy,
      }),
    ).rejects.toThrow("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    await expect(
      captureInstalledExecutionSnapshot({
        sourceApp: app,
        sourceExecutable: path.join(root, "outside"),
        privateParent: parent,
        expectedDigest: digest,
        copyApp: copy,
      }),
    ).rejects.toThrow("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    await fs.chmod(parent, 0o755);
    await expect(capture()).rejects.toThrow(
      "UPDATE_EXECUTION_RESOURCES_UNCONFIRMED",
    );
    expect(copy).not.toHaveBeenCalled();
  });
});
