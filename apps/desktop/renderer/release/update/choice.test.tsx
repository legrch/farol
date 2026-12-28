import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { AutomaticUpdateChoice } from "./choice";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const roots: Root[] = [];
afterEach(() => {
  act(() => roots.splice(0).forEach((root) => root.unmount()));
  document.body.replaceChildren();
});

const confirmed = {
  status: "confirmed",
  enabled: false,
  scope: "download-and-install",
};
function render(intents: object, preference: object = confirmed) {
  const snapshot = {
    status: "current",
    environment: "preview",
    runtime: "ready",
    buildId: "build",
    intents,
    update: {
      phase: "idle",
      checkedAt: null,
      automaticUpdatePreference: preference,
    },
  } as unknown as WindowSnapshot;
  const setAutomaticDownloads = vi.fn();
  const facade = {
    getSnapshot: () => snapshot,
    setAutomaticDownloads,
  } as unknown as RendererFacade;
  const host = document.createElement("div");
  document.body.replaceChildren(host);
  const root = createRoot(host);
  roots.push(root);
  act(() =>
    root.render(<AutomaticUpdateChoice snapshot={snapshot} facade={facade} />),
  );
  const box = host.querySelector("input")!;
  return { host, box, setAutomaticDownloads };
}

it.each([
  [
    { "update-automatic-downloads": { state: "unknown" } },
    confirmed,
    "Do not repeat",
  ],
  [
    { "update-install-on-quit": { state: "unknown" } },
    confirmed,
    "Do not repeat",
  ],
  [{}, { status: "unknown", enabled: false, code: "X" }, "Do not repeat"],
  [{ "update-automatic-downloads": { state: "pending" } }, confirmed, "Saving"],
  [{}, { status: "blocked", enabled: false, code: "X" }, "cannot be confirmed"],
  [
    { "update-automatic-downloads": { state: "refused" } },
    confirmed,
    "could not be saved",
  ],
])("reports %o with %o", (intents, preference, message) => {
  expect(render(intents, preference).host.textContent).toContain(message);
});

it("sends one change only while the choice is available", () => {
  const open = render({});
  act(() => open.box.click());
  expect(open.setAutomaticDownloads).toHaveBeenCalledExactlyOnceWith(true);
  const held = render({ "update-automatic-downloads": { state: "unknown" } });
  act(() => held.box.click());
  expect(held.box.disabled).toBe(true);
  expect(held.setAutomaticDownloads).not.toHaveBeenCalled();
});
