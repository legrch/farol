// What a Ping says, and what holds one back, without drawing.
import { engineDown } from "../../../ipc/shell/runtime";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { State } from "./ping";

// Why a refused Ping sent nothing.
const causes: Readonly<Record<string, string>> = {
  CHATGPT_TASK_IN_PROGRESS: "ChatGPT is busy with another check or task.",
  CHATGPT_COMPOSER_DRAFT_PRESENT: "the composer already has a draft.",
  CHATGPT_ROUTE_UNAVAILABLE: "the ChatGPT page did not open.",
  CHATGPT_PAGE_UNREACHABLE: "the ChatGPT page did not open.",
  CHATGPT_SIGN_IN_REQUIRED: "ChatGPT is signed out.",
  SETTINGS_UNAVAILABLE: "Farol could not read its settings.",
  CONNECTOR_APP_TARGET_REQUIRED: "no ChatGPT app is chosen in Setup.",
  CHATGPT_APP_SELECTION_MISSING: "the app chosen in Setup was not found.",
  CHATGPT_APP_SELECTION_AMBIGUOUS: "the app selection was ambiguous.",
  CHATGPT_APP_SELECTION_CONFLICT: "another app is selected.",
  CHATGPT_APP_SELECTION_LOST: "the chosen app left the composer.",
  CHATGPT_COMPOSER_UNAVAILABLE: "no ChatGPT composer was found.",
  CHATGPT_UI_UNRECOGNIZED: "Farol did not recognize the ChatGPT page.",
  CHATGPT_SUBMIT_UNAVAILABLE: "the ChatGPT page changed before Send.",
  CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT: "the ChatGPT page changed before Send.",
};
function refusal(code: string | null): string {
  // The window itself held it back.
  if (code === null) return "Nothing was sent: Farol is not ready to send.";
  return Object.hasOwn(causes, code)
    ? `Nothing was sent: ${causes[code]}`
    : "Nothing was sent. You can try again.";
}

export const pingText = (state: State): string => {
  if (state.phase === "sending") return "Sending…";
  if (state.phase === "done") return "Sent. Look at the answer in ChatGPT.";
  if (state.phase === "unknown")
    return "Not known whether the message was sent. Look in ChatGPT before you ping again.";
  return state.phase === "refused" ? refusal(state.code) : "";
};

/** A refusal that ends by itself once ChatGPT's other work does. */
export const busyPingRefusal = (code: string | null): boolean =>
  code === "CHATGPT_TASK_IN_PROGRESS";

/** What stopped a Ping that was refused. */
export const pingRefusalText = refusal;

/** What holds a Ping back, when the window can tell: its one cause, or none. */
export function pingCause(snapshot: WindowSnapshot): string | null {
  // The engine's own notice speaks for itself.
  if (engineDown(snapshot.engine)) return null;
  if (snapshot.status === "starting" || snapshot.runtime === "starting")
    return "Farol is still starting.";
  if (
    snapshot.status !== "current" ||
    snapshot.runtime !== "ready" ||
    !snapshot.buildId
  )
    return "Farol could not read the current status.";
  return snapshot.configuration?.status !== "ready"
    ? "Farol could not read the current settings."
    : null;
}
