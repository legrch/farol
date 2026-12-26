import type { WindowSnapshot } from "./contract";
import {
  canRecheckUpdateAdmission,
  updateOutcomeUnresolved,
  type InstalledUpdateView,
} from "../../modules/release/contract/installed";

const confirmedBrowserBlocks = new Set([
  "UPDATE_BROWSER_OPEN",
  "UPDATE_BROWSER_BUSY",
  "UPDATE_BROWSER_DRAFT",
  "UPDATE_BROWSER_STATE_UNKNOWN",
]);

/** Install and Relaunch closes tabs and drafts itself: while it is offered,
 * those two holds leave the owner nothing to do. Every other hold is shown. */
export function installClearsHold(update: InstalledUpdateView): boolean {
  return (
    update.phase === "ready" &&
    (update.blockedBy === "UPDATE_BROWSER_OPEN" ||
      update.blockedBy === "UPDATE_BROWSER_DRAFT")
  );
}

/** Only explicit installation confirmation may interrupt browser activity. */
export function isConfirmedBrowserBlock(
  code: string | null | undefined,
): boolean {
  return typeof code === "string" && confirmedBrowserBlocks.has(code);
}

/** Known pre-dispatch refusals permit fresh admission, never a guard bypass. A
 * helper that did nothing may be asked again, but only by the owner:
 * `confirmable` of domain/update/refusal.go. */
export function confirmedRestartAllowed(update: InstalledUpdateView): boolean {
  return (
    update.phase === "ready" &&
    (update.blockedBy === null ||
      isConfirmedBrowserBlock(update.blockedBy) ||
      update.blockedBy === "UPDATE_HELPER_NOT_STARTED" ||
      canRecheckUpdateAdmission(update.blockedBy))
  );
}

/** Display preserves every version component, including legacy beta identity. */
export function updateVersionLabel(version: string): string {
  return version.replace(/^(\d+\.\d+\.\d+)-owner\.beta\.(\d+)$/u, "$1 beta $2");
}

/** Presentation only; the release owner still rechecks every command. */
export function updateCheckAllowed(update: InstalledUpdateView): boolean {
  return (
    // The window's own failed read of the status: a check reads it again.
    (update.phase === "unavailable" &&
      (update.code === "UPDATE_STATUS_UNAVAILABLE" ||
        update.code === "UPDATE_STATE_INVALID")) ||
    update.phase === "idle" ||
    update.phase === "available" ||
    (update.phase === "failed" && !update.recoveryRequired) ||
    (update.phase === "ready" &&
      update.blockedBy !== null &&
      canRecheckUpdateAdmission(update.blockedBy))
  );
}

export function automaticUpdateEnabled(
  update: WindowSnapshot["update"],
): boolean {
  const preference = update.automaticUpdatePreference;
  return (
    preference?.status === "confirmed" &&
    preference.enabled &&
    preference.scope === "download-and-install"
  );
}

export function automaticUpdateAvailable(snapshot: WindowSnapshot): boolean {
  const update = snapshot.update;
  const intent = snapshot.intents["update-automatic-downloads"];
  const quitIntent = snapshot.intents["update-install-on-quit"];
  return (
    snapshot.environment === "preview" &&
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    Boolean(snapshot.buildId) &&
    update.automaticUpdatePreference?.status === "confirmed" &&
    intent?.state !== "pending" &&
    intent?.state !== "unknown" &&
    quitIntent?.state !== "pending" &&
    quitIntent?.state !== "unknown" &&
    snapshot.intents.update?.state !== "pending" &&
    snapshot.intents.update?.state !== "unknown" &&
    update.phase !== "unavailable" &&
    update.phase !== "checking" &&
    update.phase !== "downloading" &&
    update.phase !== "applying" &&
    !(update.phase === "failed" && updateOutcomeUnresolved(update.code)) &&
    !(
      update.phase === "ready" &&
      updateOutcomeUnresolved(update.blockedBy) &&
      !isConfirmedBrowserBlock(update.blockedBy)
    )
  );
}
