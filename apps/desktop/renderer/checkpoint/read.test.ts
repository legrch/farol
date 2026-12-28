import { expect, it } from "vitest";
import type { Intent } from "../../../../src/ui/renderer/contract";
import { stepWindow } from "../../../../tests/renderer/setup-fixture";
import { foldersStep } from "../computer/folder/step";

const refused = (id: string, code: string): Intent => ({
  id,
  state: "refused",
  code,
});

it("lets the newest refusal speak, and an earlier one end with a later check", () => {
  const change = refused("settings:computer.update-access:one", "OTHER");
  const add = refused(
    "settings:computer.choose-workspace:",
    "WORKSPACE_LIMIT_REACHED",
  );
  const verified: Intent = {
    id: "settings:computer.verify-workspace:one",
    state: "applied",
    code: null,
  };
  const at = (setupCheckOrder: object) =>
    foldersStep(stepWindow({ setupCheckOrder }), false, [
      change,
      add,
      verified,
    ]);
  expect(
    at({ [change.id]: 2, [add.id]: 3, [verified.id]: 1 }).actionError?.cause,
  ).toBe("Farol can hold 32 folders. Remove one first.");
  expect(
    at({ [change.id]: 1, [add.id]: 2, [verified.id]: 3 }).actionError,
  ).toBeNull();
});
