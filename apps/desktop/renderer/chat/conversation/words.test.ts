import { expect, it } from "vitest";
import { phaseLabel, unappliedSentence, unknownResult } from "./words";

it("names only the phases it knows", () => {
  expect(phaseLabel("running")).toBe("Turn in progress.");
  expect(phaseLabel("future-phase")).toBeNull();
});

it("tells an unknown outcome from a refusal", () => {
  const settled = { id: "i", code: null };
  expect(unappliedSentence({ ...settled, state: "unknown" })).toBe(
    unknownResult,
  );
  expect(unappliedSentence({ ...settled, state: "refused" })).toBe(
    "The conversation action was refused. Its retained result remains available.",
  );
});
