import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";

export const intention = (kind: string, workspaceId = "") =>
  `settings:${kind}:${workspaceId}`;

/** Show a correlated observation without rewriting the original lost reply. */
export function observedResult(intent: Intent): Intent {
  return intent.observedGuide ? { ...intent, ...intent.observedGuide } : intent;
}

export function settledEdit(
  result: Intent | "unretained" | null,
  snapshot: WindowSnapshot,
) {
  if (!result || result === "unretained") return null;
  // A read answered this write: the window's own record says so.
  const current = snapshot.intents[result.id];
  if (
    result.guideOperationId &&
    current?.guideOperationId !== result.guideOperationId
  )
    return null;
  if (current?.savedValueRead || current?.guide?.step === "stop")
    return observedResult(current);
  if (!result.id.startsWith("settings:computer.apply-workspace-edit:"))
    return null;
  return current &&
    current !== result &&
    (current.state === "applied" || current.state === "refused")
    ? current
    : null;
}
// Evidence carries a revision, but no request ID. If another facade intent
// changed during a picker/preview, do not attribute its evidence to our action.
export function soleIntent(
  before: WindowSnapshot,
  after: WindowSnapshot,
  kind: string,
  id = intention(kind),
): boolean {
  return Object.entries(after.intents).every(
    ([key, value]) =>
      key === id ||
      before.intents[key] === value ||
      (key === "settings:setup.progress:" &&
        [
          "computer.choose-workspace",
          "computer.add-workspace",
          "computer.remove-workspace",
        ].includes(kind) &&
        value.state === "applied"),
  );
}
