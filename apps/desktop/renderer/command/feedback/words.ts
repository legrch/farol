// What the outcome of a command says. No React here: the operations and the
// models of an entity load it.
import type { Intent } from "../../contract/intent";
import { folderRefusal } from "../../computer/folder/refusals";
import {
  connectionRefusal,
  connectorRefusal,
} from "../../computer/connection/refusals";
import { openBrowserRefusal } from "../../chat/session/words";
import { folderLimitRefusal } from "../../computer/folder/limit";
import {
  workspaceRootChangeRemedy,
  workspaceCheckRefusalReason,
} from "../../computer/folder/root";
import { STOPPED_BY_OWNER } from "../../computer/connection/cancel";
import { fencesNothing } from "../admission/export";
import { unconfirmedStop, STOP_UNCONFIRMED } from "./stop";
import { savedCaveat } from "../../computer/settings/held";
import {
  everyStepRefusal,
  NOT_CHANGED,
  NOT_SAVED,
  SETTINGS_UNUSABLE,
} from "../../computer/settings/refusals";
import { shownByRead } from "./saved";

/** Why a change of the folders or of the connection was not made. */
export function changeRefusal(
  result: Intent | null | undefined,
): string | null {
  return folderRefusal(result) ?? connectionRefusal(result);
}
/** The sentence written for a refusal's code, for the command that drew it. */
export function writtenRefusal(result: Intent): string | null {
  if (result.state !== "refused") return null;
  if (result.code === "CLAUDE_FOLDER_NOT_APPROVED")
    return "Add this folder to Farol first.";
  if (result.code === "CLAUDE_FOLDER_REQUIRED")
    return "Choose a folder to allow access.";
  const kind = result.id.split(":")[1] ?? "";
  return (
    (kind === "claude" ? NOT_CHANGED[result.code ?? ""] : null) ??
    (kind === "chatgpt.open-browser"
      ? openBrowserRefusal(result.code)
      : null) ??
    connectorRefusal(result.code) ??
    folderLimitRefusal(result) ??
    (/^computer\.guide-folder$/u.test(kind)
      ? workspaceRootChangeRemedy(result.code)
      : null) ??
    (/^computer\./u.test(kind)
      ? workspaceCheckRefusalReason(result.code)
      : null)
  );
}
export function actionFeedback(result: Intent): string {
  if (result.state === "pending") return "Saving or checking…";
  if (result.code === "MODEL_CONFIG_ROLLBACK_UNKNOWN")
    return "The outcome of the model settings rollback is unknown. Do not repeat it.";
  if (result.supportFile)
    return (
      `Saved ${result.supportFile.fileName} · ${result.supportFile.bytes} bytes.` +
      (result.supportFile.withoutCore
        ? " Farol's core was not running, so the report holds no log and no settings."
        : "")
    );
  // The last word of a folder change that Go gave no connection back.
  if (
    result.guide?.code === STOPPED_BY_OWNER ||
    (result.cancelled && result.code === STOPPED_BY_OWNER)
  )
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
  if (
    unconfirmedStop(result) ||
    (result.guide?.step === "stop" && result.state === "unknown")
  )
    return STOP_UNCONFIRMED;
  if (result.guideOperationId && !result.guide && result.state === "unknown")
    return "Farol could not confirm the workspace change. Refresh status to check its result. Do not repeat the action.";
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
