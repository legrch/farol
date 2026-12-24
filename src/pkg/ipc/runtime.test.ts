import { describe, expect, it } from "vitest";
import { engineDown, EngineStateSchema } from "./runtime.ts";

describe("engineDown", () => {
  it.each([
    ["running", false],
    ["restarting", true],
    ["restarted", false],
    ["stopped", true],
    [undefined, false],
  ] as const)("of a %s engine is %s", (state, down) => {
    expect(engineDown(state)).toBe(down);
  });

  it("knows no other state", () => {
    expect(EngineStateSchema.safeParse("starting").success).toBe(false);
  });
});
