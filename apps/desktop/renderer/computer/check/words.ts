// What a Ping says, and what holds one back, without drawing.
import { engineDown } from "../../../../../src/pkg/ipc/runtime";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { chatGptPreSubmitRemedy } from "../../../../../src/ui/remedy";
import type { State, Steps } from "./ping";

// "Sent · temporary: yes · model: Instant · personalization: set". The Ping is
// a success with notes: a step that could not be done never stops it.
const modelWord: Readonly<Record<Steps["model"], string>> = {
  instant: "Instant",
  instant_unavailable: "Instant unavailable",
  other_model: "other",
  model_unrecognized: "not recognized",
};
export const connectionCheckStepsText = (steps: Steps): string =>
  `Sent · temporary: ${steps.temporary === "temporary" ? "yes" : "no"} · model: ${modelWord[steps.model]} · personalization: ${steps.personalization}`;
export const pingText = (state: State): string => {
  if (state.phase === "preparing" || state.phase === "testing")
    return "Pinging ChatGPT in a temporary chat…";
  if (state.phase === "done")
    return state.steps
      ? `ChatGPT reached this Mac. ${connectionCheckStepsText(state.steps)}`
      : "ChatGPT reached this Mac.";
  if (state.phase === "unknown")
    return "Could not confirm that ChatGPT reached this Mac. You can ping again.";
  if (state.phase === "refused") {
    if (busyPingRefusal(state.code))
      return "ChatGPT is busy with another check or task. Nothing was sent. Try again when it finishes.";
    // Persistent: pinging again hits the same refusal, so name the remedy.
    if (state.code === "CONNECTION_CHECK_SETUP_UNRESOLVED")
      return "A Setup connection step has an unconfirmed outcome. Nothing was sent. Resolve it in Setup first; pinging again will not clear it.";
    if (state.code === "CONNECTION_CHECK_ALREADY_ATTEMPTED")
      return "This one-time setup challenge was already used by an earlier check. Nothing was sent. In Setup under Connect this Mac, choose Disconnect, then Connect. Then ping again.";
    if (state.code === "CONNECTION_CHECK_BLOCKED")
      return "Farol's check record refused this ping. Nothing was sent. If this keeps happening, quit and reopen Farol.";
    return (
      chatGptPreSubmitRemedy(state.code) ??
      "Could not send the ping. You can try again."
    );
  }
  return "";
};

/** A refusal that ends by itself once ChatGPT's other work does. */
export const busyPingRefusal = (code: string | null): boolean =>
  code === "CHATGPT_TASK_IN_PROGRESS" || code === "CONNECTION_CHECK_PENDING";

/** What stopped a Ping that was refused. */
export const pingRefusalText = (code: string | null): string =>
  pingText({ phase: "refused", code, operationId: null });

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

/** What a refused Full check action is called, by what was asked of it. */
export const deepTestNames: Readonly<Record<string, string>> = {
  run: "The Full check",
  status: "Reading the Full check results",
  ack: "Confirming the Full check result",
};
