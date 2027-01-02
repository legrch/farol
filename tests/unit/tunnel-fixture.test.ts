import { execFileSync } from "node:child_process";
import fs from "node:fs/promises";
import { expect, it, vi } from "vitest";

import type { Client } from "../../apps/desktop/engine/bridge/client";
import { spawnCore } from "../../apps/desktop/engine/bridge/process/spawn";
import { profileParent } from "../support/settings";
import { tunnelFixture } from "../support/tunnel";

// No build and no core: only what the fixture leaves behind.
vi.mock("node:child_process", () => ({ execFileSync: vi.fn() }));
vi.mock("../../apps/desktop/engine/bridge/process/spawn", async (original) => ({
  ...(await original<object>()),
  spawnCore: vi.fn(),
}));

const left = async (prefix: string) =>
  (await fs.readdir(profileParent())).filter((name) => name.startsWith(prefix));

it.each(["build", "core"])(
  "removes its folder when the %s fails to start",
  async (step) => {
    const prefix = `farol-tunnel-fixture-${step}-${process.pid}-`;
    const failed = new Error(step);
    if (step === "build")
      vi.mocked(execFileSync).mockImplementationOnce(() => {
        throw failed;
      });
    else vi.mocked(spawnCore).mockRejectedValueOnce(failed);
    await expect(tunnelFixture(prefix)).rejects.toBe(failed);
    expect(await left(prefix)).toEqual([]);
  },
);

it("removes its folder when the core rejects its close", async () => {
  const prefix = `farol-tunnel-fixture-close-${process.pid}-`;
  const close = vi.fn(async () => {
    throw new Error("close");
  });
  vi.mocked(spawnCore).mockResolvedValueOnce({ close } as unknown as Client);
  const fixture = await tunnelFixture(prefix);
  expect(await left(prefix)).toHaveLength(1);
  await expect(fixture.remove()).rejects.toThrow("close");
  expect(close).toHaveBeenCalledOnce();
  expect(await left(prefix)).toEqual([]);
});
