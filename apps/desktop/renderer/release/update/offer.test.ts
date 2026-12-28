import { describe, expect, it, vi } from "vitest";
import { initial } from "../../window/snapshot";
import type { UpdateIntentPorts } from "./send";
import { offer } from "./offer";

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

describe("offer", () => {
  it.each([
    ["download", { phase: "idle", checkedAt: null }, "owner.1"],
    ["skip", { phase: "ready", version: "1.0.0" }, "owner.1"],
    ["download", { phase: "available", version: "1.0.0" }, undefined],
    ["later", { phase: "available", version: "1.0.0" }, ""],
  ] as const)("stops %s early at %j with %j", async (action, update, key) => {
    const f = ports(update);
    expect(await offer(f.ports, action, key)).toEqual({
      id: "update",
      state: "refused",
      code: "UPDATE_NOT_AVAILABLE",
    });
    expect(f.dispatch).not.toHaveBeenCalled();
  });
});
