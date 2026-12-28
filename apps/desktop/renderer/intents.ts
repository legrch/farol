// What a command of the pages is called and what its outcome says. No React here:
// the operations and the models of an entity load it.
import { folderLimitRefusal } from "./computer/folder/limit";
import { chatGptPreSubmitRemedy } from "./computer/check/remedy";
import {
  connectorRefusal,
  connectionRefusal,
} from "./computer/connection/refusals";
import { SIGN_IN_PAGE_NOT_READY, signInOpenSaid } from "./chat/session/words";
import {
  SETTINGS_UNUSABLE,
  everyStepRefusal,
  NOT_SAVED,
} from "./computer/settings/refusals";
import {
  workspaceCheckRefusalReason,
  workspaceRootChangeRemedy,
} from "./computer/folder/root";
import { STOPPED_BY_OWNER } from "./computer/connection/cancel";
import { fencesNothing } from "./command/export";
import { shownByRead } from "./command/saved";
import { STOP_UNCONFIRMED, unconfirmedStop } from "./command/stop";
import type { Intent } from "./contract/intent";
import type { WindowSnapshot } from "./contract/snapshot";
import { folderRefusal } from "./computer/folder/refusals";
import { savedCaveat } from "./computer/settings/held";

export const intention = (kind: string, workspaceId = "") =>
  `settings:${kind}:${workspaceId}`;
export function settledEdit(
  result: Intent | "unretained" | null,
  snapshot: WindowSnapshot,
) {
  if (!result || result === "unretained") return null;
  // A read answered this write: the window's own record says so.
  const current = snapshot.intents[result.id];
  if (current?.savedValueRead) return current;
  if (!result.id.startsWith("settings:computer.apply-workspace-edit:"))
    return null;
  return current &&
    current !== result &&
    (current.state === "applied" || current.state === "refused")
    ? current
    : null;
}
/** Why a change of the folders or of the connection was not made. */
export function changeRefusal(
  result: Intent | null | undefined,
): string | null {
  return folderRefusal(result) ?? connectionRefusal(result);
}
/** The sentence written for a refusal's code, for the command that drew it. */
export function writtenRefusal(result: Intent): string | null {
  if (result.state !== "refused") return null;
  const kind = result.id.split(":")[1] ?? "";
  if (kind === "chatgpt.open-browser") {
    if (result.code === "CHATGPT_SIGN_IN_IN_PROGRESS")
      return signInOpenSaid(false);
    if (result.code === "CHATGPT_ROUTE_UNAVAILABLE")
      return SIGN_IN_PAGE_NOT_READY;
  }
  return (
    connectorRefusal(result.code) ??
    folderLimitRefusal(result.code) ??
    (/^computer\.(?:verify-workspace|check-folder)$/u.test(kind)
      ? workspaceRootChangeRemedy(result.code)
      : null) ??
    (/^computer\./u.test(kind)
      ? workspaceCheckRefusalReason(result.code)
      : null) ??
    (/^connector\.(?:verify|test)/u.test(kind)
      ? chatGptPreSubmitRemedy(result.code)
      : null)
  );
}
export function actionFeedback(result: Intent): string {
  if (result.state === "pending") return "Saving or checking…";
  if (result.supportFile)
    return (
      `Saved ${result.supportFile.fileName} · ${result.supportFile.bytes} bytes.` +
      (result.supportFile.withoutCore
        ? " Farol's core was not running, so the report holds no log and no settings."
        : "")
    );
  // The last word of a folder change that Go gave no connection back.
  if (result.cancelled && result.code === STOPPED_BY_OWNER)
    return "Saved. This Mac stays disconnected, as you left it.";
  // Closing the dialog of a support file is no failure.
  if (result.cancelled || result.code === "SUPPORT_EXPORT_CANCELLED")
    return "Cancelled.";
  // However an export's answer was lost, it may be saved again after a look.
  if (
    result.code === "SUPPORT_EXPORT_OUTCOME_UNKNOWN" ||
    (result.state === "unknown" && fencesNothing(result.id))
  )
    return "Farol could not confirm that the support file was saved. It may already be there: look in the folder you chose before saving again.";
  // No other try or folder makes a report smaller.
  if (result.code === "SUPPORT_EXPORT_TOO_LARGE")
    return "Farol cannot save a support file: the report is too large.";
  // Of a support file nothing else needs checking before the next try.
  if (result.state === "refused" && fencesNothing(result.id))
    return "The support file was not saved. Try again, or choose another folder.";
  if (unconfirmedStop(result)) return STOP_UNCONFIRMED;
  const always = savedCaveat(result) ?? everyStepRefusal(result);
  if (always) return always;
  const unsaved = NOT_SAVED[result.code ?? ""];
  if (unsaved) return unsaved;
  if (result.code === "SETTINGS_WRITE_FAILED")
    return shownByRead(result)
      ? "Farol could not confirm that this change was saved. Refresh status to see what is saved."
      : "Farol could not confirm the last action, and reading the settings cannot show it. Do not repeat it.";
  if (result.state === "unknown")
    return "Farol could not confirm the last action. Refresh its saved result before continuing; do not repeat it.";
  const kept = changeRefusal(result);
  if (kept) return kept;
  const own = writtenRefusal(result);
  if (own) return own;
  if (result.state === "refused" && result.code === "SETTINGS_UNAVAILABLE")
    return SETTINGS_UNUSABLE;
  if (result.state === "refused")
    return "The action could not be completed. Check the setup guide before trying again.";
  return "Saved.";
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
    ([key, value]) => key === id || before.intents[key] === value,
  );
}
