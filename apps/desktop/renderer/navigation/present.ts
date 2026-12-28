// Whether the embedded ChatGPT page has to be shown, and what its reply says.
import type { z } from "zod";
import type { ProductConfigurationResultSchema } from "../../../../src/pkg/product-settings/contract";
import { browserPresentationAllowed } from "../../../../src/ui/renderer/command-eligibility";
import type {
  Intent,
  WindowSnapshot,
} from "../../../../src/ui/renderer/contract";

/** The intent for a parsed (or malformed) browser presentation reply. */
export function presentBrowserReply(
  intention: string,
  parsed: z.ZodSafeParseResult<
    z.infer<typeof ProductConfigurationResultSchema>
  >,
): Intent {
  if (!parsed.success)
    return {
      id: intention,
      state: "unknown",
      code: "CONFIGURATION_OUTCOME_UNKNOWN",
    };
  // Transport compatibility only: do not adopt settings, readiness or
  // authority from a browser presentation acknowledgement.
  return {
    id: intention,
    state: parsed.data.ok ? "applied" : "refused",
    code: parsed.data.ok ? null : parsed.data.error,
  };
}

/** The refusal for a browser presentation that cannot proceed, if any. */
export function presentBrowserEarly(
  state: WindowSnapshot,
  intention: string,
): Intent | null {
  if (state.destination.area !== "chatgpt")
    return {
      id: intention,
      state: "refused",
      code: "CHATGPT_PRESENTATION_UNAVAILABLE",
    };
  if (state.route === "loaded" || state.destination.taskId !== "")
    return { id: intention, state: "applied", code: null };
  // Own unresolved/failed opens retain their evidence and latch. An old
  // applied sign-in intent is no reason to hide the retained document.
  if (ownOpenUnsettled(state))
    return {
      id: intention,
      state: "refused",
      code: "CHATGPT_PRESENTATION_UNAVAILABLE",
    };
  return null;
}

/** An own browser or sign-in open that has not cleanly applied. */
export function ownOpenUnsettled(state: WindowSnapshot): boolean {
  return ["chatgpt.open-browser", "chatgpt.open-sign-in"].some((kind) => {
    const intent = state.intents[`settings:${kind}:`];
    return intent && intent.state !== "applied";
  });
}

/** Whether a presentation should open the browser after navigation. */
export function browserPresentationDue(
  state: WindowSnapshot,
  disposed: boolean,
  booting: boolean,
): boolean {
  return !(
    disposed ||
    booting ||
    !browserPresentationAllowed(state) ||
    state.destination.area !== "chatgpt" ||
    (state.destination.connectionCheckReturn === true &&
      [
        "settings:connector.verify-app:",
        "settings:connector.verify-separate-app:",
      ].some((id) => state.intents[id]?.state === "pending")) ||
    state.route === "loaded" ||
    state.destination.taskId !== "" ||
    state.intents["settings:chatgpt.present-browser:"] ||
    ownOpenUnsettled(state)
  );
}
