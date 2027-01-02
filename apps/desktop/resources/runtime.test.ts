import { afterEach, describe, expect, it, vi } from "vitest";
import fs from "node:fs/promises";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";
// @ts-expect-error The package producer is plain JavaScript without declarations.
import { treeDigest } from "../../../tooling/artifact-digest.mjs";
import { attestShellRuntime } from "./runtime.ts";
import type { QualificationObservation } from "./metrics";

type Fixture = Awaited<ReturnType<typeof fixture>>;
const roots: string[] = [];
afterEach(async () => {
  vi.restoreAllMocks();
  vi.doUnmock("node:fs/promises");
  vi.doUnmock("original-fs");
  vi.unstubAllGlobals();
  vi.resetModules();
  for (const root of roots.splice(0)) await fs.rm(root, { recursive: true });
});
async function fixture() {
  // Synthetic filesystem only: no executable, profile, issuer or child.
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(tmpdir(), "farol-runtime-fixture-")),
  );
  roots.push(root);
  const app = path.join(root, "Farol.app");
  const runtime = path.join(app, "Contents/Frameworks/Electron Runtime.app");
  const executable = path.join(runtime, "Contents/MacOS/Electron");
  const resource = path.join(runtime, "Contents/Resources/data");
  await fs.mkdir(path.dirname(executable), { recursive: true, mode: 0o755 });
  await fs.mkdir(path.dirname(resource), { recursive: true, mode: 0o755 });
  await fs.writeFile(executable, "synthetic executable bytes", { mode: 0o700 });
  await fs.writeFile(resource, "synthetic resource bytes", { mode: 0o600 });
  await fs.symlink("Contents/Resources", path.join(runtime, "Resources"));
  const { declaration } = JSON.parse(
    await fs.readFile(
      new URL("../../../tests/fixtures/shell-launch.json", import.meta.url),
      "utf8",
    ),
  );
  declaration.runtime.treeSHA256 = await treeDigest(runtime);
  return { root, app, runtime, executable, resource, declaration };
}
const run = (f: Fixture) =>
  attestShellRuntime(f.app, f.declaration, performance.now() + 10_000);
const refused = { state: "refused", code: "shell_runtime_unqualified" };
const expired = { state: "refused", code: "shell_runtime_deadline_expired" };

describe("Shell nested runtime qualification", () => {
  it("keeps the physical Electron builtin optional in a plain Node bundle", async () => {
    const result = await build({
      entryPoints: [fileURLToPath(new URL("./runtime.ts", import.meta.url))],
      bundle: true,
      platform: "node",
      format: "cjs",
      write: false,
      logLevel: "silent",
    });
    expect(result.outputFiles).toHaveLength(1);
    expect(result.outputFiles[0]!.text).toContain("original-fs");
  });
  it("attributes metadata and read delay without leaking paths or renewing the deadline", async () => {
    const f = await fixture();
    const expectedBytes =
      (await fs.stat(f.executable)).size + (await fs.stat(f.resource)).size;
    const original = fs.lstat.bind(fs);
    let now = 100;
    vi.spyOn(performance, "now").mockImplementation(() => now);
    vi.spyOn(fs, "lstat").mockImplementation(async (...args) => {
      const value = await original(...args);
      now += 2;
      return value;
    });
    const observations: QualificationObservation[] = [];
    await attestShellRuntime(f.app, f.declaration, 10_100, (v) =>
      observations.push(v),
    );
    const final = observations.at(-1)!;
    expect(final).toMatchObject({
      stage: "shell-runtime",
      result: "passed",
      files: 2,
      bytes: expectedBytes,
      deadlineMs: 10_100,
    });
    expect(final.statMs).toBeGreaterThan(0);
    expect(final.recheckMs).toBeGreaterThan(0);
    expect(JSON.stringify(observations)).not.toContain(f.app);
    expect(JSON.stringify(observations)).not.toContain(
      "Contents/MacOS/Electron",
    );
  });
  it("reports the spent phase with partial work and retains the deadline refusal", async () => {
    const f = await fixture();
    const original = fs.lstat.bind(fs);
    let now = 100;
    vi.spyOn(performance, "now").mockImplementation(() => now);
    vi.spyOn(fs, "lstat").mockImplementation(async (file, options) => {
      const value = await original(file, options);
      if (file === f.resource) now += 101;
      return value;
    });
    const observations: QualificationObservation[] = [];
    await expect(
      attestShellRuntime(f.app, f.declaration, 200, (v) =>
        observations.push(v),
      ),
    ).rejects.toMatchObject(expired);
    expect(observations.at(-1)).toMatchObject({
      result: "deadline-expired",
      deadlineMs: 200,
    });
    expect(observations.at(-1)!.statMs).toBeGreaterThanOrEqual(101);
  });
  it("uses physical archive bytes in an Electron host with virtualized fs", async () => {
    const f = await fixture();
    const archive = path.join(path.dirname(f.resource), "default_app.asar");
    await fs.rename(f.resource, archive);
    f.declaration.runtime.treeSHA256 = await treeDigest(f.runtime);
    const virtualRead = vi.fn(async () => {
      throw new Error("Synthetic ASAR virtualization, not a physical stat");
    });
    const loadOriginal = vi.fn(() => ({ promises: fs }));
    vi.doMock("node:fs/promises", () => ({
      default: { ...fs, lstat: virtualRead },
    }));
    vi.doMock("original-fs", loadOriginal);
    vi.stubGlobal(
      "process",
      new Proxy(process, {
        get(target, key, receiver) {
          if (key === "versions")
            return { ...target.versions, electron: "synthetic" };
          return Reflect.get(target, key, receiver);
        },
      }),
    );
    vi.resetModules();
    const native = await import("./runtime.ts");
    await expect(
      native.attestShellRuntime(
        f.app,
        f.declaration,
        performance.now() + 10_000,
      ),
    ).resolves.toMatchObject({ path: f.app });
    expect(loadOriginal).toHaveBeenCalledTimes(1);
    expect(virtualRead).not.toHaveBeenCalled();
  });

  it("does not fall back when Electron's physical filesystem is unavailable", async () => {
    const f = await fixture();
    const unavailable = new Error("synthetic physical filesystem unavailable");
    vi.doMock("original-fs", () => {
      throw unavailable;
    });
    vi.stubGlobal(
      "process",
      new Proxy(process, {
        get(target, key, receiver) {
          if (key === "versions")
            return { ...target.versions, electron: "synthetic" };
          return Reflect.get(target, key, receiver);
        },
      }),
    );
    vi.resetModules();
    const native = await import("./runtime.ts");
    await expect(
      native.attestShellRuntime(
        f.app,
        f.declaration,
        performance.now() + 10_000,
      ),
    ).rejects.toMatchObject(refused);
  });

  it("matches the existing package v2 digest and returns the original immutable app identity", async () => {
    const f = await fixture();
    const result = await run(f);
    const stat = await fs.lstat(f.app, { bigint: true });
    expect(result).toEqual({
      path: f.app,
      device: String(stat.dev),
      inode: String(stat.ino),
    });
    expect(Object.isFrozen(result)).toBe(true);
  });
  it("checks complete multi-megabyte files and rejects a changed trailing byte", async () => {
    const f = await fixture();
    const bytes = Buffer.alloc(3 * 1024 * 1024 + 17, 0x5a);
    await fs.writeFile(f.resource, bytes);
    f.declaration.runtime.treeSHA256 = await treeDigest(f.runtime);
    await expect(run(f)).resolves.toMatchObject({ path: f.app });
    const handle = await fs.open(f.resource, "r+");
    try {
      await handle.write(Buffer.from([0x00]), 0, 1, bytes.length - 1);
    } finally {
      await handle.close();
    }
    await expect(run(f)).rejects.toMatchObject(refused);
  });
  it.each<[string, (f: Fixture) => Promise<void>]>([
    ["changed bytes", async (f) => fs.writeFile(f.resource, "changed")],
    [
      "extra file",
      async (f) => fs.writeFile(path.join(f.runtime, "extra"), "extra"),
    ],
    ["missing file", async (f) => fs.unlink(f.resource)],
    ["writable file", async (f) => fs.chmod(f.resource, 0o666)],
    [
      "writable directory",
      async (f) => fs.chmod(path.dirname(f.resource), 0o777),
    ],
    ["changed mode", async (f) => fs.chmod(f.executable, 0o400)],
    [
      "external hardlink",
      async (f) => fs.link(f.resource, path.join(f.root, "alias")),
    ],
    [
      "oversize file",
      async (f) => fs.truncate(f.resource, 512 * 1024 * 1024 + 1),
    ],
    [
      "external symlink",
      async (f) => {
        await fs.unlink(path.join(f.runtime, "Resources"));
        await fs.symlink("../../../../", path.join(f.runtime, "Resources"));
      },
    ],
    [
      "dangling symlink",
      async (f) => fs.symlink("missing", path.join(f.runtime, "dangling")),
    ],
    [
      "redirected runtime",
      async (f) => {
        await fs.rename(f.runtime, path.join(f.root, "external-runtime"));
        await fs.symlink(path.join(f.root, "external-runtime"), f.runtime);
      },
    ],
  ])("refuses %s before returning a selection", async (_name, change) => {
    const f = await fixture();
    await change(f);
    await expect(run(f)).rejects.toMatchObject(refused);
  });
  it("rejects hardlinks even when the package digest itself is unchanged", async () => {
    const f = await fixture();
    await fs.link(f.resource, path.join(f.root, "alias"));
    expect(await treeDigest(f.runtime)).toBe(f.declaration.runtime.treeSHA256);
    await expect(run(f)).rejects.toMatchObject(refused);
  });
  it("detects a previously hashed file changed during later traversal", async () => {
    const f = await fixture();
    const original = fs.lstat.bind(fs);
    let changed = false;
    vi.spyOn(fs, "lstat").mockImplementation(async (file, options) => {
      if (file === f.resource && !changed) {
        changed = true;
        await fs.writeFile(f.executable, "changed after its hash");
      }
      return original(file, options);
    });
    await expect(run(f)).rejects.toMatchObject(refused);
    expect(changed).toBe(true);
    expect(await fs.readFile(f.executable, "utf8")).toBe(
      "changed after its hash",
    );
  });
  // macOS writes an attribute on the application's folder during its first start.
  it.each<[string, (f: Fixture) => Promise<void>, boolean]>([
    ["a mark on its own folder", async (f) => fs.chmod(f.app, 0o755), true],
    [
      "a new entry in its own folder",
      async (f) => fs.writeFile(path.join(f.app, "extra"), "extra"),
      false,
    ],
    [
      "a renamed entry in its own folder, with its time put back",
      async (f) => {
        const { atime, mtime } = await fs.stat(f.app);
        await fs.rename(path.join(f.app, "notes"), path.join(f.app, "other"));
        await fs.utimes(f.app, atime, mtime);
      },
      false,
    ],
    [
      "other rights of its own folder",
      async (f) => fs.chmod(f.app, 0o700),
      false,
    ],
    [
      "a mark on a folder inside",
      async (f) => fs.chmod(path.join(f.app, "Contents"), 0o755),
      false,
    ],
    ["a mark on the runtime", async (f) => fs.chmod(f.runtime, 0o755), false],
  ])("meets %s during the check", async (_name, change, accepted) => {
    const f = await fixture();
    const folders = [f.app, path.join(f.app, "Contents"), f.runtime];
    for (const folder of folders) await fs.chmod(folder, 0o755);
    await fs.writeFile(path.join(f.app, "notes"), "notes");
    await fs.utimes(f.app, 1_700_000_000, 1_700_000_000);
    const original = fs.lstat.bind(fs);
    let changed = false;
    vi.spyOn(fs, "lstat").mockImplementation(async (file, options) => {
      if (file === f.resource && !changed) {
        changed = true;
        const before = await original(f.app, { bigint: true });
        await change(f);
        if (accepted)
          expect((await original(f.app, { bigint: true })).ctimeNs).not.toBe(
            before.ctimeNs,
          );
      }
      return original(file, options);
    });
    if (accepted) await expect(run(f)).resolves.toMatchObject({ path: f.app });
    else await expect(run(f)).rejects.toMatchObject(refused);
    expect(changed).toBe(true);
  });
  it("refuses alias app roots and invalid original deadlines", async () => {
    const f = await fixture();
    const alias = path.join(f.root, "Alias.app");
    await fs.symlink(f.app, alias);
    await expect(
      attestShellRuntime(alias, f.declaration, performance.now() + 10_000),
    ).rejects.toMatchObject(refused);
    for (const deadline of [NaN, Infinity, performance.now() + 31_000]) {
      await expect(
        attestShellRuntime(f.app, f.declaration, deadline),
      ).rejects.toMatchObject(refused);
    }
    // An already spent budget is a deadline, not unqualified bytes.
    await expect(
      attestShellRuntime(f.app, f.declaration, -1),
    ).rejects.toMatchObject(expired);
  });
  it("consumes the original deadline while hashing rather than renewing it", async () => {
    const f = await fixture();
    const original = fs.lstat.bind(fs);
    const now = performance.now();
    vi.spyOn(performance, "now").mockReturnValue(now);
    vi.spyOn(fs, "lstat").mockImplementation(async (file, options) => {
      if (file === f.resource)
        vi.mocked(performance.now).mockReturnValue(now + 101);
      return original(file, options);
    });
    await expect(
      attestShellRuntime(f.app, f.declaration, now + 100),
    ).rejects.toMatchObject(expired);
  });
});
