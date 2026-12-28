import { describe, expect, it, vi } from "vitest";
import { initial } from "../../window/snapshot";
import type { UpdateIntentPorts } from "./send";
import { seen } from "./seen";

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

describe("seen", () => {
  it("stops early where the ready version is held by an unresolved outcome", async () => {
    const f = ports({
      phase: "ready",
      version: "1.0.0",
      blockedBy: "UPDATE_DOWNLOAD_STAGE_CHANGED",
      notice: { key: "n-1", seen: false, blockedBy: null },
    });
    expect((await seen(f.ports, "n-1")).code).toBe(
      "UPDATE_NOTICE_NOT_AVAILABLE",
    );
    expect(f.dispatch).not.toHaveBeenCalled();
  });
});
