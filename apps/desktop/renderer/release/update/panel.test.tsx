import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { UpdatesWindow } from "./panel";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("says the owner is away until a state it understands arrives", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const close = vi.fn();
  await act(async () =>
    root.render(
      <UpdatesWindow
        api={{
          state: async () => ({ status: "bogus" }),
          onState: () => () => {},
          intent: vi.fn(),
          close,
        }}
      />,
    ),
  );
  expect(host.querySelector("h1")?.textContent).toBe("Updates unavailable");
  const buttons = [...host.querySelectorAll("button")];
  expect(buttons.map((button) => button.textContent)).toEqual(["Close"]);
  act(() => buttons[0]!.click());
  expect(close).toHaveBeenCalledTimes(1);
  act(() => root.unmount());
});
