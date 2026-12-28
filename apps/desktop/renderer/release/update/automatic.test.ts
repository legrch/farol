import { describe, expect, it, vi } from "vitest";
import { initial } from "../../window/snapshot";
import type { UpdateIntentPorts } from "./send";
import { setAutomaticDownloads } from "./automatic";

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

describe("automatic downloads", () => {
  it("stops early where the window cannot change the choice", async () => {
    const f = ports({ phase: "idle", checkedAt: null });
    expect((await setAutomaticDownloads(f.ports, true)).code).toBe(
      "UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE",
    );
    expect(f.dispatch).not.toHaveBeenCalled();
  });
});
