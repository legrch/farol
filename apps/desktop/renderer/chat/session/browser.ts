// When the embedded page may be shown.
import type { Kind } from "../../command/admission/kind";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Intent } from "../../contract/intent";

/** The commands that only show the embedded page. */
export function showsBrowser(kind: Kind): boolean {
  return kind === "chatgpt.open-browser" || kind === "chatgpt.present-browser";
}

// A known shell can present its isolated browser without Computer or Settings
// readiness. This grants no configuration, task, Send or sign-in authority.
export function browserPresentationAllowed(snapshot: WindowSnapshot): boolean {
  return (
    snapshot.buildId !== null &&
    snapshot.status !== "starting" &&
    snapshot.status !== "incompatible" &&
    snapshot.update.phase !== "applying"
  );
}

const presentation = "settings:chatgpt.present-browser:";
/** Whether the page may be shown now: it is not being shown already. */
export function browserMayShow(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
): boolean {
  return (
    browserPresentationAllowed(snapshot) &&
    ![snapshot.intents[presentation], ...local].some(
      (intent) =>
        intent?.id === presentation &&
        (intent.state === "pending" || intent.state === "unknown"),
    )
  );
}
