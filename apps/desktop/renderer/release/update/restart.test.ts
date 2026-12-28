import { describe, expect, it, vi } from "vitest";
import { initial } from "../../window/snapshot";
import type { UpdateIntentPorts } from "./send";
import { restart } from "./restart";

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

describe("restart", () => {
  const ready = { phase: "ready", version: "1.0.0", blockedBy: null };

  it.each([
    ["restart", { ...ready, blockedBy: "UPDATE_BROWSER_OPEN" }, undefined],
    ["restart", { phase: "idle", checkedAt: null }, undefined],
    ["restart-confirmed", ready, "2.0.0"],
    ["restart-confirmed", ready, undefined],
  ] as const)("stops %s early at %j with %j", async (action, update, key) => {
    const f = ports(update);
    expect(await restart(f.ports, action, key)).toEqual({
      id: "update",
      state: "refused",
      code: "UPDATE_NOT_READY",
    });
    expect(f.dispatch).not.toHaveBeenCalled();
  });
});
