import { act } from "react";
import { expect, it } from "vitest";
import { mountChatHook } from "../../../../tests/renderer/chat-hook";
import { ConversationDraftStore } from "./conversation/draft";
import { useComposer } from "./composer";

it("follows a newer draft only when the field takes its key", async () => {
  const drafts = new ConversationDraftStore();
  let key = "first";
  const screen = await mountChatHook(() => useComposer(drafts, key, "follow"));
  await act(async () => drafts.capture("other", "New", 1, 2));
  expect(screen.current.field.value).toBe("");
  key = "other";
  await screen.render();
  expect(screen.current.draft).toMatchObject({
    text: "New",
    selectionStart: 1,
    selectionEnd: 2,
  });
});
