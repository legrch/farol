import type { WindowSnapshot } from "../contract/snapshot";

/** Said where a first run has no engine, which alone makes the settings. */
export const NOT_CREATED =
  "Setup needs the Farol engine. Settings haven't been created yet.";

/** The settings of this window were never made, unlike ones it cannot read. */
export function notCreated(
  configuration: WindowSnapshot["configuration"],
): boolean {
  return (
    configuration?.status === "error" &&
    configuration.error === "SETTINGS_NOT_CREATED"
  );
}

/** Why a page shows no settings. */
export function unavailableText(
  configuration: WindowSnapshot["configuration"],
): string {
  return notCreated(configuration)
    ? NOT_CREATED
    : "Settings are unavailable. Refresh the current state before making changes.";
}
