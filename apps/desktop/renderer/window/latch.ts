import {
  fencesNothing,
  FLOW_STOP_INTENT,
  isStop,
  EARLIER_CLIENT_ENDING,
  unconfirmedStop,
} from "../../../../src/ui/renderer/command-eligibility";
import { displayCode, refused, unknown } from "../kit/intent";
import type {
  Intent,
  WindowSnapshot,
} from "../../../../src/ui/renderer/contract";

/**
 * Only a digest survives an uncertain result; never retain credentials or
 * private command bodies in the intention map.
 */
export async function fingerprint(payload: unknown): Promise<string> {
  const bytes = new TextEncoder().encode(JSON.stringify(payload));
  const digest = await crypto.subtle.digest("SHA-256", bytes);
  return Array.from(new Uint8Array(digest), (byte) =>
    byte.toString(16).padStart(2, "0"),
  ).join("");
}

/** Publish one intention's current result, keeping every other intention. */
export function intentPatch(
  state: WindowSnapshot,
  key: string,
  result: Intent,
): Partial<WindowSnapshot> {
  return { intents: { ...state.intents, [key]: result } };
}

/**
 * The patch installed with a new latch. A settings intention also records its
 * check order; `sequence` is that order, or null for any other key.
 */
export function pendingPatch(
  state: WindowSnapshot,
  key: string,
  sequence: number | null,
): Partial<WindowSnapshot> {
  return {
    intents: {
      ...state.intents,
      [key]: { id: key, state: "pending", code: null, inFlight: true },
    },
    ...(sequence !== null
      ? { setupCheckOrder: { ...state.setupCheckOrder, [key]: sequence } }
      : {}),
  };
}

/** Whether a dispatched key joins the setup-check ordering. */
export function ordersSetupCheck(key: string): boolean {
  return key.startsWith("settings:");
}

/** The code of a task Cancel whose click may have run, unconfirmed. */
export const TASK_CANCEL_UNCONFIRMED = "TASK_CANCEL_FAILED";

/**
 * The result to record for a key once a command settles. A refused Stop or
 * task Cancel says nothing of an earlier one that may have run, so it never
 * replaces that unconfirmed result, save the refusal that no further Stop can
 * get past: the owner has to read it. A refused task Cancel
 * touched nothing on the page: the main process answers a click it ran with a
 * success or `TASK_CANCEL_FAILED`, never a refusal, whatever happens to its
 * save afterwards. Only a verified answer may resolve the earlier one.
 * `earlier` is the key's intent as it stood before the command.
 */
export function keepsUnconfirmedCancel(
  earlier: Intent | undefined,
  result: Intent,
): Intent {
  return earlier &&
    (unconfirmedStop(earlier) ||
      (earlier.state === "unknown" &&
        earlier.code === TASK_CANCEL_UNCONFIRMED)) &&
    result.state === "refused" &&
    !(isStop(result.id) && result.code === "AUTHORITY_STOP_UNFINISHED")
    ? { id: earlier.id, state: earlier.state, code: earlier.code }
    : result;
}

/**
 * A settled result keeps its latch only while its outcome is unknown, except
 * for the owner's Stop, which may be pressed again and Go settles, and for a
 * Cancel whose click is unconfirmed: a repeat that is dispatched clicks
 * nothing, since a turn gets one Stop. The window offers none, and the result
 * itself stays unknown and retained either way. An export fences nothing, so
 * an unknown one does not hold the next. A start or Stop that only waited for
 * an earlier connection's client holds no latch either: its command stays
 * fenced until Go says that client closed, and is then pressed again.
 */
export function releasesLatch(
  result: Intent,
  retainSettlement: boolean,
): boolean {
  if (retainSettlement) return false;
  return (
    result.state !== "unknown" ||
    result.code === TASK_CANCEL_UNCONFIRMED ||
    result.code === EARLIER_CLIENT_ENDING ||
    isStop(result.id) ||
    fencesNothing(result.id)
  );
}

/**
 * A confirmed Stop of the owner answers the folder flow's before it, whose own
 * end was not known: nothing of that one is left to say.
 */
export function answeredFlowStopPatch(
  state: WindowSnapshot,
): Partial<WindowSnapshot> | null {
  if (state.intents[FLOW_STOP_INTENT]?.state !== "unknown") return null;
  const intents = { ...state.intents };
  delete intents[FLOW_STOP_INTENT];
  return { intents };
}

/** The unknown intent an acknowledged edit restores for its original submit. */
export function settledOriginalPatch(
  state: WindowSnapshot,
  acknowledged: {
    submitted: { intention: string };
    state: Intent["state"];
    code: string | null;
  },
): Partial<WindowSnapshot> | null {
  const original = state.intents[acknowledged.submitted.intention];
  if (original?.state !== "unknown") return null;
  return {
    intents: {
      ...state.intents,
      [original.id]: {
        id: original.id,
        state: acknowledged.state,
        code: acknowledged.code,
      },
    },
  };
}

/** The unknown intent for a deep test whose conversation is unconfirmed. */
export function deepTestUnconfirmedPatch(
  state: WindowSnapshot,
  operationId: string,
): Partial<WindowSnapshot> | null {
  const key = `deep-test:run:${operationId}`;
  const current = state.intents[key];
  if (current && current.state !== "pending" && current.state !== "unknown")
    return null;
  return {
    intents: {
      ...state.intents,
      [key]: {
        id: key,
        state: "unknown",
        code: "CHATGPT_CONVERSATION_UNCONFIRMED",
      },
    },
  };
}

/** A dispatcher result with its code made displayable; the state is kept. */
export function displayable(result: Intent): Intent {
  return {
    ...result,
    code: result.code === null ? null : displayCode(result.code),
  };
}

/** An uncertain transport outcome is unknown, never refused or retryable. */
export function commandOutcomeUnknown(key: string): Intent {
  return unknown(key, "COMMAND_OUTCOME_UNKNOWN");
}

/**
 * A retained intention answered by a different payload is a conflict, never a
 * replay. Null means the digests match and the retained promise is the answer.
 */
export function payloadConflict(
  key: string,
  retainedDigest: string,
  digest: string,
): Intent | null {
  return retainedDigest === digest
    ? null
    : refused(key, "INTENTION_PAYLOAD_CONFLICT");
}

/** The refusal for a command whose digest could not be computed. */
export function bindingUnavailable(key: string): Intent {
  return refused(key, "COMMAND_BINDING_UNAVAILABLE");
}

/** A command arriving after disposal, or outside its admitting state. */
export function admissionRefusal(
  key: string,
  disposed: boolean,
  admitted: boolean,
): Intent | null {
  if (disposed) return refused(key, "WINDOW_OBSERVATION_CLOSED");
  if (!admitted) return refused(key, "CURRENT_STATE_REQUIRED");
  return null;
}

/** The refusal a command receives when its state changed before it ran. */
export function staleAdmissionRefusal(key: string): Intent {
  return refused(key, "CURRENT_STATE_REQUIRED");
}
