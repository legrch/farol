import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import { Version } from "./version";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("unpins its details on an Escape anywhere in the window", () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  const snapshot = {
    environment: "preview",
    installedVersion: {
      version: "1.0.0",
      builtAt: "2026-10-02T20:00:00.000Z",
      sourceCommit: "1".repeat(40),
      sourceDirty: false,
    },
  } as unknown as WindowSnapshot;
  act(() => root.render(<Version snapshot={snapshot} />));
  const button = host.querySelector("button")!;
  act(() => button.click());
  expect(button.getAttribute("aria-expanded")).toBe("true");
  act(() => {
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
  });
  expect(button.getAttribute("aria-expanded")).toBe("false");
  act(() => root.unmount());
});
