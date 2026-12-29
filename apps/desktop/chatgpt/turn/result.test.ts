import { describe, expect, it } from "vitest";
import { TurnSeen, refusedCall } from "./result";

const followed = () =>
  Object.assign(new TurnSeen(), {
    deltaCount: 2,
    observedCharacters: 4,
    observedText: "Done",
    userId: "u",
    assistantId: "a",
  });
const text = { deltaCount: 2, observedCharacters: 4, outputText: "Done" };
const ids = { turnUserId: "u", turnAssistantId: "a" };

describe("what a turn answers", () => {
  it("has no text where nothing was looked at", () => {
    const nothing = { deltaCount: 0, observedCharacters: 0 };
    const code = "CHATGPT_APP_TARGET_INVALID";
    const refused = { state: "failed_before_submit", code, ...nothing };
    expect(refusedCall(code)).toStrictEqual(refused);
    expect(new TurnSeen().refusedWithoutText(code)).toStrictEqual(refused);
    expect(new TurnSeen().refused(code)).toStrictEqual({
      ...refused,
      outputText: "",
    });
  });

  it("names the turn's messages, except in the one result that drops them", () => {
    const unknown = { state: "outcome_unknown", code: "CHATGPT_TASK_ERROR" };
    expect(followed().unknown("CHATGPT_TASK_ERROR")).toStrictEqual({
      ...unknown,
      ...text,
      ...ids,
    });
    expect(followed().unknownWithoutTurn("CHATGPT_TASK_ERROR")).toStrictEqual({
      ...unknown,
      ...text,
    });
    expect(followed().completed(null)).toStrictEqual({
      state: "completed",
      code: null,
      ...text,
      ...ids,
      conversationUrl: null,
    });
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
