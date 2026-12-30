import { expect, it } from "vitest";
import type { Intent } from "../contract/intent";
import { stepWindow } from "../../../../tests/renderer/setup-fixture";
import { foldersStep } from "../computer/folder/step";

const refused = (id: string, code: string): Intent => ({
  id,
  state: "refused",
  code,
});

it("lets the newest refusal speak, and an earlier one end with a later check", () => {
  const change = refused("settings:computer.remove-workspace:one", "OTHER");
  const add = refused(
    "settings:computer.choose-workspace:",
    "WORKSPACE_LIMIT_REACHED",
  );
  const full = { ...add, addLimit: 37 };
  const verified: Intent = {
    id: "settings:computer.guide-folder:one",
    state: "applied",
    code: null,
  };
  const at = (setupCheckOrder: object) =>
    foldersStep(stepWindow({ setupCheckOrder }), false, [
      change,
      full,
      verified,
    ]);
  expect(
    at({ [change.id]: 2, [add.id]: 3, [verified.id]: 1 }).actionError?.cause,
  ).toBe("Farol can hold 37 folders. Remove one first.");
  expect(
    at({ [change.id]: 1, [add.id]: 2, [verified.id]: 3 }).actionError,
  ).toBeNull();
});
