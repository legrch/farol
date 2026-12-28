import { expect, it } from "vitest";
import { notCreated, unavailableText } from "./unavailable";

it("tells settings that were never made from ones that cannot be read", () => {
  const never = { status: "error", error: "SETTINGS_NOT_CREATED" } as const;
  expect(notCreated(never)).toBe(true);
  expect(unavailableText(never)).toBe(
    "Setup needs the Farol engine. Settings haven't been created yet.",
  );
  for (const other of [
    null,
    { status: "error", error: "SETTINGS_CORRUPT" } as const,
  ]) {
    expect(notCreated(other)).toBe(false);
    expect(unavailableText(other)).toContain("Settings are unavailable.");
  }
});
