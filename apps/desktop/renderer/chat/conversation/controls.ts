import { useEffect, useRef, useState } from "react";
import { useComposer } from "../composer";
import type { ReadConversationView } from "../../../ipc/configuration/conversation";
import { conversationDraftKey, type ConversationDraftStore } from "./draft";
import { followable, observable, offered } from "./model";
import { phaseLabel } from "./words";

export type ReadConversationProps = Readonly<{
  title?: string;
  drafts: ConversationDraftStore;
  view: ReadConversationView | null;
  history: readonly { view: ReadConversationView; text: string }[];
  text: string;
  busy: boolean;
  blocked: boolean;
  onObserve: () => Promise<void>;
  onAcknowledge: () => Promise<void>;
  onFollow: (prompt: string) => Promise<void>;
}>;

/** Polling and owner actions have separate latches. Neither may repeat a failure. */
export function useTurnControls({
  drafts,
  view,
  history,
  busy,
  blocked,
  onObserve,
  onAcknowledge,
  onFollow,
}: ReadConversationProps) {
  const draftKey = conversationDraftKey(view);
  const { draft, field, composing, isComposing } = useComposer(
    drafts,
    draftKey,
    "follow",
  );
  const [pending, setPending] = useState(false);
  const [failure, setFailure] = useState("");
  const action = useRef(false);
  const observing = useRef(false);
  const failed = useRef(false);
  const mounted = useRef(false);
  const observe = useRef(onObserve);
  const label = view ? phaseLabel(view.phase) : null;
  const paused = blocked || busy || pending || failure !== "";
  const observeEnabled = observable(view, Boolean(label), paused);
  const offeredResult = offered(view);
  const followEnabled = followable({
    view,
    known: Boolean(label),
    history,
    paused,
    composing,
    text: draft.text,
  });

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  useEffect(() => {
    observe.current = onObserve;
  }, [onObserve]);
  useEffect(() => {
    if (!observeEnabled) return;
    let stopped = false;
    let timer = setTimeout(() => void poll(), 250);
    async function poll() {
      if (stopped || failed.current) return;
      // A changed view/effect must not overlap an earlier pending observation.
      if (!observing.current && !action.current) {
        observing.current = true;
        try {
          await observe.current();
        } catch {
          failed.current = true;
          if (mounted.current)
            setFailure(
              "The turn could not be observed. Actions are paused until its state is confirmed.",
            );
        } finally {
          observing.current = false;
        }
      }
      if (!stopped && !failed.current)
        timer = setTimeout(() => void poll(), 250);
    }
    return () => {
      stopped = true;
      clearTimeout(timer);
    };
  }, [observeEnabled]);

  async function perform(kind: "acknowledge" | "follow") {
    if (action.current || failed.current) return;
    if (
      kind === "acknowledge"
        ? paused || !offeredResult
        : isComposing() || !followEnabled
    )
      return;
    action.current = true;
    setPending(true);
    try {
      if (kind === "acknowledge") await onAcknowledge();
      else {
        await onFollow(draft.text);
        if (!isComposing()) drafts.clearSubmitted(draftKey, draft.edit);
      }
    } catch {
      failed.current = true;
      if (mounted.current)
        setFailure(
          kind === "acknowledge"
            ? "Result acknowledgement is unconfirmed. Actions are paused; do not repeat it."
            : "The follow-up outcome is unconfirmed. Actions are paused; do not send it again.",
        );
    } finally {
      action.current = false;
      if (mounted.current) setPending(false);
    }
  }

  return {
    field,
    label,
    pending,
    failure,
    offerDisabled: paused || !offeredResult,
    followEnabled,
    acknowledge: () => void perform("acknowledge"),
    follow: () => void perform("follow"),
  };
}
