import { published } from "../../../../../tests/fixtures/steps";
import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { describe, expect, it } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { settings } from "../../../../../tests/renderer/fixture";
import {
  stepWindow,
  workspaceId,
} from "../../../../../tests/renderer/setup-fixture";
import { feedbackPage, useSettingsFeedback } from "../feedback/feedback";
import type { Intent } from "../../contract/intent";
import { useActions } from "./owner";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

describe("useActions", () => {
  it("replaces the lost guide notice only for the observed operation", () => {
    const facade = {} as RendererFacade;
    const id = `settings:computer.guide-folder:${workspaceId}`;
    const lost: Intent = {
      id,
      state: "unknown",
      guideOperationId: "op",
      code: null,
    };
    const destination = {
      area: "setup",
      page: "general",
      taskId: "",
      setupStep: "folders",
    } as const;
    const observed = stepWindow({
      destination,
      intents: {
        [id]: {
          ...lost,
          savedValueRead: true,
          observedGuide: {
            state: "refused",
            code: "WORKSPACE_ROOT_CHANGED",
          },
        },
      },
    });
    let owner!: ReturnType<typeof useActions>;
    function Page({ operationId }: { operationId: string }) {
      const feedback = useSettingsFeedback(facade);
      feedback.pages[feedbackPage(destination)] = {
        request: {},
        origin: destination,
        text: "Refresh status",
        result: { ...lost, guideOperationId: operationId },
      };
      owner = useActions(observed, facade, "folders");
      return null;
    }
    const root = createRoot(document.createElement("div"));
    act(() => root.render(createElement(Page, { operationId: "op" })));
    expect(owner.said?.result?.state).toBe("refused");
    expect(owner.saidText).toContain("folder or its saved settings changed");
    act(() => root.render(createElement(Page, { operationId: "later" })));
    expect(owner.saidText).toBe("Refresh status");
    act(() => root.unmount());
  });
  it("keeps the last read settings for the page and admits by the snapshot", () => {
    const value = settings();
    const read = {
      status: "current",
      runtime: "ready",
      buildId: "b1",
      destination: { area: "settings", page: "general" },
      intents: {},
      activity: [],

      configuration: published(value),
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
