import {
  chmodSync,
  openSync,
  closeSync,
  fstatSync,
  mkdirSync,
  mkdtempSync,
  realpathSync,
  renameSync,
  rmSync,
  statSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { withClosedDirectories } from "../../tooling/supervised-update-directories.mjs";

vi.mock("node:fs", async (load) => {
  const actual = await load();
  return {
    ...actual,
    openSync: vi.fn(actual.openSync),
    closeSync: vi.fn(actual.closeSync),
  };
});

// Disposable directories only. No Go command or installed profile is involved.
describe("closed update directory ownership", () => {
  let root;
  let privateDirectory;
  let recoveryParent;
  const invalid = /^UPDATE_CLOSED_DIRECTORIES_INVALID$/u;
  const unknown = /^UPDATE_CLOSED_RESULT_UNKNOWN$/u;

  beforeEach(() => {
    root = mkdtempSync(
      join(realpathSync.native(tmpdir()), "closed-directories-"),
    );
    privateDirectory = join(root, "private");
    recoveryParent = join(root, "recovery");
    mkdirSync(privateDirectory, { mode: 0o700 });
    mkdirSync(recoveryParent, { mode: 0o700 });
  });
  afterEach(() => rmSync(root, { recursive: true, force: true }));

  function expectClosed({ privateFD, recoveryFD, check }) {
    for (const fd of [privateFD, recoveryFD]) {
      expect(() => fstatSync(fd)).toThrow(
        expect.objectContaining({ code: "EBADF" }),
      );
    }
    expect(check).toThrow(unknown);
  }

  it("holds both directories until the callback settles and allows new contents", async () => {
    const gate = Promise.withResolvers();
    const started = Promise.withResolvers();
    const use = vi.fn(async (pins) => {
      started.resolve(pins);
      return await gate.promise;
    });
    const operation = withClosedDirectories(
      privateDirectory,
      recoveryParent,
      use,
    );
    const pins = await started.promise;
    try {
      expect(Object.isFrozen(pins)).toBe(true);
      for (const [directory, fd] of [
        [privateDirectory, pins.privateFD],
        [recoveryParent, pins.recoveryFD],
      ]) {
        const { dev, ino } = statSync(directory, { bigint: true });
        expect(fstatSync(fd, { bigint: true })).toMatchObject({ dev, ino });
        writeFileSync(join(directory, "new"), "allowed");
      }
      expect(pins.check()).toBeUndefined();
    } finally {
      gate.resolve("done");
      await expect(operation).resolves.toBe("done");
    }
    expect(use).toHaveBeenCalledOnce();
    expectClosed(pins);
  });

  it.each(["throw", "reject"])(
    "redacts a callback %s and closes both descriptors",
    async (failure) => {
      let captured;
      await expect(
        withClosedDirectories(privateDirectory, recoveryParent, (pins) => {
          captured = pins;
          const error = new Error(privateDirectory);
          if (failure === "throw") throw error;
          return Promise.reject(error);
        }),
      ).rejects.toThrow(unknown);
      expectClosed(captured);
    },
  );

  it("rejects aliases, missing and noncanonical paths and either nesting order before entry", async () => {
    const use = vi.fn();
    const nested = join(privateDirectory, "nested");
    mkdirSync(nested, { mode: 0o700 });
    const alias = join(root, "alias");
    symlinkSync(privateDirectory, alias);
    for (const pair of [
      [privateDirectory, privateDirectory],
      [privateDirectory, nested],
      [nested, privateDirectory],
      [alias, recoveryParent],
      [recoveryParent, join(alias, "nested")],
      [privateDirectory, join(root, "missing")],
      [privateDirectory, recoveryParent + "/."],
      ["private", recoveryParent],
    ]) {
      await expect(withClosedDirectories(...pair, use)).rejects.toThrow(
        invalid,
      );
    }
    expect(use).not.toHaveBeenCalled();
  });

  it.each([0o750, 0o1700, 0o500])(
    "rejects non-private or incorrect mode %i",
    async (mode) => {
      chmodSync(recoveryParent, mode);
      const use = vi.fn();
      await expect(
        withClosedDirectories(privateDirectory, recoveryParent, use),
      ).rejects.toThrow(invalid);
      expect(use).not.toHaveBeenCalled();
    },
  );

  it.each([false, true])(
    "closes the first pin once if the second open fails, uncertain cleanup %s",
    async (uncertain) => {
      const actual = await vi.importActual("node:fs");
      let held;
      openSync
        .mockImplementationOnce((...args) => {
          held = actual.openSync(...args);
          return held;
        })
        .mockImplementationOnce(() => {
          throw new Error(recoveryParent);
        });
      closeSync.mockClear();
      if (uncertain)
        closeSync.mockImplementationOnce((fd) => {
          actual.closeSync(fd);
          throw new Error(privateDirectory);
        });
      const use = vi.fn();
      await expect(
        withClosedDirectories(privateDirectory, recoveryParent, use),
      ).rejects.toThrow(uncertain ? unknown : invalid);
      expect(use).not.toHaveBeenCalled();
      expect(closeSync).toHaveBeenCalledExactlyOnceWith(held);
      expect(() => fstatSync(held)).toThrow(
        expect.objectContaining({ code: "EBADF" }),
      );
    },
  );

  it("remembers a failed synchronous check even after permissions are restored", async () => {
    let captured;
    await expect(
      withClosedDirectories(privateDirectory, recoveryParent, (pins) => {
        captured = pins;
        chmodSync(privateDirectory, 0o755);
        expect(pins.check).toThrow(unknown);
        chmodSync(privateDirectory, 0o700);
      }),
    ).rejects.toThrow(unknown);
    expectClosed(captured);
  });

  it.each(["private", "recovery"])(
    "discards success after replacement of %s",
    async (name) => {
      let captured;
      const directory = join(root, name);
      await expect(
        withClosedDirectories(
          privateDirectory,
          recoveryParent,
          async (pins) => {
            captured = pins;
            await Promise.resolve();
            renameSync(directory, join(root, "previous"));
            mkdirSync(directory, { mode: 0o700 });
            return "success";
          },
        ),
      ).rejects.toThrow(unknown);
      expectClosed(captured);
    },
  );
});
