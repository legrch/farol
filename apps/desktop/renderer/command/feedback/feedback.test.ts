import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it } from "vitest";
import {
  feedbackPage,
  retainedSetupIntents,
  useSettingsFeedback,
  useSetupIntents,
} from "./feedback";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const edit = "settings:computer.apply-workspace-edit:op1";
const intent = (
  id: string,
  state: Intent["state"],
  code: string | null = null,
): Intent => ({ id, state, code });
const snap = (intents: Record<string, Intent>) =>
  ({ intents }) as unknown as WindowSnapshot;
const facade = () => ({}) as unknown as RendererFacade;

describe("feedbackPage", () => {
  it("maps setup to the visible section and others to their page", () => {
    expect(feedbackPage({ area: "settings", page: "general" } as never)).toBe(
      "general",
    );
    const setup = feedbackPage({ area: "setup", setupStep: "signin" } as never);
    expect(setup.startsWith("setup:")).toBe(true);
  });
});

describe("retainedSetupIntents", () => {
  it("is empty without a window feedback store", () => {
    expect(retainedSetupIntents(facade(), snap({}))).toEqual([]);
  });
  it("returns retained intents, settled edits and an unretained marker", () => {
    const f = facade();
    let store!: ReturnType<typeof useSettingsFeedback>;
    const host = document.createElement("div");
    const root = createRoot(host);
    function Probe() {
      store = useSettingsFeedback(f);
      return null;
    }
    act(() => root.render(createElement(Probe)));
    store.intents = {
      plain: intent("plain", "unknown"),
      [edit]: intent(edit, "unknown"),
    };
    const settled = intent(edit, "applied");
    expect(retainedSetupIntents(f, snap({ [edit]: settled }))).toEqual([
      intent("plain", "unknown"),
      settled,
    ]);
    store.unretained = true;
    expect(retainedSetupIntents(f, snap({})).at(-1)).toEqual({
      id: "setup:unretained",
      state: "unknown",
      code: null,
    });
    act(() => root.unmount());
  });
});

describe("useSetupIntents", () => {
  let root: ReturnType<typeof createRoot> | undefined;
  afterEach(() => act(() => root?.unmount()));
  it("renders again when what the window keeps has changed", () => {
    const f = facade();
    const seen: (readonly Intent[])[] = [];
    let store!: ReturnType<typeof useSettingsFeedback>;
    function Probe() {
      store = useSettingsFeedback(f);
      seen.push(useSetupIntents(f, snap({})));
      return null;
    }
    root = createRoot(document.createElement("div"));
    act(() => root!.render(createElement(Probe)));
    expect(seen.at(-1)).toEqual([]);
    act(() => {
      store.intents = { a: intent("a", "unknown") };
      store.changed();
    });
    expect(seen.at(-1)).toEqual([intent("a", "unknown")]);
  });
});
