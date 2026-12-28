import { describe, expect, it } from "vitest";
import { current, nextOffset, previousOffset } from "./model";

const context = { profileId: "profile", backendGeneration: "current" };
const held = { context, value: "answer", epoch: 1 };
const page = (offset: number, shown: number, total: number) => ({
  kind: "page" as const,
  offset,
  total,
  entries: new Array(shown),
});

describe("current", () => {
  it("shows an answer in the context and epoch it was asked in", () => {
    expect(current(held, { ...context }, 1)).toBe("answer");
  });

  it.each([
    ["nothing held", null, context, 1],
    ["a later epoch", held, context, 2],
    ["another context", held, { ...context, profileId: "other" }, 1],
    ["unavailable answers", held, null, 1],
  ])("hides %s", (_name, answer, now, epoch) => {
    expect(current(answer, now, epoch)).toBeNull();
  });
});

describe("paging", () => {
  it("steps by a page and never before the start", () => {
    expect(previousOffset(page(64, 32, 100))).toBe(32);
    expect(previousOffset(page(5, 32, 100))).toBe(0);
    expect(nextOffset(page(32, 32, 100))).toBe(64);
  });

  it("has no step past either end", () => {
    expect(previousOffset(page(0, 32, 100))).toBeNull();
    expect(nextOffset(page(96, 4, 100))).toBeNull();
    expect(nextOffset(page(0, 0, 0))).toBeNull();
  });
});
