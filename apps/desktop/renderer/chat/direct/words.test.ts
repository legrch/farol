import { expect, it } from "vitest";
import { inspectSentence, startSentence } from "./words";

const answered = (state: "applied" | "refused" | "unknown") => ({
  kind: "answered" as const,
  result: { id: "i", state, code: null },
});

it("tells what became of the account check", () => {
  expect(inspectSentence(answered("applied"))).toContain("was observed");
  expect(inspectSentence(answered("refused"))).toContain("is unavailable");
  for (const outcome of [answered("unknown"), { kind: "lost" as const }])
    expect(inspectSentence(outcome)).toBe(
      "Account inspection is unconfirmed. Sending is paused.",
    );
});

it("says nothing of an applied send and never invites a repeat", () => {
  expect(startSentence(answered("applied"))).toBeNull();
  expect(startSentence(answered("refused"))).toContain("was refused");
  for (const outcome of [answered("unknown"), { kind: "lost" as const }])
    expect(startSentence(outcome)).toBe(
      "The send outcome is unconfirmed. Do not send this message again.",
    );
});
