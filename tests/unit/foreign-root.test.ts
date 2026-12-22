import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { foreignRoot, type ForeignHost } from "../support/foreign";

// Fake uids and fake ownership over a temporary folder of this test's own.
let temporary = "";
beforeEach(async () => {
  temporary = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-foreign-test-")),
  );
});
afterEach(async () => {
  await fs.rm(temporary, { recursive: true, force: true });
});

function host(
  uid: number | undefined,
  owner: number,
  { mode = 0o755, directory = true } = {},
) {
  return {
    uid,
    systemDirectory: "/fake/system",
    temporaryDirectory: temporary,
    lstat: vi.fn<ForeignHost["lstat"]>(async () => ({
      uid: owner,
      mode,
      isDirectory: () => directory,
    })),
    chown: vi.fn<ForeignHost["chown"]>(async () => {}),
  };
}

describe("foreign workspace root", () => {
  it("gives root a disposable folder of another uid, never a system one", async () => {
    const root = host(0, 65_534);
    const foreign = await foreignRoot(root);
    expect(path.dirname(foreign.root)).toBe(temporary);
    expect(root.chown).toHaveBeenCalledExactlyOnceWith(
      foreign.root,
      65_534,
      65_534,
    );
    expect(root.lstat).toHaveBeenCalledExactlyOnceWith(foreign.root);
    await foreign.dispose();
    expect(await fs.readdir(temporary)).toEqual([]);
  });

  it("refuses when root's chown leaves the folder its own", async () => {
    await expect(foreignRoot(host(0, 0))).rejects.toThrow(
      "FOREIGN_ROOT_UNPROVEN",
    );
    expect(await fs.readdir(temporary)).toEqual([]);
  });

  it("refuses and leaves nothing when root cannot chown", async () => {
    const root = host(0, 65_534);
    root.chown.mockRejectedValue(
      Object.assign(new Error("chown refused"), { code: "EPERM" }),
    );
    await expect(foreignRoot(root)).rejects.toMatchObject({ code: "EPERM" });
    expect(await fs.readdir(temporary)).toEqual([]);
  });

  it("gives another user the system folder once its owner differs", async () => {
    const user = host(1000, 0);
    const foreign = await foreignRoot(user);
    expect(foreign.root).toBe("/fake/system");
    expect(user.chown).not.toHaveBeenCalled();
    await foreign.dispose();
    expect(await fs.readdir(temporary)).toEqual([]);
  });

  it.each([
    ["owned by the executing uid", host.bind(null, 1000, 1000)],
    ["open to its group", host.bind(null, 1000, 0, { mode: 0o775 })],
    ["open to others", host.bind(null, 1000, 0, { mode: 0o757 })],
    ["not a folder", host.bind(null, 1000, 0, { directory: false })],
    ["judged without a uid", host.bind(null, undefined, 0)],
  ])("refuses a system folder %s", async (_label, make) => {
    await expect(foreignRoot(make())).rejects.toThrow("FOREIGN_ROOT_UNPROVEN");
    expect(await fs.readdir(temporary)).toEqual([]);
  });
});
