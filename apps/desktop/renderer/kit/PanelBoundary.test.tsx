import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { PanelBoundary } from "./PanelBoundary";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("contains a failed view and renders it again on request", () => {
  let broken = true;
  const View = () => {
    if (broken) throw new Error("private detail");
    return <p>view</p>;
  };
  vi.spyOn(console, "error").mockImplementation(() => {});
  const host = document.createElement("div");
  const root = createRoot(host, { onCaughtError: () => {} });
  act(() =>
    root.render(
      <PanelBoundary>
        <View />
      </PanelBoundary>,
    ),
  );
  expect(host.querySelector('[role="alert"]')).not.toBeNull();
  expect(host.textContent).not.toContain("private detail");
  broken = false;
  act(() => host.querySelector("button")!.click());
  expect(host.textContent).toBe("view");
  act(() => root.unmount());
  vi.restoreAllMocks();
});
