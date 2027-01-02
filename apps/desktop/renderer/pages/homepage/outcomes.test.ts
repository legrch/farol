import { expect, it } from "vitest";
import { HELD_CHANGE } from "../../computer/settings/held";
import type { Intent } from "../../contract/intent";
import { checkOutcome, keepOutcome } from "./outcomes";

const at = new Date(2027, 0, 2, 12, 0, 0);
const check = "settings:connector.check-health:";
const keep = "settings:computer.keep-settings:";
const answer = (
  id: string,
  state: Intent["state"],
  code: string | null,
): Intent => ({
  id,
  state,
  code,
});
it.each([
  ["applied", null, `Connection check finished at ${at.toLocaleTimeString()}.`],
  [
    "unknown",
    null,
    "The check has no confirmed result. Review Unresolved actions.",
  ],
  ["refused", "CLAUDE_FOLDER_REQUIRED", "Choose a folder to allow access."],
  ["refused", "SOMETHING_ELSE", "The check could not finish. Review Setup."],
  ["pending", null, "The check could not finish. Review Setup."],
] as const)("says of a check that ended %s with %s", (state, code, said) => {
  expect(checkOutcome(answer(check, state, code), at)).toBe(said);
});

it("says of a check what is said on every step", () => {
  expect(
    checkOutcome(answer(check, "refused", "SETTINGS_CHANGE_NOT_SAVED"), at),
  ).toBe(HELD_CHANGE);
});

it.each([
  ["applied", null, null],
  ["unknown", null, "Farol could not confirm that."],
  [
    "refused",
    "SETTINGS_NOT_SAVED",
    "Not saved: Farol could not write its settings, and the saved ones are as they were. Try again.",
  ],
  [
    "refused",
    "SOMETHING_ELSE",
    "Farol did not take that. Open Setup and look at the folders.",
  ],
] as const)("says of keeping that ended %s with %s", (state, code, said) => {
  expect(keepOutcome(answer(keep, state, code))).toBe(said);
});

it("says of keeping what is said on every step", () => {
  expect(
    keepOutcome(answer(keep, "refused", "SETTINGS_CHANGE_NOT_SAVED")),
  ).toBe("This change was not saved. Make it again.");
});
