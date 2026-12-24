// Codes of the checks that have no text of their own here: each surface tells
// them with its general sentence, or with its own wording before this is asked.
export const generalCheckCodes: readonly string[] = [
  "CHATGPT_CONVERSATION_UNCONFIRMED",
  "CHATGPT_TASK_JOURNAL_FAILED",
  "CHATGPT_TASK_RESULT_NOT_FOUND",
  "CHATGPT_TASK_RESULT_UNREAD",
  "CONNECTION_CHECK_ALREADY_ATTEMPTED",
  "CONNECTION_CHECK_BLOCKED",
  "CONNECTION_CHECK_OWNER_CHANGED",
  "CONNECTION_CHECK_SETUP_UNRESOLVED",
  "CONNECTOR_ALREADY_RUNNING",
  "CONNECTOR_APP_VERIFICATION_ALREADY_ATTEMPTED",
  "CONNECTOR_APP_VERIFICATION_BEFORE_SUBMIT_FAILED",
  "CONNECTOR_APP_VERIFICATION_OWNER_CONSENT_REQUIRED",
  "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
  "CONNECTOR_APP_VERIFICATION_STATE_UNAVAILABLE",
  "CONNECTOR_APP_VERIFICATION_UNAVAILABLE",
  "CONNECTOR_ATTACHMENT_INVALID",
  "SETTINGS_INPUT_INVALID",
  "SETTINGS_NOT_SAVED",
  "SETTINGS_UNAVAILABLE",
];

export const SIGN_IN_PAGE_NOT_READY =
  "The ChatGPT page was not ready. Open ChatGPT, let it finish loading, then check sign-in again.";
export function signInOpenSaid(setupDone: boolean): string {
  return `Sign-in is already open in ChatGPT. Finish there${setupDone ? "" : ", then check it in Setup"}.`;
}

/** What a refused connection change says where its code tells more. */
export function connectorRefusal(
  code: string | null | undefined,
): string | null {
  if (code === "CONNECTOR_CREDENTIAL_STORE_FAILED")
    return "Farol could not use the key storage on this Mac.";
  if (code === "CONNECTOR_POLLING_EXPIRED")
    return "The connection started, but its health check did not finish. The connection is not confirmed.";
  if (code === "CONNECTOR_START_LIMIT")
    return "Farol has started the connection too many times in ten minutes, so it did not try again. Wait up to ten minutes, then connect again.";
  return null;
}

export function chatGptPreSubmitRemedy(code: string | null): string | null {
  if (code === "CONNECTION_CHECK_PREREQUISITES_REQUIRED") {
    return "Ping was not sent: open the ChatGPT page in Farol (composer ready), then try Ping again. A Connected tunnel alone is not enough if the page is not ready. Folder access problems do not block Ping.";
  }
  if (code === "CONNECTION_CHECK_HOST_NOT_READY") {
    return "Ping was not sent: Farol is not ready to send it right now (starting, closing, updating, another check still running, or its settings could not be read). Try again in a moment; if this keeps happening, open Setup.";
  }
  if (code === "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP") {
    return "Ping was not sent: this Mac is not set up for ChatGPT yet. Finish Connect this Mac in Setup, then try Ping again.";
  }
  if (code === "CONNECTOR_APP_TARGET_REQUIRED") {
    return "No ChatGPT app is chosen for this connection. Nothing was sent. Check its name in Setup under Add to ChatGPT, choose Save app name, then run the check again.";
  }
  if (code === "CONNECTION_CHECK_RUNTIME_NOT_RUNNING") {
    return "Ping was not sent: the connection to this Mac is not running. Use Connect this Mac in Setup to start it, then try Ping again.";
  }
  if (code === "CONNECTOR_APP_VERIFICATION_NOT_READY") {
    return "This test was refused before Send because Farol could not confirm all current app, tunnel, runtime and Computer prerequisites. Setup can be complete while a current attachment is missing. Nothing was sent. Check the connection, then try again.";
  }
  if (code === "CHATGPT_SIGN_IN_REQUIRED") {
    return "ChatGPT is signed out. Nothing was sent. Sign in on the ChatGPT page, then run the check again.";
  }
  if (
    code === "CHATGPT_ROUTE_UNAVAILABLE" ||
    code === "CHATGPT_PAGE_UNREACHABLE"
  ) {
    return "The ChatGPT page was not ready. Nothing was sent. Open ChatGPT, let it finish loading, then run the check again.";
  }
  if (code === "CHATGPT_TASK_IN_PROGRESS") {
    return "ChatGPT was busy with another check or task. Nothing was sent. Run the check again when it finishes.";
  }
  if (
    code === "CHATGPT_SUBMIT_UNAVAILABLE" ||
    code === "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"
  ) {
    return "The ChatGPT page changed before Send. Nothing was sent. Stay on the chat, then run the check again.";
  }
  if (code === "CHATGPT_APP_SELECTION_MISSING") {
    return "Farol could not select the app chosen in Setup. Nothing was sent. Check its exact name and availability in ChatGPT before running the check again.";
  }
  if (code === "CHATGPT_APP_SELECTION_AMBIGUOUS") {
    return "Message blocked before send because the app selection was ambiguous. Keep exactly one chip for the app chosen in Setup before trying again.";
  }
  if (code === "CHATGPT_APP_SELECTION_CONFLICT") {
    return "Message blocked before send because another app is selected. Remove it and select the app chosen in Setup; Farol did not switch apps automatically.";
  }
  if (code === "CHATGPT_APP_SELECTION_LOST") {
    return "The app chosen in Setup disappeared from the composer before send. Nothing was sent. Check the selection before trying again.";
  }
  if (code === "CHATGPT_COMPOSER_UNAVAILABLE") {
    return "Could not send: Farol found no ChatGPT composer to type the message into. Nothing was sent. Open a chat in the ChatGPT page, then try again.";
  }
  if (code === "CHATGPT_UI_UNRECOGNIZED") {
    return "Could not send: Farol did not recognize ChatGPT's composer or Send button. Nothing was sent. Try again; if this keeps happening, ChatGPT's page may have changed.";
  }
  if (code === "CHATGPT_COMPOSER_DRAFT_PRESENT") {
    return "Message blocked before send because the composer already had text. Your draft was preserved; finish or clear it, then retry.";
  }
  if (code === "CHATGPT_TEMPORARY_CHAT_REQUIRED") {
    return "Nothing was sent. Farol could not confirm the Temporary Chat this check needs in its ChatGPT window. Your history and draft were left unchanged. If ChatGPT is still loading in Farol, wait until it has finished, then try again.";
  }
  if (code === "CHATGPT_INSTANT_MODEL_REQUIRED") {
    return "Nothing was sent. Farol could not confirm Instant as the selected model for this check.";
  }
  return null;
}
