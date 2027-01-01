// The exact open call of the macOS lock, with the call itself intercepted: it
// holds on any host and is not evidence of an exclusion (open.test.ts is).
import { constants, openSync } from "node:fs";
import fs from "node:fs/promises";
import { afterEach, describe, expect, it, vi } from "vitest";

import { lockSupported, openLock, openLockSync } from "./darwin.ts";

vi.mock("node:fs", async (original) => ({
  ...(await original<typeof import("node:fs")>()),
  openSync: vi.fn(() => 41),
}));

const platform = Object.getOwnPropertyDescriptor(process, "platform")!;
afterEach(() => {
  Object.defineProperty(process, "platform", platform);
  vi.restoreAllMocks();
  vi.mocked(openSync).mockClear();
});

const guarded =
  constants.O_NOFOLLOW |
  ((constants as typeof constants & { O_CLOEXEC?: number }).O_CLOEXEC ?? 0) |
  constants.O_NONBLOCK;

describe("macOS kernel lock", () => {
  it.each([
    ["shared", 0x10],
    ["exclusive", 0x20],
  ] as const)(
    "takes a %s lock in one open call that follows no link and waits for nobody",
    async (lock, bit) => {
      const handle = {} as fs.FileHandle;
      const open = vi.spyOn(fs, "open").mockResolvedValue(handle);
      const access = constants.O_RDWR | constants.O_CREAT;
      await expect(openLock("/fixture", access, lock, 0o600)).resolves.toBe(
        handle,
      );
      expect(open.mock.calls).toEqual([
        ["/fixture", access | guarded | bit, 0o600],
      ]);
      expect(openLockSync("/fixture", constants.O_RDONLY, lock)).toBe(41);
      expect(vi.mocked(openSync).mock.calls).toEqual([
        ["/fixture", constants.O_RDONLY | guarded | bit],
      ]);
    },
  );

  it("passes the kernel's refusal through unchanged", async () => {
    const busy = Object.assign(new Error("busy"), { code: "EAGAIN" });
    vi.spyOn(fs, "open").mockRejectedValue(busy);
    await expect(openLock("/fixture", 0, "shared")).rejects.toBe(busy);
  });

  it.each([
    ["darwin", true],
    ["linux", false],
    ["win32", false],
  ])("is offered on %s: %s", (value, offered) => {
    Object.defineProperty(process, "platform", { ...platform, value });
    expect(lockSupported()).toBe(offered);
  });
});
