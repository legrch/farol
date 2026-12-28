// What may be done with an update now, and what the panel, the recovery sheet and
// the General page show of it. The views word it differently; all their words are
// here.
import {
  canRecheckUpdateAdmission,
  updateOutcomeUnresolved,
  type InstalledUpdateView,
} from "../../../../../src/modules/release/contract/installed";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { updateHoldMessage, updateResultMessage } from "./words";
import type { UpdatesState } from "../../../ipc/release/updates";

/** What the owner may ask of the update. */
export type UpdateAction =
  | "check"
  | "download"
  | "skip"
  | "later"
  | "restart"
  | "restart-confirmed"
  | "notice-seen";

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

/** Whether a command of the update, any of the four, is still open. */
export function updateCommandState(
  intents: WindowSnapshot["intents"],
): "unknown" | "pending" | null {
  const states = [
    "update",
    "update-notice",
    "update-automatic-downloads",
    "update-install-on-quit",
  ].map((key) => intents[key]?.state);
  return states.includes("unknown")
    ? "unknown"
    : states.includes("pending")
      ? "pending"
      : null;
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

type DownloadView = Extract<InstalledUpdateView, { phase: "downloading" }>;

export function updateDownloadMessage(update: DownloadView): string {
  return update.progress?.stage === "verifying"
    ? "Checking the downloaded update. You can keep working."
    : "Downloading update in the background. Keep working.";
}

type Button = Readonly<{ disabled: boolean }>;

// The panel: the native window, which sees only the projected updater facts.

export function panelTitle(state: UpdatesState): string {
  const projection = state.status === "ready" ? state.projection : null;
  const update = projection?.update;
  return !update
    ? "Updates unavailable"
    : update.phase === "failed" && updateOutcomeUnresolved(update.code)
      ? "Update result not confirmed"
      : projection?.outcome === "unknown"
        ? "Update status unconfirmed"
        : update.phase === "available"
          ? "A new version is available"
          : update.phase === "ready"
            ? "Ready to install"
            : update.phase === "checking"
              ? "Checking for updates"
              : update.phase === "downloading"
                ? "Downloading update"
                : update.phase === "applying"
                  ? "Restarting to update"
                  : update.phase === "failed"
                    ? "The update did not finish"
                    : update.phase === "unavailable"
                      ? "Updates unavailable"
                      : update.phase === "idle" && update.checkedAt !== null
                        ? "You’re up to date"
                        : "Farol Updates";
}

export function panelSentence(
  update: InstalledUpdateView | undefined,
): string | null {
  if (!update)
    return "The update owner is unavailable. Return to Farol to inspect the retained operation.";
  if (update.phase === "available" || update.phase === "ready")
    return `Farol ${updateVersionLabel(update.version)} is ${
      update.phase === "ready" ? "ready to install" : "available to download"
    }.`;
  if (update.phase === "failed")
    return updateResultMessage(
      "failed",
      update.recoveryRequired,
      update.code,
      update.retryAt,
    );
  if (update.phase === "unavailable")
    return update.code === "UPDATE_NOT_INSTALLED"
      ? "Update checks are available in an installed Farol."
      : updateResultMessage("unavailable", false, update.code);
  if (update.phase === "downloading") return updateDownloadMessage(update);
  return update.phase === "idle" && update.checkedAt === null
    ? "Update availability has not been checked."
    : null;
}

/** Install and Relaunch closes tabs and drafts itself, nothing else. */
export function panelHold(
  update: InstalledUpdateView | undefined,
): string | null {
  return update?.phase === "ready" &&
    update.blockedBy &&
    !installClearsHold(update)
    ? updateHoldMessage(update.blockedBy, update.installsByItself)
    : null;
}

export function panelDisabled(
  state: UpdatesState,
  kind: keyof Extract<
    UpdatesState,
    { status: "ready" }
  >["projection"]["allowed"],
): boolean {
  return (
    state.status !== "ready" || state.pending || !state.projection.allowed[kind]
  );
}

/** A button that is absent here is not drawn. */
export function panelButtons(state: UpdatesState): Readonly<{
  skip?: Button;
  later?: Button;
  download?: Button;
  restart?: Button;
  check?: Button;
  recovery?: Button;
}> {
  const update = state.status === "ready" ? state.projection.update : null;
  if (!update) return {};
  if (update.phase === "available" || update.phase === "ready") {
    const later = {
      disabled: panelDisabled(state, "later") || !update.offer,
    };
    return update.phase === "available"
      ? {
          skip: { disabled: panelDisabled(state, "skip") || !update.offer },
          later,
          download: {
            disabled: panelDisabled(state, "download") || !update.offer,
          },
        }
      : {
          later,
          restart: { disabled: panelDisabled(state, "restart-confirmed") },
        };
  }
  return {
    ...(update.phase !== "downloading" && update.phase !== "applying"
      ? { check: { disabled: panelDisabled(state, "check") } }
      : {}),
    ...(update.phase === "failed" && update.recoveryRequired
      ? { recovery: { disabled: panelDisabled(state, "recovery") } }
      : {}),
  };
}

export function panelClose(update: InstalledUpdateView | undefined): string {
  return update?.phase === "idle" && update.checkedAt !== null
    ? "Done"
    : "Close";
}

// The sheet: inside the shell, over the whole window snapshot. It only shows
// what an unfinished installation recorded.

export function recoverySentence(snapshot: WindowSnapshot): string {
  const update = snapshot.update;
  return update.phase === "failed" && update.recoveryRequired
    ? updateResultMessage("failed", true, update.code, update.retryAt)
    : "No interrupted update needs recovery.";
}

export function recoveryDismiss(update: InstalledUpdateView): string {
  return update.phase === "failed" && update.recoveryRequired
    ? "Cancel"
    : "Done";
}

// The General page: the preference and the check its owner starts there.

/** What is said under the preference, and whether it is told as a status. */
export function preferenceNotice(
  snapshot: WindowSnapshot,
): Readonly<{ text: string; status: boolean }> | null {
  const preference = snapshot.update.automaticUpdatePreference;
  const updateIntent = snapshot.intents["update-automatic-downloads"];
  const quitIntent = snapshot.intents["update-install-on-quit"];
  if (
    preference?.status === "unknown" ||
    updateIntent?.state === "unknown" ||
    quitIntent?.state === "unknown"
  )
    return {
      text: "The update preference could not be confirmed. Wait for its saved result before changing it again.",
      status: true,
    };
  if (preference?.status !== "confirmed")
    return {
      text: "The update preference is unavailable in this session.",
      status: false,
    };
  if (updateIntent?.state === "refused")
    return { text: "The update preference could not be saved.", status: true };
  return null;
}

// The reason the check gave, as the update sheet says it.
export function checkResultSentence(
  state: Intent["state"],
  update: InstalledUpdateView,
): string {
  if (state === "applied") return "Update check completed.";
  if (state === "unknown")
    return "The update check could not be confirmed. Do not repeat it.";
  if (update.phase === "failed")
    return updateResultMessage(
      "failed",
      update.recoveryRequired,
      update.code,
      update.retryAt,
    );
  return update.phase === "unavailable"
    ? updateResultMessage("unavailable", false, update.code)
    : "The update check could not be completed.";
}
