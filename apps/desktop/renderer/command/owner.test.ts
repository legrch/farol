import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../src/ui/renderer/contract";
import { settings } from "../../../../tests/renderer/fixture";
import { useActions } from "./owner";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

describe("useActions", () => {
  it("keeps the last read settings for the page and admits by the snapshot", () => {
    const value = settings();
    const read = {
      status: "current",
      runtime: "ready",
      buildId: "b1",
      destination: { area: "settings", page: "general" },
      intents: {},
      activity: [],
      update: { phase: "idle" },
      configuration: { status: "ready", settings: value },
    } as unknown as WindowSnapshot;
    const lost = {
      ...read,
      configuration: { status: "error" },
    } as unknown as WindowSnapshot;
    const facade = {} as RendererFacade;
    let owner!: ReturnType<typeof useActions>;
    function Page({ snapshot }: { snapshot: WindowSnapshot }) {
      owner = useActions(snapshot, facade);
      return null;
    }
    const root = createRoot(document.createElement("div"));
    act(() => root.render(createElement(Page, { snapshot: read })));
    expect(owner.actions.disabled).toBe(false);
    act(() => root.render(createElement(Page, { snapshot: lost })));
    expect(owner.settings).toBe(value);
    expect(owner.actions.disabled).toBe(true);
    act(() => root.unmount());
  });
});
