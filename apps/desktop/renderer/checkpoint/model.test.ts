import { expect, it } from "vitest";
import { stepWindow } from "../../../../tests/renderer/setup-fixture";
import { savedSettings } from "./model";

it("reads the saved settings only where they were read", () => {
  const ready = stepWindow();
  expect(savedSettings(ready)).toBe(
    ready.configuration?.status === "ready" && ready.configuration.settings,
  );
  expect(
    savedSettings(stepWindow({ configuration: { status: "unavailable" } })),
  ).toBeNull();
  expect(savedSettings(stepWindow({ configuration: undefined }))).toBeNull();
});
