import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { recoveryClaim } from "./model";

describe("the recovery claim of a key", () => {
  it("names none where no fence stands", () => {
    expect(
      recoveryClaim({
        intents: {},
        configuration: null,
      } as unknown as WindowSnapshot),
    ).toEqual({});
  });
});
