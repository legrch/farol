import { expect, it } from "vitest";
import type { Intent } from "../../../../src/ui/renderer/contract";
import { stepWindow } from "../../../../tests/renderer/setup-fixture";
import { foldersStep } from "../computer/folder/step";

const unknown = (id: string): Intent => ({ id, state: "unknown", code: null });

it("sends every other step to that one", () => {
  const result = foldersStep(stepWindow(), false, [
    unknown("settings:connector.start:"),
  ]);
  expect(result).toMatchObject({
    state: "unknown",
    cause:
      "A connection action could not be confirmed. Open Connect this Mac and refresh its status; do not repeat it.",
    action: { kind: "refresh", label: "Refresh status" },
  });
  expect(result.failures).toEqual(["settings:connector.start:#0"]);
});

it("offers to keep the saved settings while Go withholds access for a change", () => {
  const held = stepWindow();
  Object.assign(held.configuration!, {
    accessHeld: "SETTINGS_CHANGE_NOT_SAVED",
  });
  expect(foldersStep(held).actionError?.action).toEqual({
    kind: "keep",
    label: "Use these settings",
  });
});
