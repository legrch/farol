import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import { EngineStopped } from "./EngineStopped";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("holds a second engine request until the first answers", async () => {
  const engine = vi.fn(async () => undefined);
  const facade = { engine } as unknown as RendererFacade;
  const host = document.createElement("div");
  const root = createRoot(host);
  const snapshot = {
    engine: "stopped",
    intents: {},
  } as unknown as WindowSnapshot;
  await act(async () =>
    root.render(<EngineStopped snapshot={snapshot} facade={facade} />),
  );
  const buttons = host.querySelectorAll("button");
  await act(async () => {
    buttons[0]!.click();
    buttons[1]!.click();
  });
  expect(engine.mock.calls).toEqual([["retry"]]);
  await act(async () => root.unmount());
});
