import { expect, it } from "vitest";
import { unknownResult } from "../conversation/words";
import {
  approveSentence,
  discardSentence,
  inspectSentence,
  limitation,
  prepareSentence,
  sendSentence,
} from "./words";

const answered = (
  state: "applied" | "refused" | "unknown",
  code: string | null = null,
) => ({ kind: "answered" as const, result: { id: "i", state, code } });
const lost = { kind: "lost" as const };

it("never invites a repeat of an unknown outcome", () => {
  for (const words of [
    prepareSentence,
    discardSentence,
    inspectSentence,
    approveSentence,
    sendSentence,
  ]) {
    expect(words(lost)).toBe(unknownResult);
    expect(words(answered("unknown"))).toBe(unknownResult);
  }
});

it("words what became of a preview", () => {
  expect(prepareSentence({ kind: "unbound" })).toBe(limitation);
  expect(discardSentence(answered("refused"))).toContain("Discard was refused");
  expect(approveSentence(answered("applied"))).toBe("");
  expect(inspectSentence(answered("refused"))).toContain("could not");
});

it("leaves an applied and a busy send to what already shows them", () => {
  expect(sendSentence(answered("applied"))).toBeNull();
  expect(
    sendSentence({
      kind: "answered",
      result: {
        ...answered("refused", "CHATGPT_CONVERSATION_BUSY").result,
        readPreview: {
          operationId: "operation",
          attemptId: "click",
          prepareIntention: "prepare",
          next: "busy" as const,
        },
      },
    }),
  ).toBeNull();
  expect(sendSentence(answered("refused"))).toContain("has not been resent");
});
