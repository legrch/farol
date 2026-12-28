import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import type { RendererFacade } from "../../../apps/desktop/renderer/contract/facade";
import { Services, useRenderer } from "./services";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

function Probe() {
  return <p>{(useRenderer().snapshot as unknown as { name: string }).name}</p>;
}

it("follows the facade's current snapshot", () => {
  let snapshot = { name: "first" };
  let notify = () => {};
  const facade = {
    subscribe: (listen: () => void) => {
      notify = listen;
      return () => {};
    },
    getSnapshot: () => snapshot,
  } as unknown as RendererFacade;
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() =>
    root.render(
      <Services value={facade}>
        <Probe />
      </Services>,
    ),
  );
  expect(host.textContent).toBe("first");
  act(() => {
    snapshot = { name: "second" };
    notify();
  });
  expect(host.textContent).toBe("second");
  act(() => root.unmount());
});

it("refuses a view without window services", () => {
  const root = createRoot(document.createElement("div"), {
    onUncaughtError: (error) => {
      throw error;
    },
  });
  expect(() => act(() => root.render(<Probe />))).toThrow(
    "WINDOW_SERVICES_MISSING",
  );
});
