// The conversation the window holds, in the place where it was opened.
import type { MutableRefObject } from "react";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { acknowledge } from "./acknowledge";
import { follow } from "./follow";
import { fenced, sameWindow, type Outcome } from "./model";
import { observe } from "./observe";
import { ReadConversation } from "./reading";
import type { ReadConversationState } from "./state";
import { unappliedSentence, unknownResult } from "./words";

/** What the place keeps for every action it sends, this conversation's too. */
export type Held = Readonly<{
  busy: MutableRefObject<boolean>;
  pending: boolean;
  uncertain: boolean;
  message: string;
  setPending(pending: boolean): void;
  setUncertain(uncertain: true): void;
  setMessage(message: string): void;
}>;

const notApplied = () => new Error("READ_CONVERSATION_NOT_APPLIED");

export function ActiveConversation({
  conversation,
  snapshot,
  facade,
  held,
}: Readonly<{
  conversation: ReadConversationState;
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  held: Held;
}>) {
  const { busy, pending, uncertain, message } = held;
  const latest = conversation.turns.at(-1)!;

  /** false where nothing was sent; throws where it was sent and not applied. */
  async function perform(
    ask: (sending: () => void) => Promise<Outcome>,
  ): Promise<boolean> {
    if (busy.current || uncertain) return false;
    let sent = false;
    try {
      const outcome = await ask(() => {
        sent = true;
        busy.current = true;
        held.setPending(true);
      });
      if (outcome.kind === "skipped") return false;
      if (outcome.kind === "lost") {
        held.setUncertain(true);
        held.setMessage(unknownResult);
        throw notApplied();
      }
      if (outcome.result.state === "unknown") held.setUncertain(true);
      if (outcome.result.state !== "applied") {
        held.setMessage(unappliedSentence(outcome.result));
        throw notApplied();
      }
      return true;
    } finally {
      if (sent) {
        busy.current = false;
        held.setPending(false);
      }
    }
  }
  // An observation not sent is only skipped; an owner's action not sent fails.
  const sent = async (ask: (sending: () => void) => Promise<Outcome>) => {
    if (!(await perform(ask))) throw notApplied();
  };

  return (
    <section
      className="settings-group"
      aria-label={
        conversation.origin === "typed"
          ? "Active Chat conversation"
          : "Read-only Chat conversation"
      }
    >
      <ReadConversation
        title={
          conversation.origin === "typed"
            ? "Chat conversation"
            : "Read conversation"
        }
        drafts={facade.conversationDraft}
        view={latest.view}
        text={latest.text}
        history={conversation.turns.slice(0, -1)}
        busy={pending}
        blocked={
          uncertain || fenced(snapshot) || !sameWindow(conversation, snapshot)
        }
        onObserve={async () => {
          await perform((sending) => observe(facade, sending));
        }}
        onAcknowledge={() => sent((sending) => acknowledge(facade, sending))}
        onFollow={(prompt) =>
          sent((sending) => follow(facade, prompt, sending))
        }
      />
      {message && <p role="status">{message}</p>}
    </section>
  );
}
