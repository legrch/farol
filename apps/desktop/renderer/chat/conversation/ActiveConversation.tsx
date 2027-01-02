// The conversation the window holds, in the place where it was opened.
import type { usePending } from "../pending";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { acknowledge } from "./acknowledge";
import { follow } from "./follow";
import { sameWindow, type Outcome } from "./model";
import { observe } from "./observe";
import { ReadConversation } from "./ReadConversation";
import type { ReadConversationState } from "./state";
import { unappliedSentence, unknownResult } from "./words";

export type Held = Pick<
  ReturnType<typeof usePending>,
  "pending" | "blocked" | "message" | "perform"
>;

const notApplied = () => new Error("READ_CONVERSATION_NOT_APPLIED");

export function ActiveConversation({
  conversation,
  snapshot,
  facade,
  actions,
}: Readonly<{
  conversation: ReadConversationState;
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  actions: Held;
}>) {
  const { pending, blocked, message } = actions;
  const latest = conversation.turns.at(-1)!;

  /** false where nothing was sent; throws where it was sent and not applied. */
  async function perform(
    ask: (sending: () => void) => Promise<Outcome>,
  ): Promise<boolean> {
    const outcome = await actions.perform(ask, (reply) => {
      if (reply.kind === "lost") return unknownResult;
      return reply.result.state === "applied"
        ? null
        : unappliedSentence(reply.result);
    });
    if (outcome.kind === "skipped") return false;
    if (outcome.kind === "lost" || outcome.result.state !== "applied")
      throw notApplied();
    return true;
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
        blocked={blocked || !sameWindow(conversation, snapshot)}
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
