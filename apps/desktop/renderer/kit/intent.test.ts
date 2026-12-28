import { describe, expect, it } from "vitest";
import { displayCode, outcomeUnknown, refused } from "./intent";

describe("displayCode", () => {
  it("keeps bounded upper-case identifiers and hides everything else", () => {
    expect(displayCode("SOME_CODE_1")).toBe("SOME_CODE_1");
    expect(displayCode("some code")).toBe("DIAGNOSTIC_CODE_UNAVAILABLE");
    expect(displayCode("A".repeat(121))).toBe("DIAGNOSTIC_CODE_UNAVAILABLE");
  });
});

it("describes an unconfirmed outcome as unknown, never refused", () => {
  expect(outcomeUnknown("i")).toEqual({
    id: "i",
    state: "unknown",
    code: "CONFIGURATION_OUTCOME_UNKNOWN",
  });
  expect(refused("i", "WHY")).toEqual({
    id: "i",
    state: "refused",
    code: "WHY",
  });
});
