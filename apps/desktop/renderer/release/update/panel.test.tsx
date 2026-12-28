import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { initial } from "../../snapshot";
import { projectUpdates } from "./owner";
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

it("shows release notes as text, never as markup", async () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const projection = projectUpdates({
    ...initial,
    update: {
      phase: "available",
      version: "1.0.0",
      deferred: false,
      notes: "Cleaner Setup. <script>not executable</script>",
    },
  });
  await act(async () =>
    root.render(
      <UpdatesWindow
        api={{
          state: async () => ({
            status: "ready",
            pending: false,
            projection,
          }),
          onState: () => () => {},
          intent: vi.fn(),
          close: vi.fn(),
        }}
      />,
    ),
  );
  expect(host.querySelector(".update-release")?.textContent).toContain(
    "<script>not executable</script>",
  );
  expect(host.querySelector(".update-release script")).toBeNull();
  act(() => root.unmount());
});
