// Who may act on the open conversation, without drawing.
import {
  ReadConversationPromptSchema,
  type ReadConversationView,
} from "../../../../../src/pkg/product-settings/conversation";
import { fencingIntents } from "../../../../../src/ui/renderer/command-eligibility";
import type {
  Intent,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import type { ReadConversationState } from "./state";

/** What became of one action: not sent, answered, or sent with no answer. */
export type Outcome =
  | Readonly<{ kind: "skipped" }>
  | Readonly<{ kind: "answered"; result: Intent }>
  | Readonly<{ kind: "lost" }>;

export function settings(snapshot: WindowSnapshot) {
  return snapshot.configuration?.status === "ready"
    ? snapshot.configuration.settings
    : null;
}

export function fenced(snapshot: WindowSnapshot): boolean {
  const value = settings(snapshot);
  return (
    snapshot.status !== "current" ||
    !value ||
    fencingIntents(snapshot).some(
      (intent) => intent.state === "pending" || intent.state === "unknown",
    ) ||
    Boolean(
      value.setup.chatgpt.outcomeUnknown ||
      (snapshot.readConversation?.origin !== "typed" &&
        (value.computer.pendingEdit ||
          Object.values(value.setup).some(
            (step) => "outcomeUnknown" in step && step.outcomeUnknown,
          ) ||
          value.connectors.secureMcp.runtime?.state === "outcome_unknown")),
    )
  );
}

/** Whether the conversation was opened under this build and configuration. */
export function sameWindow(
  conversation: ReadConversationState,
  snapshot: WindowSnapshot,
): boolean {
  return (
    conversation.buildId === snapshot.buildId &&
    conversation.revision === settings(snapshot)?.revision
  );
}

// Go ended these turns without sending their message. Nothing is left to observe.
const unsentCodes: readonly string[] = ["NOT_DISPATCHED", "SEND_NOT_SENT"];
const turnLimit = 31;

export function observable(
  view: ReadConversationView | null,
  known: boolean,
  paused: boolean,
): boolean {
  const unsent = Boolean(
    view?.result && unsentCodes.includes(view.result.code),
  );
  return Boolean(view && known && !view.released && !unsent && !paused);
}

/** Whether a result waits for its acknowledgement. */
export function offered(view: ReadConversationView | null): boolean {
  return Boolean(
    view?.hasResult &&
    view.result &&
    !view.result.acknowledged &&
    !view.deliveryAcknowledged,
  );
}

export function full(history: readonly unknown[]): boolean {
  return history.length >= turnLimit;
}

export function followable(
  input: Readonly<{
    view: ReadConversationView | null;
    known: boolean;
    history: readonly unknown[];
    paused: boolean;
    composing: boolean;
    text: string;
  }>,
): boolean {
  return Boolean(
    input.view?.followReady &&
    input.known &&
    !full(input.history) &&
    !input.paused &&
    !input.composing &&
    ReadConversationPromptSchema.safeParse(input.text).success,
  );
}
