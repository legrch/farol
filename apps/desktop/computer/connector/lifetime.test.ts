import { describe, expect, it, vi } from "vitest";
import { LifetimeBridge } from "../../engine/bridge/computer/lifetime";
import { ComputerLifetime } from "./lifetime";

function core() {
  return {
    observe: vi.fn(async () => ({ interrupted: false })),
  };
}

function hold(first: ReturnType<typeof core> | null = core()) {
  const current = { core: first };
  const lifetime = new ComputerLifetime(
    () => current.core as unknown as LifetimeBridge | null,
  );
  return { current, lifetime };
}

describe("the launch root", () => {
  it.each([true, false])(
    "says whether a command was interrupted (%s)",
    async (interrupted) => {
      const owner = core();
      owner.observe.mockResolvedValue({ interrupted });
      await expect(
        hold(owner).lifetime.hasInterruptedShellHistory(),
      ).resolves.toBe(interrupted);
    },
  );

  it("asks nothing of no core", async () => {
    const { lifetime } = hold(null);
    await expect(lifetime.hasInterruptedShellHistory()).resolves.toBe(false);
  });
});
