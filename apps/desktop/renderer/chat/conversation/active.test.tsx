import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { turnFixture } from "../../../../../tests/renderer/turn-fixture";
import { ActiveConversation } from "./active";
import { ConversationDraftStore } from "./draft";
import { unknownResult } from "./words";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("keeps the outcome unknown after a lost acknowledgement", async () => {
  const f = turnFixture({
    binding: {},
    phase: "unknown",
    handleId: "handle",
    cursor: "0",
    hasResult: true,
    result: { resultId: "result", text: "Answer.", acknowledged: false },
  });
  f.configure.mockRejectedValueOnce(new Error("lost"));
  const held = {
    busy: { current: false },
    pending: false,
    uncertain: false,
    message: "",
    setPending: vi.fn(),
    setUncertain: vi.fn(),
    setMessage: vi.fn(),
  };
  const host = document.createElement("div");
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <ActiveConversation
        conversation={f.snapshot.readConversation!}
        snapshot={f.snapshot}
        facade={{
          ...f.facade,
          conversationDraft: new ConversationDraftStore(),
        }}
        held={held}
      />,
    ),
  );
  expect(host.querySelector("section")!.getAttribute("aria-label")).toBe(
    "Read-only Chat conversation",
  );
  await act(async () => host.querySelector("button")!.click());
  expect(held.setUncertain).toHaveBeenCalledWith(true);
  expect(held.setMessage).toHaveBeenCalledWith(unknownResult);
  expect(held.setPending.mock.calls).toEqual([[true], [false]]);
  expect(held.busy.current).toBe(false);
  await act(async () => root.unmount());
});
