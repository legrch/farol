import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { CurrentTurn } from "./CurrentTurn";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("shows an unfinished answer as plain text", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <CurrentTurn
        view={null}
        label={null}
        text={"<b>one</b>\ntwo"}
        offerDisabled
        onAcknowledge={() => {}}
      />,
    ),
  );
  expect(host.querySelector('[aria-label="Chat answer"]')!.innerHTML).toBe(
    "&lt;b&gt;one&lt;/b&gt;<br>two",
  );
  await act(async () => root.unmount());
});
