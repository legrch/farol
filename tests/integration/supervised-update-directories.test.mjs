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
    fstatSync: vi.fn(actual.fstatSync),
  };
});

const actual = await vi.importActual("node:fs");

// Disposable directories only. No Go command or installed profile is involved.
describe("closed update directory ownership", () => {
  let root;
  let privateDirectory;
  let recoveryParent;
  const invalid = /^UPDATE_CLOSED_DIRECTORIES_INVALID$/u;
  const unknown = /^UPDATE_CLOSED_RESULT_UNKNOWN$/u;

  const closed = [];
  let originalPrivate;
  let originalRecovery;

  function identity(stat) {
    return { dev: stat.dev, ino: stat.ino };
  }

  function closeDirectory(fd) {
    const original = identity(actual.fstatSync(fd, { bigint: true }));
    actual.closeSync(fd);
    closed.push({ fd, ...original });
  }

  beforeEach(() => {
    closed.length = 0;
    closeSync.mockClear().mockImplementation(closeDirectory);
    fstatSync.mockReset();
    root = mkdtempSync(
      join(realpathSync.native(tmpdir()), "closed-directories-"),
    );
    privateDirectory = join(root, "private");
    recoveryParent = join(root, "recovery");
    mkdirSync(privateDirectory, { mode: 0o700 });
    mkdirSync(recoveryParent, { mode: 0o700 });
    originalPrivate = identity(statSync(privateDirectory, { bigint: true }));
    originalRecovery = identity(statSync(recoveryParent, { bigint: true }));
  });
  afterEach(() => rmSync(root, { recursive: true, force: true }));

  function expectClosed({ privateFD, recoveryFD, check }) {
    expect(closeSync).toHaveBeenCalledTimes(2);
    expect(closed).toHaveLength(2);
    expect(closed).toContainEqual({ fd: privateFD, ...originalPrivate });
    expect(closed).toContainEqual({ fd: recoveryFD, ...originalRecovery });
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

  it("recognizes a closed pin when another directory reuses its number", async () => {
    const pins = await withClosedDirectories(
      privateDirectory,
      recoveryParent,
      (pins) => pins,
    );
    // Simulate reuse without opening or closing a replacement descriptor.
    const replacement = statSync(root, { bigint: true });
    fstatSync.mockImplementation((fd, options) =>
      fd === pins.privateFD ? replacement : actual.fstatSync(fd, options),
    );
    expect(fstatSync(pins.privateFD, { bigint: true })).toBe(replacement);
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
      let held;
      openSync
        .mockImplementationOnce((...args) => {
          held = actual.openSync(...args);
          return held;
        })
        .mockImplementationOnce(() => {
          throw new Error(recoveryParent);
        });
      if (uncertain)
        closeSync.mockImplementationOnce((fd) => {
          closeDirectory(fd);
          throw new Error(privateDirectory);
        });
      const use = vi.fn();
      await expect(
        withClosedDirectories(privateDirectory, recoveryParent, use),
      ).rejects.toThrow(uncertain ? unknown : invalid);
      expect(use).not.toHaveBeenCalled();
      expect(closeSync).toHaveBeenCalledExactlyOnceWith(held);
      expect(closed).toEqual([{ fd: held, ...originalPrivate }]);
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
