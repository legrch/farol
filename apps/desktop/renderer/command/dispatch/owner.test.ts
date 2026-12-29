import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { settings } from "../../../../../tests/renderer/fixture";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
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
  it("looks for the saved confirmation once a refresh made it possible", async () => {
    const read = {
      status: "current",
      runtime: "ready",
      buildId: "b1",
      destination: { area: "setup", setupStep: "attachment" },
      intents: {},
      activity: [],
      update: { phase: "idle" },
      configuration: { status: "ready", settings: readySettings(true) },
    } as unknown as WindowSnapshot;
    const lost = {
      ...read,
      configuration: { status: "error" },
    } as unknown as WindowSnapshot;
    let current = lost;
    const configure = vi.fn(async (_command: unknown, id: string) => ({
      id,
      state: "applied",
      code: null,
    }));
    const facade = {
      getSnapshot: () => current,
      refresh: async () => {
        current = read;
      },
      configure,
    } as unknown as RendererFacade;
    let owner!: ReturnType<typeof useActions>;
    function Page() {
      owner = useActions(lost, facade, "attachment");
      return null;
    }
    const root = createRoot(document.createElement("div"));
    act(() => root.render(createElement(Page)));
    expect(owner.actions.allowed("connector.check-attachment")).toBe(false);
    await act(async () => {
      await owner.actions.refresh();
    });
    expect(configure).toHaveBeenCalledExactlyOnceWith(
      { kind: "connector.check-attachment" },
      expect.any(String),
    );
    act(() => root.unmount());
  });
});
