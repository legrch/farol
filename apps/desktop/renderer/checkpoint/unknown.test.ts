import { expect, it } from "vitest";
import type { Intent } from "../../../../src/ui/renderer/contract";
import { stepWindow } from "../../../../tests/renderer/setup-fixture";
import { unknownOwner } from "./unknown";

const unknown = (id: string): Intent => ({ id, state: "unknown", code: null });

it("names the one step that owns what nobody confirmed", () => {
  const signIn = unknown("settings:chatgpt.verify:");
  const folder = unknown("settings:computer.update-access:one");
  const start = unknown("settings:connector.start:");
  expect(unknownOwner(stepWindow())).toBeNull();
  expect(unknownOwner(stepWindow(), [signIn])).toBe("signin");
  expect(unknownOwner(stepWindow(), [signIn, folder])).toBe("folders");
  expect(unknownOwner(stepWindow(), [signIn, folder, start])).toBe(
    "connection",
  );
});
