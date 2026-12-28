import { useLayoutEffect, useRef, useState, useSyncExternalStore } from "react";
import { ReadConversationPromptSchema } from "../../../../../src/pkg/product-settings/conversation";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Outcome } from "../conversation/model";
import { inspect } from "./inspect";
import {
  currentPreview,
  draftKey,
  fenced,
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
  const draft = useSyncExternalStore(drafts.subscribe, () => drafts.read(key));
  const field = useRef<HTMLTextAreaElement>(null);
  const busy = useRef(false);
  const composition = useRef(false);
  const [composing, setComposing] = useState(false);
  const [message, setMessage] = useState("");
  const [pending, setPending] = useState(false);
  const observed = currentPreview(snapshot);
  const checked = inspectAttempt(snapshot);
  const sendAttempt = observed
    ? snapshot.intents[startIntention(observed.value.operationId)]
    : undefined;
  const paused = pending || fenced(snapshot);
  useLayoutEffect(() => {
    const input = field.current;
    const saved = drafts.read(key);
    input?.setSelectionRange(saved.selectionStart, saved.selectionEnd);
    return () => {
      if (input)
        drafts.selection(key, input.selectionStart, input.selectionEnd);
    };
  }, [drafts, key]);

  /** Holds the other actions only for what was really sent. */
  async function perform(
    ask: (sending: () => void) => Promise<Outcome>,
    words: (outcome: Exclude<Outcome, { kind: "skipped" }>) => string | null,
  ) {
    if (busy.current) return;
    let sent = false;
    try {
      const outcome = await ask(() => {
        sent = true;
        busy.current = true;
        setPending(true);
      });
      if (outcome.kind === "skipped") return;
      const sentence = words(outcome);
      if (sentence !== null) setMessage(sentence);
    } finally {
      if (sent) {
        busy.current = false;
        setPending(false);
      }
    }
  }
  const check = () =>
    perform((sending) => inspect(facade, sending), inspectSentence);
  async function send() {
    if (composition.current) return;
    await perform(
      (sending) => start(facade, key, () => composition.current, sending),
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
        <textarea
          ref={field}
          value={draft.text}
          onChange={(event) => {
            const i = event.currentTarget;
            drafts.capture(key, i.value, i.selectionStart, i.selectionEnd);
          }}
          onSelect={(event) => {
            const i = event.currentTarget;
            drafts.selection(key, i.selectionStart, i.selectionEnd);
          }}
          onCompositionStart={() => {
            composition.current = true;
            setComposing(true);
          }}
          onCompositionEnd={() => {
            composition.current = false;
            setComposing(false);
          }}
        />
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
