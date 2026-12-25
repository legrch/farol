import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it } from "vitest";
import {
  actionFeedback,
  feedbackPage,
  intention,
  retainedSetupIntents,
  settledEdit,
  soleIntent,
  useSettingsAttention,
  useSettingsFeedback,
  useSetupIntents,
} from "./intents";
import { connectRefusal } from "../../../src/ui/renderer/setup-gate";
import type {
  Intent,
  RendererFacade,
  WindowSnapshot,
} from "../../../src/ui/renderer/contract";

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

describe("a connection that was not made", () => {
  const start = "settings:connector.start:";
  it("is not called a change that was not made", () => {
    const code = "AUTHORITY_CHANGE_IN_PROGRESS";
    expect(connectRefusal(intent(start, "refused", code))).toMatch(
      /^Not connected: another change/u,
    );
    for (const other of [
      intent(start, "unknown", code),
      intent(start, "refused", "CONNECTOR_START_FAILED"),
      intent("settings:connector.stop:", "refused", code),
    ])
      expect(connectRefusal(other)).toBeNull();
  });

  it("is told as the owner's own Disconnect only to the folder flow", () => {
    const refused = intent(start, "refused", "CONNECTOR_STOPPED_BY_OWNER");
    expect(actionFeedback({ ...refused, cancelled: true })).toBe(
      "Saved. This Mac stays disconnected, as you left it.",
    );
    expect(actionFeedback(refused)).toContain("could not be completed");
  });

  it.each(["settings:connector.repair:", "settings:chatgpt.open-browser:"])(
    "says that %s found the settings unusable",
    (id) => {
      expect(
        actionFeedback(intent(id, "refused", "SETTINGS_UNAVAILABLE")),
      ).toContain("Farol could not use its settings just now. Try again");
    },
  );
});

describe("intention", () => {
  it.each([
    [["a"], "settings:a:"],
    [["a", "w1"], "settings:a:w1"],
  ] as const)("%j", ([kind, id], want) => {
    expect(intention(kind, id)).toBe(want);
  });
});

describe("feedbackPage", () => {
  it("maps setup to the visible section and others to their page", () => {
    expect(feedbackPage({ area: "settings", page: "general" } as never)).toBe(
      "general",
    );
    const setup = feedbackPage({ area: "setup", setupStep: "signin" } as never);
    expect(setup.startsWith("setup:")).toBe(true);
  });
});

describe("settledEdit", () => {
  const pending = intent(edit, "pending");
  const applied = intent(edit, "applied");
  it.each([
    ["null result", null, snap({}), null],
    ["unretained", "unretained" as const, snap({}), null],
    [
      "other intent id",
      intent("x:y", "pending"),
      snap({ "x:y": applied }),
      null,
    ],
    ["no current entry", pending, snap({}), null],
    ["current is the same object", pending, snap({ [edit]: pending }), null],
    [
      "current still pending",
      pending,
      snap({ [edit]: intent(edit, "pending") }),
      null,
    ],
    [
      "current unknown",
      pending,
      snap({ [edit]: intent(edit, "unknown") }),
      null,
    ],
    ["current applied", pending, snap({ [edit]: applied }), applied],
    [
      "current refused",
      pending,
      snap({ [edit]: intent(edit, "refused") }),
      intent(edit, "refused"),
    ],
  ] as const)("%s", (_n, result, snapshot, want) => {
    expect(settledEdit(result as never, snapshot)).toEqual(want);
  });
});

describe("actionFeedback", () => {
  it.each([
    [intent("a", "pending"), "Saving or checking…"],
    [intent("a", "unknown"), /could not confirm/],
    [
      intent("a", "applied", "SETTINGS_WRITE_FAILED"),
      "Farol could not confirm the last action, and reading the settings cannot show it. Do not repeat it.",
    ],
    [
      intent("settings:computer.rename:", "unknown", "SETTINGS_WRITE_FAILED"),
      "Farol could not confirm that this change was saved. Refresh status to see what is saved.",
    ],
    [
      intent("settings:computer.rename:", "refused", "SETTINGS_NOT_SAVED"),
      "Not saved: Farol could not write its settings, and the saved ones are as they were. Try again.",
    ],
    [
      intent("a", "unknown", "SUPPORT_EXPORT_OUTCOME_UNKNOWN"),
      /may already be there.*before saving again/,
    ],
    [intent("a", "refused"), /could not be completed/],
    [
      intent("a", "refused", "SETTINGS_CHANGE_NOT_SAVED"),
      "This change was not saved. Make it again.",
    ],
    [intent("a", "applied"), "Saved."],
    [
      intent(
        "settings:computer.remove-workspace:w",
        "refused",
        "CODEX_HOST_TASK_IN_PROGRESS",
      ),
      "Not changed: an agent task is working with your folders. Try again when it has ended.",
    ],
    [
      intent(
        "settings:computer.update-access:w",
        "refused",
        "AUTHORITY_CHANGE_IN_PROGRESS",
      ),
      /another change in Farol is not finished/,
    ],
    [
      intent(
        "settings:computer.update-commands:",
        "refused",
        "AUTHORITY_STOP_UNFINISHED",
      ),
      /Quit Farol, open it again and make the change.*export a diagnostic/,
    ],
    [
      intent(
        "settings:computer.rename:",
        "refused",
        "AUTHORITY_STOP_UNFINISHED",
      ),
      /Quit Farol, open it again/,
    ],
    [
      intent(
        "settings:connector.stop:",
        "refused",
        "AUTHORITY_STOP_UNFINISHED",
      ),
      /^Not disconnected:.*Quit Farol and open it again/,
    ],
    [
      intent(
        "settings:general.update:",
        "refused",
        "AUTHORITY_STOP_UNFINISHED",
      ),
      /could not be completed/,
    ],
  ] as const)("%j", (result, want) => {
    const text = actionFeedback(result);
    if (typeof want === "string") expect(text).toBe(want);
    else expect(text).toMatch(want);
  });
});

describe("soleIntent", () => {
  const a = intent("settings:k:", "applied");
  const b = intent("other", "applied");
  it("accepts when only the own intent changed", () => {
    expect(
      soleIntent(snap({ other: b }), snap({ other: b, [a.id]: a }), "k"),
    ).toBe(true);
  });
  it("rejects when a foreign intent changed or appeared", () => {
    expect(
      soleIntent(
        snap({ other: b }),
        snap({ other: intent("other", "refused") }),
        "k",
      ),
    ).toBe(false);
    expect(soleIntent(snap({}), snap({ other: b }), "k")).toBe(false);
  });
  it("honours an explicit id and ignores the default one", () => {
    expect(soleIntent(snap({}), snap({ mine: a }), "k", "mine")).toBe(true);
    expect(soleIntent(snap({}), snap({ [a.id]: a }), "k", "mine")).toBe(false);
  });
  it("accepts an unchanged snapshot", () => {
    expect(soleIntent(snap({ other: b }), snap({ other: b }), "k")).toBe(true);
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
