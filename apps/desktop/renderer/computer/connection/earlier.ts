// The client of an earlier connection that a Stop or a start waited for.
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Intent } from "../../contract/intent";
import { isStop } from "../../command/feedback/stop";

// What a Stop or a start says where an earlier connection's client was still
// open. Go asks about it by itself; the window says only what Go told it.
const earlierClientSentences = {
  closing: {
    stop: "The previous connection is still closing. Farol checks again by itself.",
    start:
      "The previous connection is still closing. You may start again when it has closed.",
  },
  open: {
    stop: "The previous connection has not closed, and Farol has stopped checking. Restarting your Mac ends it.",
    start:
      "The previous connection has not closed, and Farol has stopped checking. Restarting your Mac ends it.",
  },
  closed: {
    stop: "The previous connection has closed.",
    start: "The previous connection has closed. You may start again.",
  },
} as const;
export const EARLIER_CLIENT_ENDING = "CONNECTOR_EARLIER_CLIENT_ENDING";

/**
 * The sentence for a Stop or start result with that code, null where the code is
 * another or Go says nothing of that client any more.
 */
export function earlierClientSentence(
  code: string | null | undefined,
  ofStop: boolean,
  snapshot: WindowSnapshot,
): string | null {
  const configuration = snapshot.configuration;
  const phase =
    configuration?.status === "ready" ? configuration.earlierClient : undefined;
  if (code !== EARLIER_CLIENT_ENDING || !phase) return null;
  return earlierClientSentences[phase][ofStop ? "stop" : "start"];
}

/** That sentence for the first of these results that has one. */
export function earlierClientSaid(
  results: readonly Intent[],
  snapshot: WindowSnapshot,
): string | null {
  for (const { id, code } of results) {
    const said = earlierClientSentence(code, isStop(id), snapshot);
    if (said) return said;
  }
  return null;
}

// Such a result once Go says the client closed and the Stop it owed for it is
// done: the receipt and its rows keep their outcome, fence nothing more and are
// no unresolved action.
export function earlierClientClosed(
  result: Readonly<{ code: string | null }>,
  snapshot: WindowSnapshot,
) {
  const configuration = snapshot.configuration;
  return (
    result.code === EARLIER_CLIENT_ENDING &&
    configuration?.status === "ready" &&
    configuration.earlierClient === "closed" &&
    !configuration.settings.setup.connect.outcomeUnknown
  );
}
