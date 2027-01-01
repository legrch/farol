import type { ProductConfigurationCommand } from "../../../ipc/configuration/contract";
import type { ConfigurationOutcome } from "../../command/outcome";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

/**
 * The operation ID whose undelivered-result record may be cleared now that
 * its outcome reached the owner, or null.  Only a confirmed reply about the
 * very operation that is still pending counts: a lost or malformed reply
 * leaves the record in place so the edit is observed, never repeated.
 */
export function workspaceEditToAcknowledge(
  command: ProductConfigurationCommand,
  outcome: ConfigurationOutcome,
): string | null {
  if (
    command.kind !== "computer.apply-workspace-edit" &&
    command.kind !== "computer.observe-workspace-edit"
  ) {
    return null;
  }
  if (outcome.kind === "unconfirmed") return null;
  const snapshot = outcome.result.snapshot;
  const pending =
    snapshot.status === "ready" ? snapshot.settings.computer.pendingEdit : null;
  if (
    outcome.result.offered !== command.operationId ||
    pending?.operationId !== command.operationId
  )
    return null;
  if (outcome.kind === "applied") {
    return outcome.result.evidence?.kind === "computer.workspace-mutation" &&
      outcome.result.evidence.operationId === command.operationId &&
      outcome.result.evidence.workspaceId === pending.workspaceId
      ? command.operationId
      : null;
  }
  return command.operationId;
}

/**
 * The owner-facing sentence for a guarded edit that was refused because the
 * replacement would lose something, or whose outcome is unknown; null for any
 * other refusal.  Unknown is never "not applied": the change may already be in
 * the file, Farol never repeats it, and whatever the helper could not put back
 * is kept beside the file rather than deleted.  A sentence carries no path or
 * content.
 */
export function workspaceEditRefusalMessage(code: string): string | null {
  if (code === "WORKSPACE_METADATA_NOT_KEPT")
    return "Edit not applied · the file has permissions, flags or attributes that a replacement could not keep, so Farol left it untouched.";
  if (code !== "WORKSPACE_MUTATION_OUTCOME_UNKNOWN") return null;
  return "Edit outcome unknown · the change may already be in the file. Farol will not repeat it and deleted nothing: any version it could not put back stays in a hidden .farol-stage folder beside the file. Check the file before editing it again.";
}

const editReceipt =
  /^(?:settings:computer\.apply-workspace-edit|observe):(.+)$/u;
// An edit of unknown outcome whose delivery is recorded leaves only the saved
// file mark, which fences by itself. The edit stays unknown.
export function deliveredUnknownEdit(intent: Intent, snapshot: WindowSnapshot) {
  const operationId = editReceipt.exec(intent.id)?.[1];
  return (
    intent.state === "unknown" &&
    intent.code === "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" &&
    operationId !== undefined &&
    snapshot.deliveredEdits?.includes(operationId) === true
  );
}
