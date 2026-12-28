import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { SetupPanel } from "./panel";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

describe("SetupPanel", () => {
  it.each([
    [null, "Settings are unavailable."],
    [
      { status: "error", error: "SETTINGS_NOT_CREATED" },
      "Setup needs the Farol engine. Settings haven't been created yet.",
    ],
  ])("says why the step cannot go on over %j", (configuration, said) => {
    const snapshot = {
      intents: {},
      configuration,
      destination: { area: "setup", setupStep: "folders" },
    } as unknown as WindowSnapshot;
    const facade = {
      getSnapshot: () => snapshot,
      refresh: vi.fn(async () => undefined),
    } as unknown as RendererFacade;
    const host = document.createElement("div");
    const root = createRoot(host);
    act(() =>
      root.render(
        createElement(SetupPanel, {
          snapshot,
          facade,
          setupStep: "folders",
        }),
      ),
    );
    expect(
      host.querySelector(".settings-page > #setup-gate-cause")?.textContent,
    ).toContain(said);
    expect(host.querySelector("h2")).toBeNull();
    expect(host.querySelector("input, select, textarea, form")).toBeNull();
    act(() => host.querySelector("button")!.click());
    expect(facade.refresh).toHaveBeenCalledOnce();
    act(() => root.unmount());
  });
});
