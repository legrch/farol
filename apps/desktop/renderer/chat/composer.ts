import {
  useLayoutEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type SyntheticEvent,
} from "react";
import type { ConversationDraftStore } from "./conversation/draft";

/** Keep text and selection in the window, including across screen changes. */
export function useComposer(
  drafts: ConversationDraftStore,
  key: string | null,
  mode: "first" | "follow",
) {
  const draft = useSyncExternalStore(drafts.subscribe, () => drafts.read(key));
  const field = useRef<HTMLTextAreaElement>(null);
  const composition = useRef(false);
  const [composing, setComposing] = useState(false);

  useLayoutEffect(() => {
    const input = field.current;
    const saved = drafts.read(key);
    input?.setSelectionRange(saved.selectionStart, saved.selectionEnd);
    return () => {
      if (input)
        drafts.selection(key, input.selectionStart, input.selectionEnd);
    };
  }, [drafts, key]);

  useLayoutEffect(() => {
    // A first reply can rebind a newer edit to an already mounted Follow field.
    if (mode !== "follow") return;
    const input = field.current;
    const saved = drafts.read(key);
    if (input && !composition.current && input.value === saved.text)
      input.setSelectionRange(saved.selectionStart, saved.selectionEnd);
  }, [draft, key, drafts, mode]);

  function capture({
    currentTarget: input,
  }: SyntheticEvent<HTMLTextAreaElement>) {
    drafts.capture(key, input.value, input.selectionStart, input.selectionEnd);
  }

  return {
    draft,
    composing,
    isComposing: () => composition.current,
    field: {
      ref: field,
      value: draft.text,
      onChange: capture,
      onSelect({ currentTarget: input }: SyntheticEvent<HTMLTextAreaElement>) {
        drafts.selection(key, input.selectionStart, input.selectionEnd);
      },
      onCompositionStart(event: SyntheticEvent<HTMLTextAreaElement>) {
        composition.current = true;
        setComposing(true);
        if (mode === "follow") capture(event);
      },
      onCompositionEnd() {
        composition.current = false;
        setComposing(false);
      },
    },
  };
}
