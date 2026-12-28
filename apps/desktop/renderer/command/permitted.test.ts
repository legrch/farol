import { describe, expect, it, vi } from "vitest";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { permitted, retained, type Receipts } from "./permitted";

const snapshot = {
  status: "current",
  runtime: "ready",
  buildId: "b1",
  intents: {},
  activity: [],
  update: { phase: "idle" },
  configuration: null,
} as unknown as WindowSnapshot;
const receipts = (unretained: boolean) =>
  ({
    intents: {},
    pages: {},
    unretained,
    changed: vi.fn(),
  }) as unknown as Receipts;

describe("permitted", () => {
  it("holds everything under a lost receipt but the support export", () => {
    expect(permitted(receipts(false), snapshot, "support.export")).toBe(true);
    expect(permitted(receipts(true), snapshot, "support.export")).toBe(true);
    expect(permitted(receipts(true), snapshot, "general.update")).toBe(false);
  });
  it("keeps what the window holds of its commands", () => {
    const feedback = receipts(false);
    const intent = {
      id: "settings:general.update:",
      state: "unknown" as const,
    };
    feedback.intents[intent.id] = { ...intent, code: null };
    expect(retained(feedback, snapshot)).toEqual([{ ...intent, code: null }]);
  });
});
