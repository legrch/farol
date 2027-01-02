import { describe, expect, it, vi } from "vitest";
import { createUpdateChannel } from "../host/update/channel";
import { channels } from "../ipc/channels";
import { defaultNavigationShortcuts } from "../ipc/shell/shortcuts";
import { createIpc, type IpcPorts } from "./ipc";
import { fakeOperationsLog } from "../../../tests/support/operations-log";
import { OperationsStore } from "../operations/store";
import { OperationsSnapshotSchema } from "../ipc/operations/snapshot";

// The table is exercised through a recording `ipcMain`: every channel it
// registers, the kind of each, and what each handler does with a trusted and an
// untrusted sender. The ports are fakes; nothing here loads Electron.

type Kind = "on" | "handle";
type Listener = (event: never, ...args: unknown[]) => unknown;
type Registration = Readonly<{
  channel: string;
  kind: Kind;
  listener: Listener;
}>;

const frame = { id: "main-frame" };

function fake<T>(value: unknown): T {
  return value as T;
}

function harness(
  overrides: Partial<{
    window: object | null;
    closed: boolean;
    snapshot: unknown;
    selectedTaskId: string;
    section: string;
    setupOpen: boolean;
    shellOverlay: string;
    chatGptRoute: unknown;
    liveRoute: unknown;
    startupConnectionChecking: boolean;
    connectionAdmission: boolean;
    engine: "running" | "restarting" | "restarted" | "stopped";
    store: OperationsStore;
  }> = {},
) {
  const registered: Registration[] = [];
  const order: string[] = [];
  const send = vi.fn(() => true);
  const update = createUpdateChannel(send);
  const publish = vi.fn();
  const status = (state: string, version = "") =>
    update.receive(
      new TextEncoder().encode(
        JSON.stringify({ schema: "farol.desktop-update/1", state, version }) +
          "\n",
      ),
    );
  const state = {
    quitting: false,
    window: (overrides.window === undefined
      ? {
          webContents: {
            mainFrame: frame,
            send: publish,
            isDestroyed: () => false,
          },
          isDestroyed: () => false,
        }
      : overrides.window) as {
      webContents: {
        mainFrame: object;
        send: typeof publish;
        isDestroyed: () => boolean;
      };
      isDestroyed: () => boolean;
    } | null,
    closed: overrides.closed ?? false,
    startupConnectionChecking: overrides.startupConnectionChecking ?? false,
    connectionAdmission: overrides.connectionAdmission ?? false,
    section: overrides.section ?? "browser",
    setupOpen: overrides.setupOpen ?? false,
    shellOverlay: overrides.shellOverlay ?? "none",
    selectedTaskId: overrides.selectedTaskId ?? "task-1",
    desktopGoCore: { id: "core" } as object | null,
  };
  const operations = {
    setWorkspaceLabels: vi.fn(() => {
      order.push("labels");
    }),
    snapshot: vi.fn(async () => ({
      entries: [{ id: 1 }],
      corruptLines: 2,
    })),
    view: vi.fn(async (_known: string) => ({
      entries: [{ id: 1 }],
      corruptLines: 2,
      revision: "run.8",
    })),
  };
  const calls = {
    copyClaudeSetup: vi.fn(() => true),
    readChatHistoryView: vi.fn(
      async (_core: () => unknown, _value: unknown) => "history",
    ),
    readRetiredRepliesView: vi.fn(
      async (_core: () => unknown, _value: unknown) => "retired",
    ),
    bootstrap: vi.fn(() => "bootstrap"),
    retry: vi.fn(),
    quit: vi.fn(),
    configureProduct: vi.fn((_value: unknown) => "configured"),
    configurationFailure: vi.fn((code: string) => ({ failure: code })),
    runProductTaskCommand: vi.fn((_value: unknown) => "task-run"),
    taskFailure: vi.fn((code: string) => ({ failure: code })),
    setNavigationShortcuts: vi.fn(),
    installApplicationMenu: vi.fn(),
    applyRendererLayout: vi.fn(),
    pageNotice: vi.fn((_request: unknown) => null),
    connectionAdmissionInProgress: vi.fn(() => state.connectionAdmission),
    travelHistory: vi.fn((_direction: -1 | 1) => true),
    navigationHistory: vi.fn(() => ({ back: true, forward: false })),
  };
  const route = {
    travelHistory: calls.travelHistory,
    navigationHistory: calls.navigationHistory,
  };
  const chatGptRoute = overrides.chatGptRoute ?? route;
  const liveRoute = overrides.liveRoute ?? route;
  const liveRouteLookup = vi.fn((_id: string): unknown => liveRoute);
  const ports: IpcPorts = {
    ipcMain: {
      on: (channel, listener) => {
        order.push(`on:${channel}`);
        registered.push({ channel, kind: "on", listener });
      },
      handle: (channel, listener) => {
        order.push(`handle:${channel}`);
        registered.push({ channel, kind: "handle", listener });
      },
    },
    window: () => fake(state.window),
    update,
    desktopAdmission: {
      closed: () => state.closed,
      get quitInProgress() {
        return state.quitting;
      },
    },
    configuration: () =>
      overrides.snapshot === undefined
        ? null
        : fake({
            snapshot: () => overrides.snapshot,
            settled: async () => true,
          }),
    operationsStore: () => fake(overrides.store ?? operations),
    startupConnectionChecking: () => state.startupConnectionChecking,
    connectionAdmissionInProgress: calls.connectionAdmissionInProgress,
    copyClaudeSetup: calls.copyClaudeSetup,
    desktopGoCore: () => fake(state.desktopGoCore),
    bootstrap: calls.bootstrap,
    engine: {
      state: () => overrides.engine ?? "stopped",
      restarts: () => 0,
      retry: calls.retry,
    },
    quit: calls.quit,
    configureProduct: calls.configureProduct,
    configurationFailure: calls.configurationFailure,
    readChatHistoryView: calls.readChatHistoryView,
    readRetiredRepliesView: calls.readRetiredRepliesView,
    runProductTaskCommand: calls.runProductTaskCommand,
    taskFailure: calls.taskFailure,
    setNavigationShortcuts: calls.setNavigationShortcuts,
    installApplicationMenu: calls.installApplicationMenu,
    section: () => fake(state.section),
    setupOpen: () => state.setupOpen,
    shellOverlay: () => fake(state.shellOverlay),
    selectedTaskId: () => state.selectedTaskId,
    chatGptRoute: () => fake(chatGptRoute),
    liveTaskRoutes: { get: fake(liveRouteLookup) },
    applyRendererLayout: calls.applyRendererLayout,
    pageNotice: calls.pageNotice,
  };
  createIpc(ports).install();
  const find = (channel: string): Registration => {
    const found = registered.find((entry) => entry.channel === channel);
    if (!found) throw new Error(`NOT_REGISTERED:${channel}`);
    return found;
  };
  const trusted = () => ({
    sender: state.window?.webContents,
    senderFrame: frame,
  });
  const untrusted = () => ({ sender: {}, senderFrame: frame });
  const invoke = (
    channel: string,
    event: unknown,
    ...args: unknown[]
  ): unknown => find(channel).listener(fake<never>(event), ...args);
  return {
    registered,
    update,
    send,
    status,
    publish,
    order,
    state,
    operations,
    calls,
    liveRouteLookup,
    trusted,
    untrusted,
    invoke,
  };
}

describe("IPC table registration", () => {
  it("registers the same channels, in the same order, with the same kinds", () => {
    const h = harness();
    expect(
      h.registered.map((entry) => `${entry.kind}:${entry.channel}`),
    ).toEqual([
      `handle:${channels.operations}`,
      `handle:${channels.bootstrap}`,
      `handle:${channels.update}`,
      `handle:${channels.engine}`,
      `handle:${channels.configuration}`,
      `handle:${channels.chatHistory}`,
      `handle:${channels.retiredReplies}`,
      `handle:${channels.agents}`,
      `handle:${channels.copyClaudeSetup}`,
      `handle:${channels.commands}`,
      `handle:${channels.task}`,
      `handle:${channels.navigationShortcuts}`,
      `handle:${channels.browserHistory}`,
      `handle:${channels.pageNotice}`,
      `on:${channels.layout}`,
    ]);
  });

  it("registers no channel twice", () => {
    const h = harness();
    expect(new Set(h.registered.map((entry) => entry.channel)).size).toBe(
      h.registered.length,
    );
  });

  it("labels the operations store before the first product channel", () => {
    const h = harness({
      snapshot: {
        status: "ready",
        settings: { computer: { workspaces: ["a", "b"] } },
      },
    });
    expect(h.operations.setWorkspaceLabels).toHaveBeenCalledWith(["a", "b"]);
    expect(h.order.indexOf("labels")).toBe(
      h.order.indexOf(`handle:${channels.operations}`) - 1,
    );
  });

  it("leaves the labels alone without a ready configuration", () => {
    expect(
      harness({ snapshot: { status: "failed" } }).operations.setWorkspaceLabels,
    ).not.toHaveBeenCalled();
    expect(harness().operations.setWorkspaceLabels).not.toHaveBeenCalled();
  });
});

describe("IPC sender trust", () => {
  // Every renderer-to-main channel whose answer for an untrusted sender is the
  // one it always gave, with the port that must stay untouched.
  const refusals: ReadonlyArray<
    Readonly<{
      channel: string;
      args: unknown[];
      answer: unknown;
      untouched: (h: ReturnType<typeof harness>) => unknown;
    }>
  > = [
    {
      channel: channels.operations,
      args: [],
      answer: { entries: [], corruptLines: 0, writeFailures: 1 },
      untouched: (h) => h.operations.snapshot,
    },
    {
      channel: channels.bootstrap,
      args: [],
      answer: { error: "IPC_SENDER_DENIED" },
      untouched: (h) => h.calls.bootstrap,
    },
    {
      channel: channels.update,
      args: ["check"],
      answer: { ok: false },
      untouched: (h) => h.send,
    },
    {
      channel: channels.engine,
      args: ["quit"],
      answer: { ok: false },
      untouched: (h) => h.calls.quit,
    },
    {
      channel: channels.configuration,
      args: [{}],
      answer: { failure: "SETTINGS_UNAVAILABLE" },
      untouched: (h) => h.calls.configureProduct,
    },
    {
      channel: channels.chatHistory,
      args: [{}],
      answer: { error: "IPC_SENDER_DENIED" },
      untouched: (h) => h.calls.readChatHistoryView,
    },
    {
      channel: channels.retiredReplies,
      args: [{}],
      answer: { error: "IPC_SENDER_DENIED" },
      untouched: (h) => h.calls.readRetiredRepliesView,
    },
    {
      channel: channels.agents,
      args: [{ kind: "list" }],
      answer: null,
      untouched: (h) => h.calls.runProductTaskCommand,
    },
    {
      channel: channels.copyClaudeSetup,
      args: [],
      answer: false,
      untouched: (h) => h.calls.copyClaudeSetup,
    },
    {
      channel: channels.commands,
      args: [{ kind: "list" }],
      answer: null,
      untouched: (h) => h.calls.runProductTaskCommand,
    },
    {
      channel: channels.task,
      args: [{}],
      answer: { failure: "TASKS_UNAVAILABLE" },
      untouched: (h) => h.calls.runProductTaskCommand,
    },
    {
      channel: channels.navigationShortcuts,
      args: [defaultNavigationShortcuts],
      answer: { ok: false },
      untouched: (h) => h.calls.setNavigationShortcuts,
    },
    {
      channel: channels.browserHistory,
      args: [{ taskId: "task-1", direction: 1 }],
      answer: { handled: false, taskId: "", back: false, forward: false },
      untouched: (h) => h.calls.travelHistory,
    },
    {
      channel: channels.pageNotice,
      args: [{ action: "read" }],
      answer: null,
      untouched: (h) => h.calls.pageNotice,
    },
    {
      channel: channels.layout,
      args: [{}],
      answer: undefined,
      untouched: (h) => h.calls.applyRendererLayout,
    },
  ];

  it("covers exactly the product channels the contract names", () => {
    expect(refusals.map((entry) => entry.channel)).toEqual(
      harness().registered.map((entry) => entry.channel),
    );
  });

  for (const entry of refusals) {
    it(`refuses ${entry.channel} for a sender that is not the owned window`, async () => {
      const h = harness();
      expect(
        await h.invoke(entry.channel, h.untrusted(), ...entry.args),
      ).toEqual(entry.answer);
      expect(entry.untouched(h)).not.toHaveBeenCalled();
    });

    it(`refuses ${entry.channel} while there is no window`, async () => {
      const h = harness({
        window: null,
      });
      expect(
        await h.invoke(
          entry.channel,
          { sender: {}, senderFrame: frame },
          ...entry.args,
        ),
      ).toEqual(entry.answer);
      expect(entry.untouched(h)).not.toHaveBeenCalled();
    });
  }

  it("answers an in-flight sender from a replaced window with a refusal", async () => {
    const h = harness();
    const old = h.trusted();
    h.state.window = {
      webContents: {
        mainFrame: frame,
        send: h.publish,
        isDestroyed: () => false,
      },
      isDestroyed: () => false,
    };
    expect(await h.invoke(channels.bootstrap, old)).toEqual({
      error: "IPC_SENDER_DENIED",
    });
    expect(h.calls.bootstrap).not.toHaveBeenCalled();
    expect(h.invoke(channels.bootstrap, h.trusted())).toBe("bootstrap");
  });
});

describe("product channels route to their ports for the owned window", () => {
  it("operations adds the live checking flag to the snapshot", async () => {
    const h = harness();
    expect(await h.invoke(channels.operations, h.trusted())).toEqual({
      entries: [{ id: 1 }],
      corruptLines: 2,
      connectionChecking: false,
    });
    h.state.startupConnectionChecking = true;
    expect(
      (await h.invoke(channels.operations, h.trusted())) as {
        connectionChecking: boolean;
      },
    ).toMatchObject({ connectionChecking: true });
    h.state.startupConnectionChecking = false;
    h.state.connectionAdmission = true;
    expect(
      (await h.invoke(channels.operations, h.trusted())) as {
        connectionChecking: boolean;
      },
    ).toMatchObject({ connectionChecking: true });
  });

  it("operations asks the log from the revision the window names", async () => {
    const h = harness();
    expect(
      await h.invoke(channels.operations, h.trusted(), "run.7"),
    ).toMatchObject({ revision: "run.8", connectionChecking: false });
    expect(h.operations.view).toHaveBeenLastCalledWith("run.7");
    expect(h.operations.snapshot).not.toHaveBeenCalled();
    // A window that holds nothing yet names the empty revision.
    await h.invoke(channels.operations, h.trusted(), "");
    expect(h.operations.view).toHaveBeenLastCalledWith("");
  });

  it("operations tells a reader that names no revision the snapshot itself", async () => {
    const log = fakeOperationsLog();
    const store = new OperationsStore(() => log.link);
    store.record(
      { source: "You", kind: "chat.turn", target: {} },
      "done",
      null,
      0,
    );
    await store.flush(5000);
    // A row that cannot be read keeps its place only for a window.
    log.entries.push({ ...log.entries[0]!, id: "not an id" });
    const h = harness({ store });
    for (const args of [[], [undefined], [7]]) {
      const reply = await h.invoke(channels.operations, h.trusted(), ...args);
      const snapshot = OperationsSnapshotSchema.parse(reply);
      expect(snapshot.entries).toHaveLength(1);
      expect(snapshot.corruptLines).toBe(1);
    }
    expect(await h.invoke(channels.operations, h.trusted(), "")).toHaveProperty(
      "revision",
    );
  });

  it("bootstrap, configuration and task answer from their ports", async () => {
    const h = harness();
    expect(h.invoke(channels.bootstrap, h.trusted())).toBe("bootstrap");
    expect(h.invoke(channels.configuration, h.trusted(), { a: 1 })).toBe(
      "configured",
    );
    expect(h.calls.configureProduct).toHaveBeenCalledWith({ a: 1 });
    expect(h.invoke(channels.task, h.trusted(), { b: 2 })).toBe("task-run");
    expect(h.calls.runProductTaskCommand).toHaveBeenCalledWith({ b: 2 });
  });

  it("reads behind every change before a settled bootstrap", async () => {
    const h = harness();
    h.calls.bootstrap.mockReturnValue({ schema: 3 } as never);
    // Without a configuration nothing can have been read.
    await expect(
      h.invoke(channels.bootstrap, h.trusted(), true),
    ).resolves.toEqual({ schema: 3, settled: false });
    const attached = harness({ snapshot: {} });
    attached.calls.bootstrap.mockReturnValue({ schema: 3 } as never);
    await expect(
      attached.invoke(channels.bootstrap, attached.trusted(), true),
    ).resolves.toEqual({ schema: 3, settled: true });
  });

  it("only the open owner window reaches agent actions", () => {
    const h = harness();
    const ask = vi.fn(() => "answer");
    h.state.desktopGoCore = { agents: { ask } };
    expect(h.invoke(channels.agents, h.trusted(), { kind: "list" })).toBe(
      "answer",
    );
    h.state.closed = true;
    expect(h.invoke(channels.agents, h.trusted(), { kind: "list" })).toBeNull();
    h.state.closed = false;
    expect(
      h.invoke(channels.agents, h.untrusted(), { kind: "list" }),
    ).toBeNull();
    expect(ask).toHaveBeenCalledExactlyOnceWith({ kind: "list" });
  });

  it("only the open owner window reaches command actions", () => {
    const h = harness();
    const ask = vi.fn(() => "answer");
    h.state.desktopGoCore = { commands: { ask } };
    const stop = { kind: "stop", commandId: "job" };
    expect(h.invoke(channels.commands, h.trusted(), stop)).toBe("answer");
    h.state.closed = true;
    expect(h.invoke(channels.commands, h.trusted(), stop)).toBeNull();
    h.state.closed = false;
    expect(h.invoke(channels.commands, h.untrusted(), stop)).toBeNull();
    expect(ask).toHaveBeenCalledExactlyOnceWith(stop);
  });

  it("chatHistory and retiredReplies read the core at the moment they run", async () => {
    const h = harness();
    await h.invoke(channels.chatHistory, h.trusted(), { q: 1 });
    await h.invoke(channels.retiredReplies, h.trusted(), { q: 2 });
    const [historyCore, historyValue] =
      h.calls.readChatHistoryView.mock.calls[0]!;
    const [retiredCore, retiredValue] =
      h.calls.readRetiredRepliesView.mock.calls[0]!;
    expect([historyValue, retiredValue]).toEqual([{ q: 1 }, { q: 2 }]);
    const first = h.state.desktopGoCore;
    expect(historyCore()).toBe(first);
    expect(retiredCore()).toBe(first);
    h.state.desktopGoCore = { id: "next" };
    expect(historyCore()).toBe(h.state.desktopGoCore);
    expect(retiredCore()).toBe(h.state.desktopGoCore);
  });
});

describe("navigation shortcuts channel", () => {
  it("refuses while the admission is closed, without parsing", () => {
    const h = harness();
    h.state.closed = true;
    expect(
      h.invoke(
        channels.navigationShortcuts,
        h.trusted(),
        defaultNavigationShortcuts,
      ),
    ).toEqual({ ok: false });
    expect(h.calls.setNavigationShortcuts).not.toHaveBeenCalled();
    expect(h.calls.installApplicationMenu).not.toHaveBeenCalled();
  });

  it("refuses an unparsable value", () => {
    const h = harness();
    expect(
      h.invoke(channels.navigationShortcuts, h.trusted(), { nonsense: true }),
    ).toEqual({ ok: false });
    expect(h.calls.setNavigationShortcuts).not.toHaveBeenCalled();
    expect(h.calls.installApplicationMenu).not.toHaveBeenCalled();
  });

  it("stores a parsed value, then rebuilds the menu", () => {
    const h = harness();
    h.calls.setNavigationShortcuts.mockImplementation(() => {
      h.order.push("set");
    });
    h.calls.installApplicationMenu.mockImplementation(() => {
      h.order.push("menu");
    });
    expect(
      h.invoke(
        channels.navigationShortcuts,
        h.trusted(),
        defaultNavigationShortcuts,
      ),
    ).toEqual({ ok: true });
    expect(h.calls.setNavigationShortcuts).toHaveBeenCalledWith(
      expect.objectContaining({ sidebar: expect.any(String) }),
    );
    expect(h.order.slice(-2)).toEqual(["set", "menu"]);
  });
});

describe("browser history channel", () => {
  const request = { taskId: "task-1", direction: 1 };
  const refused = { handled: false, taskId: "", back: false, forward: false };

  it("travels the selected task's route and reports its history", () => {
    const h = harness();
    expect(h.invoke(channels.browserHistory, h.trusted(), request)).toEqual({
      handled: true,
      taskId: "task-1",
      back: true,
      forward: false,
    });
    expect(h.calls.travelHistory).toHaveBeenCalledWith(1);
    expect(h.liveRouteLookup).toHaveBeenCalledWith("task-1");
  });

  it("uses the ChatGPT route when no task is selected", () => {
    const own = {
      travelHistory: vi.fn(() => false),
      navigationHistory: vi.fn(() => ({ back: false, forward: true })),
    };
    const h = harness({ selectedTaskId: "", chatGptRoute: own });
    expect(
      h.invoke(channels.browserHistory, h.trusted(), {
        taskId: "",
        direction: -1,
      }),
    ).toEqual({ handled: false, taskId: "", back: false, forward: true });
    expect(own.travelHistory).toHaveBeenCalledWith(-1);
    expect(h.liveRouteLookup).not.toHaveBeenCalled();
  });

  it("answers handled false without a route", () => {
    const h = harness({ liveRoute: undefined });
    h.liveRouteLookup.mockReturnValue(undefined);
    expect(h.invoke(channels.browserHistory, h.trusted(), request)).toEqual({
      handled: false,
      taskId: "task-1",
      back: false,
      forward: false,
    });
  });

  it("refuses a malformed request, a closed admission and every other surface", () => {
    const cases: Array<[string, () => ReturnType<typeof harness>, unknown]> = [
      ["malformed", () => harness(), { taskId: "task-1", direction: 2 }],
      ["extra", () => harness(), { ...request, extra: true }],
      ["long", () => harness(), { taskId: "x".repeat(201), direction: 1 }],
      ["other task", () => harness(), { taskId: "task-2", direction: 1 }],
      [
        "closed",
        () => {
          const h = harness();
          h.state.closed = true;
          return h;
        },
        request,
      ],
      ["section", () => harness({ section: "activity" }), request],
      ["setup", () => harness({ setupOpen: true }), request],
      ["overlay", () => harness({ shellOverlay: "quick-switcher" }), request],
    ];
    for (const [, build, value] of cases) {
      const h = build();
      expect(h.invoke(channels.browserHistory, h.trusted(), value)).toEqual(
        refused,
      );
      expect(h.calls.travelHistory).not.toHaveBeenCalled();
    }
  });
});

describe("layout channel", () => {
  it("applies a layout from the owned window", () => {
    const h = harness();
    h.invoke(channels.layout, h.trusted(), { width: 1 });
    expect(h.calls.applyRendererLayout).toHaveBeenCalledWith({ width: 1 });
  });

  it("ignores a layout while the admission is closed", () => {
    const h = harness();
    h.state.closed = true;
    h.invoke(channels.layout, h.trusted(), {});
    expect(h.calls.applyRendererLayout).not.toHaveBeenCalled();
  });

  it.each([
    ["stopped", true, 1],
    ["stopped", false, 0],
    ["restarting", true, 0],
    ["running", true, 0],
  ] as const)(
    "once admission is closed, with a %s engine and a page hidden %s, applies %i",
    (engine, setupOpen, times) => {
      const h = harness({ engine, closed: true });
      h.invoke(channels.layout, h.trusted(), {
        section: "browser",
        taskId: "",
        setupOpen,
        sidebar: "full",
        overlay: "none",
      });
      expect(h.calls.applyRendererLayout).toHaveBeenCalledTimes(times);
    },
  );
});

describe("the engine's two actions", () => {
  it.each([
    ["retry", "retry"],
    ["quit", "quit"],
  ] as const)("asks the %s port once", async (action, port) => {
    const h = harness();
    expect(await h.invoke(channels.engine, h.trusted(), action)).toEqual({
      ok: true,
    });
    expect(h.calls[port]).toHaveBeenCalledTimes(1);
    expect(h.calls.retry.mock.calls.length).toBe(port === "retry" ? 1 : 0);
    expect(h.calls.quit.mock.calls.length).toBe(port === "quit" ? 1 : 0);
  });

  it.each(["running", "restarting", "restarted"] as const)(
    "asks for no start of an engine that is %s",
    async (engine) => {
      const h = harness({ engine });
      expect(await h.invoke(channels.engine, h.trusted(), "retry")).toEqual({
        ok: false,
      });
      expect(h.calls.retry).not.toHaveBeenCalled();
    },
  );

  it.each([undefined, "start", { action: "retry" }])(
    "does nothing for %o",
    async (value) => {
      const h = harness();
      expect(await h.invoke(channels.engine, h.trusted(), value)).toEqual({
        ok: false,
      });
      expect(h.calls.retry).not.toHaveBeenCalled();
      expect(h.calls.quit).not.toHaveBeenCalled();
    },
  );
});

describe("launcher updates", () => {
  it("rebuilds the menu on the first status and tells the window every time", () => {
    const h = harness();
    expect(h.calls.installApplicationMenu).not.toHaveBeenCalled();
    h.status("unknown");
    expect(h.publish).not.toHaveBeenCalled();
    h.status("idle");
    h.status("current");
    expect(h.calls.installApplicationMenu).toHaveBeenCalledOnce();
    expect(h.publish.mock.calls).toEqual([
      [channels.updateState, { state: "idle", version: "" }],
      [channels.updateState, { state: "current", version: "" }],
    ]);
  });

  it("requires the owner, one known action and a staged version for restart", () => {
    const h = harness();
    const ask = (...args: unknown[]) =>
      h.invoke(channels.update, h.trusted(), ...args);
    expect(ask("check")).toEqual({ ok: false });
    expect(ask("restart")).toEqual({ ok: false });
    h.status("current");
    expect(ask("restart")).toEqual({ ok: false });
    expect(h.calls.quit).not.toHaveBeenCalled();
    expect(ask("check")).toEqual({ ok: true });
    h.status("ready", "2.0.0");
    for (const args of [
      ["quit"],
      [{ action: "restart" }],
      ["restart", true],
      [],
    ])
      expect(ask(...args)).toEqual({ ok: false });
    expect(h.invoke(channels.update, h.untrusted(), "restart")).toEqual({
      ok: false,
    });
    expect(h.calls.quit).not.toHaveBeenCalled();
    expect(h.send).toHaveBeenCalledOnce();
    expect(h.update.shouldRestart()).toBe(false);
  });

  it("clears the wish when ordinary Quit is cancelled, including for a later Quit", () => {
    const h = harness();
    h.status("ready", "2.0.0");
    h.calls.quit.mockImplementationOnce(() => {
      expect(h.update.shouldRestart()).toBe(true);
    });
    expect(h.invoke(channels.update, h.trusted(), "restart")).toEqual({
      ok: false,
    });
    expect(h.update.shouldRestart()).toBe(false);
    h.invoke(channels.engine, h.trusted(), "quit");
    expect(h.calls.quit).toHaveBeenCalledTimes(2);
    expect(h.update.shouldRestart()).toBe(false);
  });

  it("holds the wish through the ordinary drain and refuses a second request", () => {
    const h = harness();
    h.status("ready", "2.0.0");
    h.calls.quit.mockImplementationOnce(() => {
      h.state.quitting = true;
    });
    expect(h.invoke(channels.update, h.trusted(), "restart")).toEqual({
      ok: true,
    });
    expect(h.invoke(channels.update, h.trusted(), "restart")).toEqual({
      ok: false,
    });
    expect(h.calls.quit).toHaveBeenCalledOnce();
    expect(h.update.shouldRestart()).toBe(true);
  });
});

it("takes no path and copies only for the trusted window", () => {
  const h = harness();
  expect(h.invoke(channels.copyClaudeSetup, h.untrusted())).toBe(false);
  expect(h.invoke(channels.copyClaudeSetup, h.trusted(), "/fake")).toBe(false);
  expect(h.calls.copyClaudeSetup).not.toHaveBeenCalled();
  expect(h.invoke(channels.copyClaudeSetup, h.trusted())).toBe(true);
  expect(h.calls.copyClaudeSetup).toHaveBeenCalledExactlyOnceWith();
  h.state.closed = true;
  expect(h.invoke(channels.copyClaudeSetup, h.trusted())).toBe(false);
  expect(h.calls.copyClaudeSetup).toHaveBeenCalledOnce();
});
