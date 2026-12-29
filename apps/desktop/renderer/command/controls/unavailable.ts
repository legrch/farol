import type { WindowSnapshot } from "../../contract/snapshot";

/** Said without an engine, which alone makes the settings or tells they were lost. */
export const NONE_FOUND =
  "No saved settings were found. Setup needs the Farol engine.";

/** No file of settings was there, unlike one that cannot be read. */
export function noneFound(
  configuration: WindowSnapshot["configuration"],
): boolean {
  return (
    configuration?.status === "error" &&
    configuration.error === "SETTINGS_NOT_FOUND"
  );
}

/** Why a page shows no settings. */
export function unavailableText(
  configuration: WindowSnapshot["configuration"],
): string {
  return noneFound(configuration)
    ? NONE_FOUND
    : "Settings are unavailable. Refresh the current state before making changes.";
}
