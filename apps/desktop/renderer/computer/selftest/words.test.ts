import { expect, it } from "vitest";
import { recordSentence, resultSentence, stepSentences } from "./words";

const observation = {
  selection: {},
  state: "unknown",
  report: { steps: [{ name: "scratch", status: "not_tested" }] },
} as never;

it("reads steps and results without identifiers or codes", () => {
  expect(stepSentences(observation)).toEqual(["Scratch: not tested."]);
  expect(resultSentence(2, observation)).toBe(
    "Test 2: Farol could not confirm the whole result. These steps are recorded.",
  );
  expect(resultSentence(1, { state: "observed" } as never)).toBe(
    "Test 1 has no recorded result.",
  );
  expect(recordSentence(0)).toBe("No previous local tests found.");
});
