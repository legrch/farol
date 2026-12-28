import { describe, expect, it, vi } from "vitest";
import { initial } from "../../snapshot";
import type { UpdateIntentPorts } from "./send";
import { checkOnOpen, createOpenCheck } from "./check";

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

describe("check", () => {
  it.each([
    ["a pending command", { update: { state: "pending" } }],
    ["a retained unknown command", { update: { state: "unknown" } }],
  ])("sends nothing on open beside %s", (_name, intents) => {
    const f = ports({ phase: "idle", checkedAt: null }, intents);
    expect(checkOnOpen(f.ports)).toBeUndefined();
    expect(f.dispatch).not.toHaveBeenCalled();
  });

  it("sends nothing for an open whose window was closed before boot ended", async () => {
    const f = ports({ phase: "idle", checkedAt: null });
    const open = createOpenCheck(f.ports);
    open.requestCheckOnOpen(true);
    await open.settlePendingCheck(true);
    expect(f.dispatch).not.toHaveBeenCalled();
  });
});
