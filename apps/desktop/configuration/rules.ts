import type { ProductConfigurationSnapshot } from "../ipc/configuration/contract";

// Why no settings are shown: no IO, no clock, no store. Go makes the settings
// of a first run and applies every rule over them.

export function settingsError(
  error: unknown,
): Extract<ProductConfigurationSnapshot, { status: "error" }> {
  const message = error instanceof Error ? error.message : "";
  if (message === "CONFIG_RENAME_REQUIRED") {
    return { status: "error", error: "CONFIG_RENAME_REQUIRED" };
  }
  if (message === "SETTINGS_CORRUPT") {
    return { status: "error", error: "SETTINGS_CORRUPT" };
  }
  if (message === "SETTINGS_UNSAFE") {
    return { status: "error", error: "SETTINGS_UNSAFE" };
  }
  if (message === "SETTINGS_NOT_CREATED") {
    return { status: "error", error: "SETTINGS_NOT_CREATED" };
  }
  return { status: "error", error: "SETTINGS_READ_FAILED" };
}
