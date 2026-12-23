import { describe, expect, it } from "vitest";

import { computerConnectorAdmission } from "./fence";

describe("the Computer connector after a start", () => {
  it("refuses to expose the Computer connector after a start that could hold no fence record, or none at all", () => {
    expect(computerConnectorAdmission(null)).toEqual({
      admissible: false,
      code: "COMPUTER_FENCE_UNHELD",
    });
    expect(
      computerConnectorAdmission({
        status: "kept",
        code: "EXECUTION_FENCE_UNRECONCILED",
        held: false,
      }),
    ).toEqual({ admissible: false, code: "COMPUTER_FENCE_UNHELD" });
    // A held sentinel, a reconciled start and a kept fence leave the
    // refusal to the records the broker reads.
    expect(
      computerConnectorAdmission({
        status: "kept",
        code: "EXECUTION_FENCE_UNRECONCILED",
        held: true,
      }),
    ).toEqual({ admissible: true });
    expect(
      computerConnectorAdmission({ status: "reconciled", unresolved: 2 }),
    ).toEqual({ admissible: true });
    expect(
      computerConnectorAdmission({
        status: "kept",
        code: "CONTEXT_STORE_UNREADABLE",
      }),
    ).toEqual({ admissible: true });
  });
});
