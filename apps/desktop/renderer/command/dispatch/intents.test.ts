import { describe, expect, it } from "vitest";
import { intention, soleIntent } from "./intents";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

const intent = (
  id: string,
  state: Intent["state"],
  code: string | null = null,
): Intent => ({ id, state, code });
const snap = (intents: Record<string, Intent>) =>
  ({ intents }) as unknown as WindowSnapshot;

describe("intention", () => {
  it.each([
    [["a"], "settings:a:"],
    [["a", "w1"], "settings:a:w1"],
  ] as const)("%j", ([kind, id], want) => {
    expect(intention(kind, id)).toBe(want);
  });
});

describe("soleIntent", () => {
  const a = intent("settings:k:", "applied");
  const b = intent("other", "applied");
  it("accepts when only the own intent changed", () => {
    expect(
      soleIntent(snap({ other: b }), snap({ other: b, [a.id]: a }), "k"),
    ).toBe(true);
  });
  it("rejects when a foreign intent changed or appeared", () => {
    expect(
      soleIntent(
        snap({ other: b }),
        snap({ other: intent("other", "refused") }),
        "k",
      ),
    ).toBe(false);
    expect(soleIntent(snap({}), snap({ other: b }), "k")).toBe(false);
  });
  it("honours an explicit id and ignores the default one", () => {
    expect(soleIntent(snap({}), snap({ mine: a }), "k", "mine")).toBe(true);
    expect(soleIntent(snap({}), snap({ [a.id]: a }), "k", "mine")).toBe(false);
  });
  it("accepts an unchanged snapshot", () => {
    expect(soleIntent(snap({ other: b }), snap({ other: b }), "k")).toBe(true);
  });
});
