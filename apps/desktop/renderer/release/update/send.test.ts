import { describe, expect, it, vi } from "vitest";
import { initial } from "../../window/snapshot";
import { refusedUnavailable, type UpdateIntentPorts } from "./send";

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

describe("a command the updater takes no more", () => {
  const lost = { phase: "unavailable", code: "UPDATE_RESTART_REQUIRED" };

  it("is refused, and its view adopted while nothing newer arrived", () => {
    const f = ports({ phase: "idle", checkedAt: null });
    expect(refusedUnavailable(f.ports, "update", lost, 0)).toEqual({
      id: "update",
      state: "refused",
      code: "UPDATE_RESTART_REQUIRED",
    });
    expect(f.ports.adopt).toHaveBeenCalledExactlyOnceWith(lost);
    refusedUnavailable(f.ports, "update", lost, 1);
    expect(f.ports.adopt).toHaveBeenCalledTimes(1);
  });

  it("is not one where the reply is anything else", () => {
    const f = ports({ phase: "idle", checkedAt: null });
    expect(refusedUnavailable(f.ports, "update", null, 0)).toBeNull();
    expect(f.ports.adopt).not.toHaveBeenCalled();
  });
});
