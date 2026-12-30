import { describe, expect, it } from "vitest";
import { TurnSeen, refusedCall } from "./result";

describe("what a turn answers", () => {
  it("returns the same refusal before and during preparation", () => {
    const code = "CHATGPT_APP_TARGET_INVALID";
    const refused = { state: "failed_before_submit", code };
    expect(refusedCall(code)).toStrictEqual(refused);
    expect(new TurnSeen().refused(code)).toStrictEqual(refused);
  });

  it("reports the physical phase without a verdict for a check", () => {
    const seen = new TurnSeen();
    seen.phase = "awaiting_acknowledgement";
    expect(seen.interruption(new Error("private"))).toStrictEqual({
      phase: seen.phase,
      documentChanged: false,
      notDispatched: false,
    });
  });

  it("judges a throw by whether the Send may have left", () => {
    const seen = new TurnSeen();
    expect(seen.thrown(new Error("x")).state).toBe("failed_before_submit");
    seen.phase = "awaiting_acknowledgement";
    expect(seen.thrown(new Error("x")).state).toBe("outcome_unknown");
    seen.phase = "submitted";
    expect(seen.thrown(new Error("x")).state).toBe("outcome_unknown");
  });
});
