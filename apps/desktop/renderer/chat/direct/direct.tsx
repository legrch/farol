import { useComposer } from "../composer";
import { ReadConversationPromptSchema } from "../../../ipc/configuration/conversation";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { usePending } from "../pending";
import { inspect } from "./inspect";
import {
  currentPreview,
  draftKey,
  inspectAttempt,
  startIntention,
} from "./model";
import { start } from "./start";
import { inspectSentence, startSentence } from "./words";

/** A window-owned unsent draft and explicit account confirmation. */
export function ChatDirect({
  snapshot,
  facade,
}: Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}>) {
  const drafts = facade.conversationDraft;
  const key = draftKey(snapshot);
  const { draft, field, composing, isComposing } = useComposer(
    drafts,
    key,
    "first",
  );
  const { message, paused, perform } = usePending(snapshot, "direct");
  const observed = currentPreview(snapshot);
  const checked = inspectAttempt(snapshot);
  const sendAttempt = observed
    ? snapshot.intents[startIntention(observed.value.operationId)]
    : undefined;
  const check = () =>
    perform((sending) => inspect(facade, sending), inspectSentence);
  async function send() {
    if (isComposing()) return;
    await perform(
      (sending) => start(facade, key, isComposing, sending),
      startSentence,
    );
  }
  if (snapshot.readConversation) return null;
  return (
    <section
      className="settings-group"
      aria-label="New Chat conversation"
      data-operation-id={observed?.value.operationId}
      data-session-id={observed?.value.sessionId}
      data-confirmation-id={observed?.value.confirmationId}
    >
      <h2>Chat</h2>
      <p className="description">
        Review the signed-in account in ChatGPT, then check it here before
        sending your first message.
      </p>
      <div className="control-row">
        <button
          type="button"
          disabled={
            paused || Boolean(checked) || Boolean(snapshot.directChatPreview)
          }
          onClick={() => void check()}
        >
          Check account
        </button>
      </div>
      <label className="field">
        First message
        <textarea {...field} />
      </label>
      <p className="description">
        Use a nonblank message of at most 8192 UTF-8 bytes.
      </p>
      <div className="control-row">
        <button
          type="button"
          className="primary"
          disabled={
            paused ||
            composing ||
            !observed ||
            Boolean(sendAttempt) ||
            !ReadConversationPromptSchema.safeParse(draft.text).success
          }
          onClick={() => void send()}
        >
          Use this account and send
        </button>
      </div>
      {observed && (
        <p role="status">The account will be checked again before sending.</p>
      )}
      {snapshot.directChatPreview && !observed && (
        <p role="status">
          The account check is no longer current. Sending is paused.
        </p>
      )}
      {(message || checked?.code || sendAttempt?.code) && (
        <p role="status">
          {message ||
            "This conversation cannot continue from the current window state."}
        </p>
      )}
    </section>
  );
}
