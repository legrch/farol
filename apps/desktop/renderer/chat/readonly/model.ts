// What may be done with the preview of one file, without drawing.
import { folderAccessChecked } from "../../../ipc/computer/access";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { settings } from "../conversation/model";

export const preparePrefix = "chat-readonly:prepare:";
const discardPrefix = "chat-readonly:discard:";

type Retained = NonNullable<WindowSnapshot["readPreview"]>;

export const discardIntention = (preview: Retained): string =>
  `${discardPrefix}${preview.prepareIntention}:${preview.value.operationId}`;
export const accountIntention = (
  action: "inspect" | "approve",
  preview: Retained,
): string =>
  `chat-readonly:${action}:${preview.prepareIntention}:${preview.value.operationId}`;
export const sendIntention = (operationId: string): string =>
  `chat-readonly:send:${operationId}`;

/** Only the decision correlated to this click can offer another Send. */
export function sendableAgain(submission: Intent): boolean {
  if (submission.state !== "refused") return false;
  return (
    (submission.readPreview?.next === "busy" &&
      submission.code === "CHATGPT_CONVERSATION_BUSY") ||
    (submission.readPreview?.next === "send" &&
      submission.code === "CHATGPT_CONVERSATION_REFUSED")
  );
}

/**
 * The engine answered that it does not know yet whether the preview is gone, or
 * that it was busy. It takes a preview back once, so asking again is no second
 * discard. A lost answer keeps its one attempt.
 */
export function discardableAgain(attempt: Intent): boolean {
  return (
    attempt.state === "refused" &&
    (attempt.code === "CHATGPT_TASK_REQUIRES_REVIEW" ||
      attempt.code === "CHATGPT_TASK_IN_PROGRESS" ||
      attempt.code === "AUTHORITY_CHANGE_IN_PROGRESS" ||
      attempt.code === "SETTINGS_UNAVAILABLE" ||
      attempt.code === "CHATGPT_TASK_JOURNAL_FAILED")
  );
}

export function verifiedWorkspace(
  snapshot: WindowSnapshot,
  workspaceId: string,
) {
  const value = settings(snapshot);
  const workspace = value?.computer.workspaces.find(
    (item) => item.workspaceId === workspaceId,
  );
  const check = value?.setup.computer.verified;
  // Mirror the existing prepare boundary, including its single verified folder.
  // A saved access badge is presentation evidence, never an authority grant.
  return value &&
    workspace?.access === "read" &&
    snapshot.buildId &&
    check?.workspaceId === workspaceId &&
    check.configRevision === value.computer.generation &&
    folderAccessChecked(value, workspace, snapshot.buildId) &&
    value.setup.chatgpt.verified
    ? workspace
    : null;
}

export function unresolvedPrepare(snapshot: WindowSnapshot): boolean {
  return Object.values(snapshot.intents).some((intent) => {
    if (!intent.id.startsWith(preparePrefix)) return false;
    // One that needs review holds nothing here: the engine takes back what it
    // left before it prepares another.
    if (intent.state === "refused")
      return [
        "CHATGPT_TASK_PREVIEW_PENDING",
        "CHATGPT_TASK_IN_PROGRESS",
      ].includes(intent.code ?? "");
    return !Object.values(snapshot.intents).some(
      (discard) =>
        (discard.id.startsWith(`${discardPrefix}${intent.id}:`) &&
          discard.state === "applied") ||
        (discard.readPreview?.next === "dropped" &&
          discard.readPreview.prepareIntention === intent.id),
    );
  });
}

function discarded(snapshot: WindowSnapshot, operationId: string): boolean {
  if (
    snapshot.intents[sendIntention(operationId)]?.readPreview?.next ===
    "dropped"
  )
    return true;
  const suffix = `:${operationId}`;
  return Object.values(snapshot.intents).some((intent) => {
    if (
      intent.state !== "applied" ||
      !intent.id.startsWith(`${discardPrefix}${preparePrefix}`) ||
      !intent.id.endsWith(suffix)
    )
      return false;
    const prepareId = intent.id.slice(discardPrefix.length, -suffix.length);
    return snapshot.intents[prepareId]?.state === "applied";
  });
}

/** The preview evidence a confirmed Discard has not retired. */
export function previewEvidence(snapshot: WindowSnapshot) {
  const evidence = snapshot.evidence;
  // A successful exact Discard can leave evidence behind when its response
  // snapshot loses the request-order race. Project only that operation away;
  // refused/unknown intents and other operations remain visible and fenced.
  return evidence?.value.kind === "chatgpt.readonly-task-preview" &&
    !discarded(snapshot, evidence.value.operationId)
    ? evidence
    : null;
}

// A replacement can still acknowledge Discard for the old preview.
export function sameEngine(snapshot: WindowSnapshot, preview: Retained) {
  return (preview.engineRestarts ?? 0) === (snapshot.engineRestarts ?? 0);
}

/** The retained preview that may be acted on now. */
export function boundPreview(snapshot: WindowSnapshot) {
  const retained = snapshot.readPreview;
  return snapshot.status === "current" &&
    retained &&
    retained.prepareIntention.startsWith(preparePrefix) &&
    retained.revision === settings(snapshot)?.revision &&
    retained.buildId === snapshot.buildId &&
    snapshot.intents[retained.prepareIntention]?.state === "applied" &&
    snapshot.intents[retained.evidenceIntention]?.state === "applied" &&
    !discarded(snapshot, retained.value.operationId) &&
    verifiedWorkspace(snapshot, retained.value.workspaceId)
    ? retained
    : null;
}

/** A retained preview may still be visible after its authority has expired. */
export function previewControls(snapshot: WindowSnapshot) {
  const current = boundPreview(snapshot);
  const preview = current?.value;
  // The controller retains correlated receipts across component remounts. It
  // cannot recover an operation from a different window or backend lifetime.
  const visibleEvidence = snapshot.readPreview ?? previewEvidence(snapshot);
  const visiblePreview =
    visibleEvidence?.value.kind === "chatgpt.readonly-task-preview"
      ? visibleEvidence.value
      : null;
  const submission = visiblePreview
    ? snapshot.intents[sendIntention(visiblePreview.operationId)]
    : undefined;
  const retained = unresolvedPrepare(snapshot) || visiblePreview !== null;
  const discardAttempt = current && snapshot.intents[discardIntention(current)];
  const discardAttempted = Boolean(
    submission?.readPreview?.next === "given" ||
    (discardAttempt && !discardableAgain(discardAttempt)),
  );
  const accountAttempted = (action: "inspect" | "approve") =>
    Boolean(current && snapshot.intents[accountIntention(action, current)]);

  return {
    preview,
    visiblePreview,
    revision: visibleEvidence?.revision,
    submission,
    retained,
    discardAttempted,
    discarding: Boolean(discardAttempt),
    replaced: Boolean(current && !sameEngine(snapshot, current)),
    inspectAttempted: accountAttempted("inspect"),
    approveAttempted: accountAttempted("approve"),
  };
}
