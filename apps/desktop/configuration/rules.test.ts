import { describe, expect, it } from "vitest";
import { settingsError } from "./rules";

describe("settingsError", () => {
  it.each([
    "CONFIG_RENAME_REQUIRED",
    "SETTINGS_CORRUPT",
    "SETTINGS_UNSAFE",
    "SETTINGS_NOT_CREATED",
  ])("keeps the classified code %s", (code) => {
    expect(settingsError(new Error(code))).toEqual({
      status: "error",
      error: code,
    });
  });

  it("reports every other failure as an unreadable store", () => {
    expect(settingsError(new Error("EIO"))).toEqual({
      status: "error",
      error: "SETTINGS_READ_FAILED",
    });
    expect(settingsError("not an error")).toEqual({
      status: "error",
      error: "SETTINGS_READ_FAILED",
    });
  });
});
