import { act, useLayoutEffect } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { turnFixture } from "../../../../../tests/renderer/turn-fixture";
import { deferred } from "../../../../../tests/renderer/fixture";
import { usePending } from "../pending";
import { ActiveConversation } from "./ActiveConversation";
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
  const reply = deferred<Awaited<ReturnType<typeof f.configure>>>();
  f.configure.mockReturnValueOnce(reply.promise);
  const drafts = new ConversationDraftStore();
  const phases: boolean[] = [];
  let first!: ReturnType<typeof usePending>;
  let latest!: ReturnType<typeof usePending>;
  function Screen() {
    const actions = usePending(f.snapshot, "readonly");
    useLayoutEffect(() => {
      first ??= actions;
      latest = actions;
    });
    useLayoutEffect(() => {
      phases.push(actions.pending);
    }, [actions.pending]);
    return (
      <ActiveConversation
        conversation={f.snapshot.readConversation!}
        snapshot={f.snapshot}
        facade={{ ...f.facade, conversationDraft: drafts }}
        actions={actions}
      />
    );
  }
  const host = document.createElement("div");
  const root = createRoot(host);
  await act(async () => root.render(<Screen />));
  expect(host.querySelector("section")!.getAttribute("aria-label")).toBe(
    "Read-only Chat conversation",
  );
  await act(async () => host.querySelector("button")!.click());
  expect(latest.pending).toBe(true);
  await act(async () => reply.reject(new Error("lost")));
  expect(latest.outcomeUnknown).toBe(true);
  expect(latest.message).toBe(unknownResult);
  expect(phases).toEqual([false, true, false]);
  // The original handler sees only the synchronous latch. The current one
  // also knows the outcome is uncertain. Neither probe dispatches a command.
  const probe = vi.fn(async () => ({ kind: "skipped" as const }));
  await first.perform(probe, () => null);
  expect(probe).toHaveBeenCalledOnce();
  await latest.perform(probe, () => null);
  expect(probe).toHaveBeenCalledOnce();
  expect(f.configure).toHaveBeenCalledOnce();
  await act(async () => root.unmount());
});
