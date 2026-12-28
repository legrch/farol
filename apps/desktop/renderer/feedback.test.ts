import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it } from "vitest";
import {
  feedbackPage,
  retainedSetupIntents,
  useSettingsAttention,
  useSettingsFeedback,
  useSetupIntents,
} from "./feedback";
import type { Intent } from "./contract/intent";
import type { RendererFacade } from "./contract/facade";
import type { WindowSnapshot } from "./contract/snapshot";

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

describe("hooks", () => {
  let root: ReturnType<typeof createRoot> | undefined;
  afterEach(() => act(() => root?.unmount()));
  function mount(f: RendererFacade, snapshot: () => WindowSnapshot) {
    const seen: { intents: readonly Intent[]; attention: boolean }[] = [];
    let store!: ReturnType<typeof useSettingsFeedback>;
    function Probe() {
      store = useSettingsFeedback(f);
      seen.push({
        intents: useSetupIntents(f, snapshot()),
        attention: useSettingsAttention(f, snapshot()),
      });
      return null;
    }
    root = createRoot(document.createElement("div"));
    act(() => root!.render(createElement(Probe)));
    return { seen, store };
  }
  it("asks no attention for a receipt once its earlier client closed", () => {
    let phase = "closing";
    const told = () =>
      ({
        intents: {},
        configuration: {
          status: "ready",
          earlierClient: phase,
          settings: { setup: { connect: { outcomeUnknown: false } } },
        },
      }) as unknown as WindowSnapshot;
    const m = mount(facade(), told);
    const waited = intent(
      "settings:connector.start:",
      "unknown",
      "CONNECTOR_EARLIER_CLIENT_ENDING",
    );
    act(() => {
      m.store.intents = { [waited.id]: waited };
      m.store.changed();
    });
    expect(m.seen.at(-1)?.attention).toBe(true);
    phase = "closed";
    act(() => m.store.changed());
    expect(m.seen.at(-1)?.attention).toBe(false);
  });

  it("derives attention and intents, and re-renders on change", () => {
    const f = facade();
    const m = mount(f, () => snap({}));
    expect(m.seen.at(-1)).toEqual({ intents: [], attention: false });
    act(() => {
      m.store.intents = { a: intent("a", "unknown") };
      m.store.changed();
    });
    expect(m.seen.at(-1)).toEqual({
      intents: [intent("a", "unknown")],
      attention: true,
    });
    act(() => {
      m.store.intents = { a: intent("a", "applied") };
      m.store.changed();
    });
    expect(m.seen.at(-1)?.attention).toBe(false);
    act(() => {
      m.store.unretained = true;
      m.store.changed();
    });
    expect(m.seen.at(-1)?.attention).toBe(true);
  });
  it("does not raise attention for an unknown edit that settled", () => {
    const f = facade();
    const m = mount(f, () => snap({ [edit]: intent(edit, "applied") }));
    act(() => {
      m.store.intents = { [edit]: intent(edit, "unknown") };
      m.store.changed();
    });
    expect(m.seen.at(-1)?.attention).toBe(false);
  });
});
