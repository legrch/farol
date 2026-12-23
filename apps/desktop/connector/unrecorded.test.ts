import { describe, expect, it } from "vitest";
import { unrecordedEffect } from "./unrecorded";

describe("unrecordedEffect", () => {
  it("keeps a code that already reads as unknown", () => {
    expect(
      unrecordedEffect("CONNECTOR_STOP_UNCONFIRMED", "UNRECORDED_UNKNOWN"),
    ).toBe("CONNECTOR_STOP_UNCONFIRMED");
  });

  it("never lets a refusal stand for an effect that ran", () => {
    expect(
      unrecordedEffect(
        "SETTINGS_UNAVAILABLE",
        "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
      ),
    ).toBe("CONNECTOR_RUNTIME_OUTCOME_UNKNOWN");
  });
});
