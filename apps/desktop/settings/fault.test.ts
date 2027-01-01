import { describe, expect, it } from "vitest";
import {
  e2eBudget,
  WORKSPACE_EDIT_ACK_HOLD_ENV,
  WORKSPACE_EDIT_ACK_HOLD_INVALID,
} from "./fault";
describe("the shared E2E budget", () => {
  it("is unarmed unless both gates are set", () => {
    for (const env of [
      {},
      { FAROL_E2E: "1" },
      { [WORKSPACE_EDIT_ACK_HOLD_ENV]: "0" },
      { FAROL_E2E: "0", [WORKSPACE_EDIT_ACK_HOLD_ENV]: "0" },
      { FAROL_E2E: "true", [WORKSPACE_EDIT_ACK_HOLD_ENV]: "0" },
    ]) {
      expect(e2eBudget(env, WORKSPACE_EDIT_ACK_HOLD_ENV, "NEVER")).toBeNull();
    }
  });

  it("reads a count when both gates are set", () => {
    for (const [raw, expected] of [
      ["0", 0],
      ["", 0],
      ["3", 3],
    ] as const) {
      expect(
        e2eBudget(
          { FAROL_E2E: "1", [WORKSPACE_EDIT_ACK_HOLD_ENV]: raw },
          WORKSPACE_EDIT_ACK_HOLD_ENV,
          "NEVER",
        ),
      ).toBe(expected);
    }
  });

  it("refuses a value that is not a count, with the caller's own code", () => {
    for (const raw of ["-1", "1.5", "one", "NaN", "1e400", "1 2"]) {
      expect(() =>
        e2eBudget(
          { FAROL_E2E: "1", [WORKSPACE_EDIT_ACK_HOLD_ENV]: raw },
          WORKSPACE_EDIT_ACK_HOLD_ENV,
          WORKSPACE_EDIT_ACK_HOLD_INVALID,
        ),
      ).toThrow(WORKSPACE_EDIT_ACK_HOLD_INVALID);
    }
  });
});
