// What the frame decides without drawing.
import { engineDown } from "../../../../src/pkg/ipc/runtime";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import type { connectionPresentation } from "../computer/connection/model";
import type { setupChecklist } from "../pages/setup/checklist";
import { updateVersionLabel } from "../release/update/model";

/** The update button of the sidebar; null where there is none. */
export function updateButton(update: WindowSnapshot["update"]) {
  const label =
    update.phase === "available"
      ? "Update available"
      : update.phase === "ready"
        ? update.deferred
          ? "Update downloaded, saved for later"
          : "Update ready"
        : update.phase === "failed"
          ? "Update needs attention"
          : update.phase === "downloading" || update.phase === "applying"
            ? "Update in progress"
            : null;
  if (!label) return null;
  // The dot on the update button says this much without a word.
  const unseen =
    "notice" in update && update.notice && !update.notice.seen
      ? ", not seen yet"
      : "";
  const version =
    update.phase === "available" || update.phase === "ready"
      ? updateVersionLabel(update.version)
      : null;
  return {
    label,
    name: `${label}${unseen}`,
    title:
      version === null ? `${label}${unseen}` : `${label}: ${version}${unseen}`,
    description: version === null ? undefined : `Version ${version}`,
    version,
    icon: update.phase === "failed" ? "attention" : "download",
    unseen: Boolean(unseen),
  };
}

/** How many setup steps are finished, and whether the sidebar says so. */
export function setupCount(
  snapshot: WindowSnapshot,
  progress: ReturnType<typeof setupChecklist>,
  connection: ReturnType<typeof connectionPresentation>,
) {
  const { entries } = progress;
  const ready = entries.filter(
    (entry) => entry.liveState === "verified",
  ).length;
  const shown =
    !progress.completed &&
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    snapshot.configuration?.status === "ready" &&
    !connection.checking &&
    !entries.some((entry) => entry.liveState === "pending") &&
    ready < entries.length;
  return { shown, ready, total: entries.length };
}

/** The installed build, as the sidebar tells it. */
export function versionDetails(snapshot: WindowSnapshot) {
  const version = snapshot.installedVersion;
  if (!version) return null;
  return {
    version: version.version,
    text: [
      `Farol ${version.version}${snapshot.environment === "dev" ? " · Dev" : snapshot.environment === "owner-preview" ? " · Owner Preview" : ""}`,
      ...(version.buildVersion ? [`Build ${version.buildVersion}`] : []),
      `Built ${new Date(version.builtAt).toLocaleString("en-US")}`,
      `Source ${version.sourceCommit.slice(0, 12)}${version.sourceDirty ? " (dirty)" : ""}`,
      ...(snapshot.buildId ? [`Build ID ${snapshot.buildId}`] : []),
    ].join("\n"),
  };
}

/** Where Back and Forward lead: the window's history, or the chat's page. */
export function travelAllowed(snapshot: WindowSnapshot) {
  const { destination, browserHistory } = snapshot;
  const page =
    destination.area === "chatgpt" &&
    browserHistory?.taskId === destination.taskId
      ? browserHistory
      : undefined;
  return {
    back: Boolean(snapshot.back || page?.back),
    forward: Boolean(snapshot.forward || page?.forward),
  };
}

/** What a window that is not current says of itself. */
export function staleSentence(snapshot: WindowSnapshot): string | null {
  const { status } = snapshot;
  // The engine explains a stale window only when it was just read.
  if (
    status === "current" ||
    (status === "stale" && engineDown(snapshot.engine) && !snapshot.readFailed)
  )
    return null;
  return status === "starting"
    ? "Connecting to Farol…"
    : status === "incompatible"
      ? "This renderer and host could not agree on their schema."
      : status === "unavailable"
        ? "Farol state is unavailable."
        : "State is stale. Observe current state before changing access.";
}
