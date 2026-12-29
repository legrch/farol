import { act } from "react";
import { expect, it, vi } from "vitest";
import { mountChatHook } from "../../../../../tests/renderer/chat-hook";
import { turnFixture } from "../../../../../tests/renderer/turn-fixture";
import { ConversationDraftStore } from "./draft";
import { useTurnControls } from "./controls";

it("blocks a second acknowledgement even before the failure renders", async () => {
  const view = turnFixture({
    binding: {},
    phase: "unknown",
    hasResult: true,
    result: { acknowledged: false },
  }).snapshot.readConversation!.turns[0]!.view;
  const onAcknowledge = vi.fn(async () => {
    throw Error("lost");
  });
  const props = {
    drafts: new ConversationDraftStore(),
    view,
    history: [],
    text: "",
    busy: false,
    blocked: false,
    onObserve: vi.fn(),
    onFollow: vi.fn(),
    onAcknowledge,
  };
  const screen = await mountChatHook(() => useTurnControls(props));
  await act(async () => {
    screen.current.acknowledge();
    screen.current.acknowledge();
  });
  expect(onAcknowledge).toHaveBeenCalledOnce();
  expect(screen.current.offerDisabled).toBe(true);
  expect(screen.current.failure).toContain("acknowledgement is unconfirmed");
});
