import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { PreviousTurns } from "./PreviousTurns";
import type { ReadConversationTurn } from "./state";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("shows an earlier turn's lines as text", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const earlier = {
    view: { handleId: "earlier" },
    text: "<b>one</b>\ntwo",
  } as unknown as ReadConversationTurn;
  await act(async () => root.render(<PreviousTurns history={[earlier]} />));
  expect(host.querySelector("p")!.innerHTML).toBe(
    "&lt;b&gt;one&lt;/b&gt;<br>two",
  );
  await act(async () => root.unmount());
});
