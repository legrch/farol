import { expect, it } from "vitest";
import { noneFound, unavailableText } from "./unavailable";

it("tells settings that were never made from ones that cannot be read", () => {
  const never = { status: "error", error: "SETTINGS_NOT_FOUND" } as const;
  expect(noneFound(never)).toBe(true);
  expect(unavailableText(never)).toBe(
    "No saved settings were found. Setup needs the Farol engine.",
  );
  for (const other of [
    null,
    { status: "error", error: "SETTINGS_CORRUPT" } as const,
  ]) {
    expect(noneFound(other)).toBe(false);
    expect(unavailableText(other)).toContain("Settings are unavailable.");
  }
});
