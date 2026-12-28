// What a page may send now.
import { commandAllowed } from "../../../../src/ui/renderer/command-eligibility";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import type { useSettingsFeedback } from "../feedback";
import { settledEdit } from "../intents";
import type { Actions } from "../page";

/** What this window keeps of its pages' commands. */
export type Receipts = ReturnType<typeof useSettingsFeedback>;

export const retained = (feedback: Receipts, current: WindowSnapshot) =>
  Object.values(feedback.intents).map(
    (intent) => settledEdit(intent, current) ?? intent,
  );

// A lost receipt holds everything but the owner's Stop, what takes access away
// and the support export, which holds and is held by nothing besides its own
// pending run.
export function permitted(
  feedback: Receipts,
  current: WindowSnapshot,
  ...[
    kind,
    workspaceId,
    reduces = kind === "computer.remove-workspace",
  ]: Parameters<Actions["allowed"]>
): boolean {
  return (
    (kind === "support.export" ||
      kind === "connector.stop" ||
      reduces ||
      !feedback.unretained) &&
    commandAllowed(
      current,
      kind,
      workspaceId,
      retained(feedback, current),
      reduces,
    )
  );
}
