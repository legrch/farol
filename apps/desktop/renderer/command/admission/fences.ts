// What still holds a command: an outcome nobody knows, or one under way.
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Intent } from "../../contract/intent";
import { fencesNothing } from "./export";
import { conflicts, intentDependency, type Dependency } from "./depends";
import { setupCompletionChecks } from "../../checkpoint/completion";
import { connectorRuntimeUncertain } from "../../../ipc/configuration/uncertainty";
import {
  attemptOutgrown,
  recoverable,
} from "../../computer/connection/recovery";
import { deliveredUnknownEdit } from "../../computer/folder/delivery";
import { keepsOwnAttempt } from "../../computer/check/attempt";

/** The window's intentions that may hold something else up. */
export function fencingIntents(snapshot: WindowSnapshot): Intent[] {
  return Object.values(snapshot.intents).filter(
    (intent) => !fencesNothing(intent.id) && !intent.savedValueRead,
  );
}

export function dependencyFences(
  snapshot: WindowSnapshot,
  target: Dependency,
  local: readonly Intent[] = [],
  observingAttachment = false,
  recovering = false,
  // Leaves out the saved unknown file outcome, which fences everything else.
  settlingFileMark = false,
  // Told each intention that makes the outcome unknown.
  holds?: (intent: Intent) => void,
) {
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  const attachmentConfirmed = setupCompletionChecks(settings, {
    buildId: snapshot.buildId ?? "",
    current:
      snapshot.status === "current" &&
      snapshot.runtime === "ready" &&
      snapshot.update.phase !== "applying",
    signInObservation: snapshot.signInObservation ?? null,
    signInCheck: snapshot.setupSignInCheck ?? null,
  }).attachment;
  let pending = false;
  let unknown = Boolean(
    settings &&
    // The hold of an undelivered edit ends with its folder.
    (settings.computer.workspaces.some(
      (workspace) =>
        workspace.workspaceId === settings.computer.pendingEdit?.workspaceId,
    ) ||
      (!settlingFileMark && settings.setup.computer.outcomeUnknown) ||
      // A recoverable credential fence is the connect fence alone; an
      // uncertain runtime still refuses through the explicit term below.
      (!recovering && connectorRuntimeUncertain(settings)) ||
      (target === "attachment" &&
        !observingAttachment &&
        settings.setup.connect.outcomeUnknown) ||
      settings.setup.hosts.outcomeUnknown ||
      settings.setup.verify.outcomeUnknown ||
      settings.connectors.secureMcp.runtime?.state === "outcome_unknown" ||
      (settings.setup.chatgpt.outcomeUnknown && conflicts("chat", target))),
  );
  const inspect = (intent: Intent, key = intent.id, retained = true) => {
    if (fencesNothing(intent.id) || intent.savedValueRead) return;
    if (attemptOutgrown(intent, snapshot, local)) return;
    if (deliveredUnknownEdit(intent, snapshot)) return;
    if (recovering && intent.state !== "pending" && recoverable(intent)) return;
    // A writer may return a refusal after an uncertain save/read-back. A
    // refused receipt is not proof that its publication never happened.
    if (intent.code === "SETTINGS_WRITE_FAILED") {
      unknown = true;
      holds?.(intent);
    }
    if (intent.state !== "pending" && intent.state !== "unknown") return;
    // SETTINGS_WRITE_FAILED was fenced above. External Send uncertainty alone
    // is not an unrelated Settings write uncertainty.
    if (key === intent.id && keepsOwnAttempt(key)) return;
    let source =
      key === intent.id && retained ? intentDependency(intent.id) : "shared";
    if (
      source === "attachment" &&
      intent.state === "unknown" &&
      !(
        (settings?.connectors.secureMcp.appVerificationPending === true ||
          attachmentConfirmed) &&
        intent.code === "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
      )
    )
      source = "shared";
    // A matching current receipt qualifies today's fact without rewriting the
    // earlier Send's history. Readback may inspect that fact, never replay Send.
    if (
      source === "attachment" &&
      intent.state === "unknown" &&
      intent.code === "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN" &&
      (observingAttachment || attachmentConfirmed)
    )
      return;
    if (!conflicts(source, target)) return;
    pending ||= intent.state === "pending";
    unknown ||= intent.state === "unknown";
    if (intent.state === "unknown") holds?.(intent);
  };
  Object.entries(snapshot.intents).forEach(([key, intent]) =>
    inspect(intent, key),
  );
  local.forEach((intent) =>
    inspect(
      intent,
      intent.id,
      intent.state !== "unknown" ||
        snapshot.intents[intent.id]?.state === "unknown",
    ),
  );
  return { pending, unknown };
}
