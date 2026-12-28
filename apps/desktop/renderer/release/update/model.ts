// What may be done with an update now, and what the panel and the sheet show of
// it. The two views word it differently; both sets of words are here.
import {
  canRecheckUpdateAdmission,
  updateOutcomeUnresolved,
  type InstalledUpdateView,
} from "../../../../../src/modules/release/contract/installed";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import {
  updateHoldMessage,
  updateResultMessage,
} from "../../../../../src/ui/update-block-message";
import type { UpdatesState } from "../../../ipc/release/updates";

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

// The sheet: inside the shell, over the whole window snapshot. In recovery mode
// it only shows what an unfinished installation recorded.

const updateSheetTitles: Record<InstalledUpdateView["phase"], string> = {
  available: "Update available",
  ready: "Ready to install",
  failed: "The update did not finish",
  checking: "Checking for updates",
  downloading: "Downloading update",
  applying: "Restarting to update",
  unavailable: "Updates unavailable",
  idle: "Update status",
};

export function sheetTitle(
  snapshot: WindowSnapshot,
  recoveryMode: boolean,
): string {
  const update = snapshot.update;
  const intent = snapshot.intents.update;
  return recoveryMode
    ? "Update recovery"
    : update.phase === "downloading" && update.progress?.stage === "verifying"
      ? "Checking update"
      : intent?.state === "unknown"
        ? "Update status unconfirmed"
        : intent?.state === "pending" && update.phase === "idle"
          ? "Checking for updates"
          : snapshot.status !== "current"
            ? "Update status unconfirmed"
            : update.phase === "idle" && update.checkedAt !== null
              ? "You’re up to date"
              : update.phase === "failed" &&
                  updateOutcomeUnresolved(update.code)
                ? "Update result not confirmed"
                : update.phase === "failed" &&
                    update.code === "UPDATE_NETWORK_FAILURE"
                  ? "Update network request failed"
                  : updateSheetTitles[update.phase];
}

export function sheetSentence(
  snapshot: WindowSnapshot,
  recoveryMode: boolean,
): string | null {
  const update = snapshot.update;
  const intent = snapshot.intents.update;
  const recovery = update.phase === "failed" && update.recoveryRequired;
  return !recoveryMode && snapshot.status !== "current"
    ? "Update status could not be confirmed."
    : recoveryMode && !recovery
      ? "No interrupted update needs recovery."
      : update.phase === "ready"
        ? `Version ${updateVersionLabel(update.version)} is ready to install.${
            update.installsByItself && !update.blockedBy
              ? " Farol installs it by itself when idle."
              : ""
          }`
        : update.phase === "available"
          ? `Version ${updateVersionLabel(update.version)} is available to download.`
          : update.phase === "failed"
            ? update.code === "UPDATE_ROLLED_BACK" &&
              !update.recoveryRequired &&
              snapshot.installedVersion
              ? `The update didn't finish. Farol ${snapshot.installedVersion.version} is still installed and works.`
              : updateResultMessage(
                  "failed",
                  update.recoveryRequired,
                  update.code,
                  update.retryAt,
                )
            : update.phase === "unavailable"
              ? updateResultMessage("unavailable", false, update.code)
              : update.phase === "applying"
                ? `Applying version ${update.version}…`
                : update.phase === "checking"
                  ? "Checking for updates…"
                  : update.phase === "downloading"
                    ? updateDownloadMessage(update)
                    : intent?.state === "unknown"
                      ? "Update status could not be confirmed."
                      : intent?.state === "pending"
                        ? "Checking update status…"
                        : update.checkedAt === null
                          ? "Update availability has not been checked."
                          : null;
}

/** The hold on a ready version, where it leaves the owner something to do. */
export function sheetIssue(
  snapshot: WindowSnapshot,
  recoveryMode: boolean,
): Readonly<{ alert: boolean; title: string; text: string }> | null {
  const update = snapshot.update;
  if (recoveryMode || update.phase !== "ready") return null;
  const blockedBy = update.blockedBy;
  if (!blockedBy || installClearsHold(update)) return null;
  const allowed = confirmedRestartAllowed(update);
  const held = updateHoldMessage(blockedBy, update.installsByItself);
  return {
    alert: !allowed,
    title: allowed ? "Restart postponed" : "Update needs attention",
    text:
      allowed && !isConfirmedBrowserBlock(blockedBy)
        ? `The last restart did not begin. ${held} You can try again.`
        : held,
  };
}

/** A button that is absent here is not drawn. */
export function sheetButtons(
  snapshot: WindowSnapshot,
  recoveryMode: boolean,
): Readonly<{
  dismiss?: Readonly<{ label: string }> | undefined;
  skip?: Button;
  later?: Button;
  download?: Button;
  restart?: Button;
  /** The sheet may be closed here without touching the update. */
  localDismiss: boolean;
}> {
  const update = snapshot.update;
  const intent = snapshot.intents.update;
  const disabled =
    snapshot.status !== "current" ||
    intent?.state === "pending" ||
    intent?.state === "unknown";
  const recovery = update.phase === "failed" && update.recoveryRequired;
  const release =
    !recoveryMode && (update.phase === "available" || update.phase === "ready");
  const localDismiss =
    !release ||
    disabled ||
    ((update.phase === "available" || update.phase === "ready") &&
      update.deferred);
  const dismiss =
    localDismiss && update.phase !== "applying"
      ? {
          label: recoveryMode
            ? recovery
              ? "Cancel"
              : "Done"
            : update.phase === "idle"
              ? "Done"
              : update.phase === "failed" || update.phase === "unavailable"
                ? "Dismiss"
                : "Continue working",
        }
      : undefined;
  if (
    recoveryMode ||
    (update.phase !== "available" && update.phase !== "ready")
  )
    return { dismiss, localDismiss };
  const later = { disabled: disabled || update.deferred || !update.offer };
  return update.phase === "available"
    ? {
        dismiss,
        localDismiss,
        skip: { disabled: disabled || !update.offer },
        later,
        download: { disabled: disabled || !update.offer },
      }
    : {
        dismiss,
        localDismiss,
        later: { disabled: disabled || !update.offer },
        restart: { disabled: disabled || !confirmedRestartAllowed(update) },
      };
}
