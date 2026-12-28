import { describe, expect, it, vi } from "vitest";
import { initial } from "../../window/snapshot";
import type { UpdateIntentPorts } from "./send";
import { checkOnOpen, createOpenCheck } from "./check";

function ports(update: unknown, intents: object = {}) {
  const installedUpdate = vi.fn();
  const dispatch = vi.fn(async () => ({ state: "applied" }));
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

  it.each([
    "update-notice",
    "update-automatic-downloads",
    "update-install-on-quit",
  ])("opens no check while the outcome of %s is unknown", (key) => {
    const newer = { phase: "idle", checkedAt: 42 };
    const held = ports(newer, { [key]: { state: "unknown" } });
    expect(checkOnOpen(held.ports)).toBeUndefined();
    expect(held.dispatch).not.toHaveBeenCalled();
    const free = ports(newer);
    void checkOnOpen(free.ports);
    expect(free.dispatch).toHaveBeenCalledOnce();
  });

  it("sends nothing for an open whose window was closed before boot ended", async () => {
    const f = ports({ phase: "idle", checkedAt: null });
    const open = createOpenCheck(f.ports);
    open.requestCheckOnOpen(true);
    await open.settlePendingCheck(true);
    expect(f.dispatch).not.toHaveBeenCalled();
  });
});
