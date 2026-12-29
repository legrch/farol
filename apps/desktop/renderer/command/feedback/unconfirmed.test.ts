import { expect, it } from "vitest";
import { outcomeUnconfirmed, toMakeAgain } from "./unconfirmed";

const held = "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART";

it("takes a lost outcome and a write that failed somewhere as unconfirmed", () => {
  const of = (state: "applied" | "refused" | "unknown", code: string | null) =>
    outcomeUnconfirmed({ id: "a", state, code });
  expect(of("unknown", null)).toBe(true);
  expect(of("refused", "SETTINGS_WRITE_FAILED")).toBe(true);
  expect(of("refused", "SETTINGS_NOT_SAVED")).toBe(false);
  expect(of("applied", null)).toBe(false);
  expect(outcomeUnconfirmed(undefined)).toBe(false);
});

it("asks again only for a withdrawal that a restart may undo", () => {
  expect(toMakeAgain({ id: "a", state: "unknown", code: held })).toBe(true);
  expect(toMakeAgain({ id: "a", state: "refused", code: held })).toBe(false);
  expect(toMakeAgain({ id: "a", state: "unknown", code: null })).toBe(false);
});
