import { describe, expect, it, vi } from "vitest";
import { initial } from "../../window/snapshot";
import type { UpdateIntentPorts } from "./send";
import { setInstallOnQuitPreference } from "./quit";

function ports(update: unknown, intents: object = {}) {
  const installedUpdate = vi.fn();
  const dispatch = vi.fn();
  return {
    installedUpdate,
    dispatch,
    ports: {
      api: { installedUpdate },
      snapshot: () => ({ ...initial, status: "current", update, intents }),
      dispatch,
      adopt: vi.fn(),
      revision: () => 0,
    } as unknown as UpdateIntentPorts,
  };
}

describe("install on Quit", () => {
  it("stops early at a retained unknown outcome", async () => {
    const retained = { id: "x", state: "unknown", code: "X" };
    const f = ports(
      { phase: "idle", checkedAt: null },
      { "update-install-on-quit": retained },
    );
    await expect(
      setInstallOnQuitPreference(f.ports, true, {} as never),
    ).resolves.toBe(retained);
    expect(f.dispatch).not.toHaveBeenCalled();
  });
});
