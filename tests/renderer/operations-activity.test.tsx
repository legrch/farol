import { Home } from "../../src/ui/renderer/home";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { OperationsActivity } from "../../apps/desktop/renderer/operations-view";
import { activityGroupResult } from "../../apps/desktop/renderer/activity-presentation";
import { activityResult } from "../../apps/desktop/renderer/activity-presentation";
import { activitySearchText } from "../../apps/desktop/renderer/activity-presentation";
import { unresolvedActions } from "../../apps/desktop/renderer/actions";
import { unavailableConnectionStatus } from "../../apps/desktop/renderer/status";
import { WindowController } from "../../src/ui/renderer/controller";
import { fixture } from "./fixture";
import type {
  ActivityEntry,
  RendererFacade,
} from "../../src/ui/renderer/contract";
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const entries: ActivityEntry[] = [
  {
    id: "one",
    at: 1,
    source: "You",
    kind: "workspace.add",
    label: "workspace add",
    outcome: "done",
    target: { workspace: "Docs" },
    operation: "Docs",
    phase: "done",
    code: null,
    durationMs: 12,
    taskId: "",
    turnId: "",
    generation: 0,
  },
  {
    id: "two",
    at: 2,
    source: "ChatGPT",
    kind: "workspace.read",
    label: "workspace read",
    outcome: "unknown",
    target: { relativePath: "README.md" },
    operation: "README.md",
    phase: "outcome_unknown",
    code: "READ_UNCONFIRMED",
    durationMs: 2,
    taskId: "",
    turnId: "",
    generation: 0,
  },
  {
    id: "three",
    at: 3,
    source: "Codex",
    kind: "model.turn",
    label: "model turn",
    outcome: "pending",
    target: {},
    operation: null,
    phase: "pending",
    code: null,
    durationMs: 3,
    taskId: "",
    turnId: "",
    generation: 0,
  },
];
it("does not turn an unknown process start into success after a later exit observation", () => {
  const start: ActivityEntry = {
    ...entries[0]!,
    kind: "computer_shell_start",
    outcome: "unknown",
  };
  const terminal: ActivityEntry = {
    ...entries[0]!,
    kind: "computer.process.terminal",
    exit: { kind: "code", value: 0 },
  };
  expect(activityGroupResult([terminal, start])).toMatchObject({
    outcome: "unknown",
    issue: true,
    text: "Exit 0 · result unconfirmed",
  });
});
it.each(["pending", "refused", "failed"] as const)(
  "does not present a process group as done when a related request is %s",
  (outcome) => {
    const start: ActivityEntry = {
      ...entries[0]!,
      kind: "computer_shell_start",
    };
    const terminal: ActivityEntry = {
      ...entries[0]!,
      kind: "computer.process.terminal",
      exit: { kind: "code", value: 0 },
    };
    const request: ActivityEntry = {
      ...entries[0]!,
      kind: "computer_shell_cancel",
      outcome,
    };
    expect(activityGroupResult([terminal, start, request])).toMatchObject({
      outcome,
      issue: outcome !== "pending",
      text: `Exit 0 · request ${outcome}`,
    });
  },
);
it("preserves a failed terminal result when another request is pending", () => {
  const terminal: ActivityEntry = {
    ...entries[0]!,
    kind: "computer.process.terminal",
    exit: { kind: "code", value: 126 },
  };
  const request: ActivityEntry = {
    ...entries[0]!,
    kind: "computer_shell_cancel",
    outcome: "pending",
  };
  expect(activityGroupResult([terminal, request])).toMatchObject({
    outcome: "failed",
    issue: true,
    text: "Exit 126",
  });
});
it("labels a send acknowledgement without presenting a completed test", () => {
  expect(
    activityResult({
      ...entries[0]!,
      kind: "chatgpt.run-connection-test",
      code: "CHATGPT_SEND_REQUESTED",
    }).text,
  ).toBe("Send requested");
});
it("shows local filtered details and explains withheld output", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div"),
    root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{
            ...c.getSnapshot(),
            activity: [
              {
                ...entries[0]!,
                auditDetails: {
                  command: { state: "filtered", text: "git status" },
                  stdout: { state: "filtered-truncated", text: "short output" },
                  stderr: { state: "withheld", reason: "ambiguous_control" },
                },
              },
            ],
          }}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.textContent).toContain("git status");
    expect(host.textContent).toContain("short output");
    expect(host.textContent).toContain("Excerpt truncated");
    expect(host.textContent).toContain(
      "Withheld · Contains unsupported control characters",
    );
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
it("shows an unknown observation duration without inventing zero milliseconds", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div"),
    root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{
            ...c.getSnapshot(),
            activity: [{ ...entries[0]!, durationMs: null }],
          }}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.textContent).toContain("Unavailable");
    expect(host.textContent).not.toContain("0 ms");
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
it("shows terminal evidence without treating a nonzero exit as successful execution", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div"),
    root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{
            ...c.getSnapshot(),
            activity: [
              {
                ...entries[0]!,
                kind: "computer.process.terminal",
                label: "Process terminal",
                durationMs: null,
                operationRef: {
                  owner: "computer.process",
                  operationId: "start-id",
                  buildId: "build",
                  runtimeId: "runtime",
                  binding: "accepted",
                },
                exit: { kind: "code", value: 3 },
                executionFacts: {
                  rootWaited: true,
                  outputDrained: true,
                  groupCleanup: "confirmed",
                  descendantCleanup: "unverified",
                  timedOut: false,
                  authorityLost: false,
                },
              },
            ],
          }}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.textContent).toContain("Exit 3");
    expect(
      host.querySelector('.operation-outcome[data-outcome="failed"]'),
    ).not.toBeNull();
    expect(host.textContent).toContain("Recorded");
    expect(host.textContent).toContain("Code 3");
    expect(host.textContent).toContain("unverified");
    expect(host.textContent).toContain("start-id");
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
it("defaults to requests, keeps external status visible and finds a failed exit by ID and code", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const terminal: ActivityEntry = {
    ...entries[0]!,
    id: "terminal",
    source: "ChatGPT",
    kind: "computer.process.terminal",
    label: "Process terminal",
    operationRef: {
      owner: "computer.process",
      operationId: "brain-check-01",
      buildId: "b",
      runtimeId: "r",
      binding: "accepted",
    },
    exit: { kind: "code", value: 126 },
  };
  const snapshot = {
    ...c.getSnapshot(),
    activity: [
      {
        ...entries[0]!,
        id: "health",
        source: "Setup" as const,
        kind: "connection.health",
        label: "Passive health",
      },
      {
        ...entries[0]!,
        id: "external",
        source: "ChatGPT" as const,
        kind: "computer_connection_status",
        label: "External status",
      },
      terminal,
    ],
  };
  const host = document.createElement("div"),
    root = createRoot(host);
  const select = async (label: string, value: string) => {
    const control = [...host.querySelectorAll("label")]
      .find((node) => node.textContent?.includes(label))!
      .querySelector("select")!;
    await act(async () => {
      control.value = value;
      control.dispatchEvent(new Event("change", { bubbles: true }));
    });
  };
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={snapshot}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.textContent).toContain("External status");
    expect(host.textContent).not.toContain("Passive health");
    await select("Outcome", "failed");
    expect(host.textContent).toContain("Exit 126");
    expect(host.querySelectorAll("details")).toHaveLength(1);
    const input = host.querySelector<HTMLInputElement>('input[type="search"]')!;
    for (const value of ["126", "brain-check-01"]) {
      await act(async () => {
        Object.getOwnPropertyDescriptor(
          HTMLInputElement.prototype,
          "value",
        )!.set!.call(input, value);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      });
      expect(host.querySelectorAll("details")).toHaveLength(1);
    }
    await select("Outcome", "all");
    await act(async () => {
      Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        "value",
      )!.set!.call(input, "");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    await select("Category", "system");
    expect(host.textContent).toContain("Passive health");
    expect(host.textContent).not.toContain("External status");
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
it("shows a slow activity read as updating, not as a failed log write", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const snapshot = {
    ...c.getSnapshot(),
    activityDiagnostics: {
      readPending: true,
      corruptLines: 0,
      writeFailures: 0,
    },
  };
  const host = document.createElement("div"),
    root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={snapshot}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.textContent).toContain("Updating activity");
    expect(host.textContent).not.toContain("unavailable");
    const slot = host.querySelector(".activity-status-slot")!;
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{
            ...snapshot,
            activityDiagnostics: {
              ...snapshot.activityDiagnostics,
              readPending: false,
            },
          }}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.querySelector(".activity-status-slot")).toBe(slot);
    expect(slot.textContent).toBe("");
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
it("says that an incomplete read may be missing activity", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div"),
    root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{
            ...c.getSnapshot(),
            activityDiagnostics: {
              corruptLines: 0,
              writeFailures: 0,
              readIncomplete: true,
            },
          }}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.querySelector(".activity-status-slot")?.textContent).toBe(
      "Some activity may be missing. See log details below.",
    );
    expect(host.querySelector(".activity-log-details")!.textContent).toContain(
      "The log could not be read completely.",
    );
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
it("shows actionable uncertainty without exposing unmapped codes in the status", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div"),
    root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{
            ...c.getSnapshot(),
            activityDiagnostics: {
              corruptLines: 0,
              writeFailures: 0,
              unmappedCodes: 1,
            },
          }}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.querySelector(".activity-status-slot")?.textContent).toBe(
      "Some results are unconfirmed. Review them before repeating an action.",
    );
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{
            ...c.getSnapshot(),
            activityDiagnostics: {
              corruptLines: 0,
              writeFailures: 0,
              unmappedCodes: 1,
              readPending: true,
            },
          }}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.querySelector(".activity-status-slot")?.textContent).toBe(
      "Some results are unconfirmed. Review them before repeating an action.",
    );
    const details = host.querySelector<HTMLDetailsElement>(
      ".activity-log-details",
    )!;
    expect(details.open).toBe(false);
    expect(details.querySelector("summary")?.textContent).toBe("Log details");
    expect(details.textContent).toContain("Unrecognized result codes: 1");
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
it("says on an unconfirmed Stop that it may be pressed again", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div"),
    root = createRoot(host);
  const stop: ActivityEntry = {
    ...entries[1]!,
    id: "stop",
    kind: "connection.stop",
    label: "connection stop",
    target: {},
    operation: null,
    code: "CONNECTOR_STOP_UNCONFIRMED",
  };
  // The connector reads as running, so Disconnect is offered for it.
  const current = c.getSnapshot();
  if (current.configuration?.status !== "ready") throw Error("no settings");
  const running = structuredClone(current.configuration.settings);
  running.connectors.secureMcp.runtime = {
    state: "ready",
    connectorGeneration: running.connectors.secureMcp.generation,
    runtimeGeneration: "f".repeat(64),
    computerGeneration: running.computer.generation,
    buildId: "a".repeat(64),
    observedAt: "2026-12-23T10:00:00.000Z",
  };
  const snapshot = {
    ...current,
    configuration: { status: "ready" as const, settings: running },
    activity: [stop],
  };
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={snapshot}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.textContent).toContain("You may press Disconnect again");
    expect(host.textContent).not.toContain("Do not repeat the action");
    expect(unresolvedActions(snapshot).map((row) => row.cause)).toContain(
      "Farol could not confirm that the connection stopped. You may press Disconnect again on Connect this Mac.",
    );
    // With nothing running there is no Disconnect to press.
    const idle = structuredClone(running);
    idle.connectors.secureMcp.runtime = null;
    const after = {
      ...snapshot,
      configuration: { status: "ready" as const, settings: idle },
    };
    await act(async () =>
      root.render(
        <OperationsActivity snapshot={after} facade={{} as RendererFacade} />,
      ),
    );
    // An empty record alone says nothing of what runs.
    expect(host.textContent).not.toContain("Nothing is connected");
    expect(host.textContent).not.toContain("Disconnect");
    expect(unresolvedActions(after).map((row) => row.cause)).toContain(
      "This Stop was not confirmed. Check the current connection status.",
    );
    const observed = {
      ...after,
      connectionStatus: {
        ...unavailableConnectionStatus,
        state: "stopped" as const,
      },
    };
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={observed}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.textContent).toContain("Nothing is connected now.");
    expect(host.textContent).not.toContain("Disconnect");
    // A later stop, start or repair leaves the old row nothing to ask for.
    for (const kind of [
      "connection.stop",
      "connection.start",
      "connection.repair",
    ]) {
      const later = {
        ...snapshot,
        activity: [
          stop,
          {
            ...stop,
            id: "later",
            at: stop.at + 1,
            kind,
            outcome: "done" as const,
            code: null,
          },
        ],
      };
      await act(async () =>
        root.render(
          <OperationsActivity snapshot={later} facade={{} as RendererFacade} />,
        ),
      );
      const neutral =
        "This earlier Stop was not confirmed. Check the current connection status.";
      expect(host.textContent, kind).toContain(neutral);
      expect(host.textContent, kind).not.toContain("Disconnect again");
      expect(unresolvedActions(later).map((row) => row.cause)).toContain(
        neutral,
      );
    }
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
it("shows the time first and searches recorded workspace metadata", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const snapshot = {
    ...c.getSnapshot(),
    activity: [{ ...entries[0]!, operation: null }, entries[1]!],
  };
  const host = document.createElement("div");
  const root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={snapshot}
          facade={{} as RendererFacade}
        />,
      ),
    );
    const summaries = host.querySelectorAll("summary");
    expect(summaries[0]?.querySelector("time")?.getAttribute("datetime")).toBe(
      new Date(entries[1]!.at).toISOString(),
    );
    expect(
      summaries[0]?.querySelector("small")?.firstElementChild?.tagName,
    ).toBe("TIME");
    const search = host.querySelector<HTMLInputElement>(
      'input[type="search"]',
    )!;
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        "value",
      )!.set!;
      setter.call(search, "Docs");
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(host.querySelectorAll("details")).toHaveLength(1);
    expect(host.querySelector("summary")?.textContent).toContain(
      "workspace add",
    );
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
it("filters shared operations, expands metadata and links attention to the unresolved sheet", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const snapshot = {
    ...c.getSnapshot(),
    activity: entries,
    activityDiagnostics: {
      corruptLines: 1,
      writeFailures: 2,
      droppedEntries: 7,
      unrecordedUncertainEntries: 1,
      unmappedCodes: 4,
    },
  };
  const overlay = vi.fn();
  const facade = { overlay } as unknown as RendererFacade;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  try {
    await act(async () =>
      root.render(<OperationsActivity snapshot={snapshot} facade={facade} />),
    );
    expect(host.querySelectorAll(".operation-row")).toHaveLength(3);
    expect(host.querySelector("summary")?.textContent).toContain("model turn");
    expect(host.querySelector(".activity-status-slot")?.textContent).toBe(
      "Activity may be missing; some results are unconfirmed. Review before repeating.",
    );
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{
            ...snapshot,
            activityDiagnostics: {
              ...snapshot.activityDiagnostics,
              readPending: true,
            },
          }}
          facade={facade}
        />,
      ),
    );
    expect(host.querySelector(".activity-status-slot")?.textContent).toBe(
      "Activity may be missing; some results are unconfirmed. Review before repeating.",
    );
    expect(
      host.querySelector(".activity-log-details")?.hasAttribute("open"),
    ).toBe(false);
    expect(host.textContent).toContain("1 unreadable log lines skipped");
    expect(host.textContent).toContain("7 entries were not recorded");
    expect(host.textContent).toContain("Unrecognized result codes: 4");
    expect(host.textContent).toContain("2 log reads or writes unavailable");
    expect(
      host.textContent?.match(/7 entries were not recorded/g),
    ).toHaveLength(1);
    const selects = host.querySelectorAll("select");
    await act(async () => {
      selects[2]!.value = "attention";
      selects[2]!.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(host.querySelectorAll(".operation-row")).toHaveLength(2);
    await act(async () =>
      [...host.querySelectorAll<HTMLButtonElement>("button")]
        .find((button) => button.textContent === "Review unresolved actions")!
        .click(),
    );
    expect(overlay).toHaveBeenCalledWith("unresolved-actions");
    await act(async () => {
      selects[1]!.value = "ChatGPT";
      selects[1]!.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(host.querySelectorAll(".operation-row")).toHaveLength(1);
    const details = host.querySelector<HTMLDetailsElement>(".operation-row")!;
    details.open = true;
    expect(details.textContent).toContain("README.md");
    expect(details.textContent).toContain("2 ms");
    expect(
      unresolvedActions(snapshot).filter((row) =>
        row.id.startsWith("operation:"),
      ),
    ).toHaveLength(2);
  } finally {
    await act(async () => root.unmount());
    c.dispose();
    host.remove();
  }
});
it("loads durable operations independently of the empty runtime tasks and refresh", async () => {
  const f = fixture();
  const operation = {
    id: crypto.randomUUID(),
    at: 1,
    source: "Setup",
    kind: "connector.check-health",
    target: {},
    outcome: "refused",
    code: "CONNECTION_NOT_READY",
    durationMs: 7,
  };
  const c = new WindowController({
    ...f.api,
    operations: async () => ({
      entries: [operation],
      corruptLines: 0,
      writeFailures: 0,
      unmappedCodes: 3,
    }),
  });
  try {
    await c.start();
    await Promise.resolve();
    expect(c.getSnapshot().activity).toMatchObject([operation]);
    expect(c.getSnapshot().activityDiagnostics?.unmappedCodes).toBe(3);
    await c.refresh();
    expect(c.getSnapshot().activity).toMatchObject([operation]);
  } finally {
    c.dispose();
  }
});

it("reads the operations log only while the window can be seen", async () => {
  vi.useFakeTimers();
  const visibility = vi.spyOn(document, "visibilityState", "get");
  visibility.mockReturnValue("visible");
  const operations = vi.fn(async () => ({
    entries: [],
    corruptLines: 0,
    writeFailures: 0,
    unmappedCodes: 0,
  }));
  const c = new WindowController({ ...fixture().api, operations });
  const turned = (to: "visible" | "hidden") => {
    visibility.mockReturnValue(to);
    document.dispatchEvent(new Event("visibilitychange"));
  };
  try {
    await c.start();
    operations.mockClear();
    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(operations).toHaveBeenCalledTimes(2400);
    operations.mockClear();
    turned("hidden");
    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(operations).not.toHaveBeenCalled();
    turned("visible");
    expect(operations).toHaveBeenCalledTimes(1);
  } finally {
    c.dispose();
    vi.useRealTimers();
    visibility.mockRestore();
  }
  operations.mockClear();
  turned("visible");
  expect(operations).not.toHaveBeenCalled();
});

it("Home shows the same recorded operations while Setup is unfinished", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const state = c.getSnapshot();
  const configuration = state.configuration;
  if (configuration?.status !== "ready") throw Error("fixture settings");
  const snapshot = {
    ...state,
    configuration: {
      ...configuration,
      settings: {
        ...configuration.settings,
        setup: {
          ...configuration.settings.setup,
          chatgpt: { ...configuration.settings.setup.chatgpt, verified: null },
        },
      },
    },
    activity: entries,
  };
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  try {
    await act(async () => root.render(<Home snapshot={snapshot} facade={c} />));
    expect(host.textContent).toContain("Finish setup");
    expect(host.textContent).toContain("Recent activity");
    expect(host.querySelectorAll(".home-recent .home-row")).toHaveLength(3);
    expect(host.querySelector(".home-recent .home-row")?.textContent).toContain(
      "model turn",
    );
  } finally {
    await act(async () => root.unmount());
    c.dispose();
    host.remove();
  }
});

it("Home hides passive health and presents a nonzero process exit", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const snapshot = {
    ...c.getSnapshot(),
    activity: [
      {
        ...entries[0]!,
        id: "process",
        kind: "computer.process.terminal",
        label: "Process",
        exit: { kind: "code" as const, value: 126 },
      },
      {
        ...entries[0]!,
        id: "health",
        source: "Setup" as const,
        kind: "connection.health",
        label: "Passive health",
        at: 99,
      },
    ],
  };
  const host = document.createElement("div"),
    root = createRoot(host);
  try {
    await act(async () => root.render(<Home snapshot={snapshot} facade={c} />));
    const recent = host.querySelector(".home-recent")!;
    expect(recent.textContent).toContain("Exit 126");
    expect(recent.textContent).not.toContain("Passive health");
    expect(recent.textContent).not.toContain("Done");
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});

it("groups only observations bound to the same process and searches the group by exit", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const ref = {
    owner: "computer.process" as const,
    operationId: "start-1",
    buildId: "build",
    runtimeId: "runtime",
    binding: "accepted" as const,
  };
  const base = { ...entries[0]!, source: "ChatGPT" as const };
  const snapshot = {
    ...c.getSnapshot(),
    activity: [
      {
        ...base,
        id: "start",
        kind: "computer_shell_start",
        label: "Shell command",
        operationRef: ref,
      },
      {
        ...base,
        id: "read",
        kind: "computer_shell_read",
        label: "Shell read",
        subjectRef: ref,
        at: 2,
      },
      {
        ...base,
        id: "terminal",
        kind: "computer.process.terminal",
        label: "Process terminal",
        operationRef: ref,
        exit: { kind: "code" as const, value: 126 },
        at: 3,
      },
      {
        ...base,
        id: "other",
        kind: "computer.process.terminal",
        label: "Other process",
        operationRef: { ...ref, runtimeId: "other-runtime" },
        exit: { kind: "code" as const, value: 0 },
        at: 4,
      },
    ],
  };
  const host = document.createElement("div"),
    root = createRoot(host);
  try {
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={snapshot}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.querySelectorAll(".operation-group")).toHaveLength(1);
    expect(
      host.querySelectorAll(".operation-group .operation-row"),
    ).toHaveLength(3);
    expect(
      host.querySelector(".operation-group > summary")?.textContent,
    ).toContain("Exit 126");
    expect(
      host.querySelectorAll(".operations-activity > .operation-row"),
    ).toHaveLength(1);
    const outcome = [...host.querySelectorAll("label")]
      .find((label) => label.textContent?.includes("Outcome"))!
      .querySelector("select")!;
    await act(async () => {
      outcome.value = "done";
      outcome.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(host.querySelector(".operation-group")).toBeNull();
    expect(host.textContent).toContain("Other process");
    await act(async () => {
      outcome.value = "failed";
      outcome.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(host.querySelector(".operation-group")).not.toBeNull();
    expect(host.textContent).not.toContain("Other process");
    const input = host.querySelector<HTMLInputElement>('input[type="search"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        "value",
      )!.set!.call(input, "126");
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(
      host.querySelectorAll(".operation-group .operation-row"),
    ).toHaveLength(3);
    expect(host.textContent).not.toContain("Other process");
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});

it("shows only resolved owner targets from current and legacy store records", async () => {
  // Disposable store + scripted IPC only; no Electron or live provider evidence.
  const { OperationsStore } =
    await import("../../apps/desktop/operations/store");
  const { fakeOperationsLog } = await import("../support/operations-log");
  const log = fakeOperationsLog();
  const store = new OperationsStore(() => log.link);
  const privateSentence = "My private sentence about an appointment";
  const privatePath = "private appointment notes.txt";
  const f = fixture();
  const c = new WindowController({
    ...f.api,
    operations: () => store.snapshot(5000),
  });
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  try {
    store.setWorkspaceLabels([{ workspaceId: "w", label: "Owner Docs" }]);
    for (const workspace of [privateSentence, "w"])
      store.record(
        {
          source: "ChatGPT",
          kind: "computer_workspace_read",
          target: {
            workspace,
            relativePath: workspace === "w" ? "README.md" : privatePath,
          },
        },
        "refused",
        "OPERATION_REFUSED",
        1,
      );
    expect(await store.flush(5000)).toBe(true);
    const snapshot = await store.snapshot(5000);
    // An entry as history may still hold it: a raw target under a newer time.
    log.entries.push({
      ...snapshot.entries[0]!,
      id: crypto.randomUUID(),
      // Fixture chronology must not depend on whether Date.now calls tie.
      at: Math.max(...snapshot.entries.map((entry) => entry.at)) + 1,
      target: { workspace: privateSentence, relativePath: privatePath },
    });
    await c.start();
    await c.refresh();
    await expect.poll(() => c.getSnapshot().activity.length).toBe(3);
    const activity = c.getSnapshot().activity;
    expect(activity).toHaveLength(3);
    expect(JSON.stringify(activity)).not.toContain(privateSentence);
    expect(JSON.stringify(activity)).not.toContain(privatePath);
    expect(activity.map((entry) => entry.operation)).toEqual([
      "[unknown workspace]",
      "Owner Docs · README.md",
      "[unknown workspace]",
    ]);
    await act(async () =>
      root.render(
        <OperationsActivity
          snapshot={c.getSnapshot()}
          facade={{} as RendererFacade}
        />,
      ),
    );
    expect(host.textContent).toContain("Owner Docs · README.md");
    expect(host.textContent).toContain("[unknown workspace]");
    expect(host.textContent).not.toContain(privateSentence);
    expect(host.textContent).not.toContain(privatePath);
  } finally {
    await act(async () => root.unmount());
    c.dispose();
    host.remove();
    await store.shutdown(5000);
  }
});

it("keeps historical sign-in query diagnostics in Activity without presenting them as replayable effects", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  try {
    const diagnostic = {
      ...entries[1]!,
      id: "status-read",
      kind: "chatgpt.observe-sign-in",
    };
    const snapshot = {
      ...c.getSnapshot(),
      activity: [diagnostic, entries[1]!],
    };
    const rows = unresolvedActions(snapshot);
    expect(rows.some((row) => row.id === "operation:status-read")).toBe(false);
    expect(rows.some((row) => row.id === "operation:two")).toBe(true);
    expect(snapshot.activity).toEqual([diagnostic, entries[1]!]);
  } finally {
    c.dispose();
  }
});

it("keeps running work inspectable without treating it as abandoned and never hides UNKNOWN", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  try {
    const live = { ...entries[2]!, id: "live", inFlight: true as const };
    const unknown = { ...entries[1]!, inFlight: true as const };
    const busy = {
      ...entries[2]!,
      id: "busy",
      kind: "chatgpt.open-browser",
      code: "CHATGPT_TASK_IN_PROGRESS",
      lifecycle: { id: crypto.randomUUID(), phase: "observed" as const },
    };
    const snapshot = {
      ...c.getSnapshot(),
      status: "current" as const,
      runtime: "ready" as const,
      activity: [live, unknown, busy],
    };
    const rows = unresolvedActions(snapshot);
    expect(rows.some((r) => r.id === "operation:live")).toBe(false);
    expect(snapshot.activity.some((entry) => entry.id === "live")).toBe(true);
    expect(rows.find((r) => r.id === "operation:two")?.inProgress).toBe(false);
    expect(rows.some((r) => r.id === "operation:busy")).toBe(false);
    expect(
      unresolvedActions({ ...snapshot, status: "stale" }).find(
        (r) => r.id === "operation:live",
      )?.inProgress,
    ).toBe(false);
    expect(snapshot.activity).toEqual([live, unknown, busy]);
  } finally {
    c.dispose();
  }
});

it("retains historical shell observations without hiding unknown command outcomes", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  try {
    const observations = ["computer_shell_read", "computer_shell_cancel"].map(
      (kind) => ({
        ...entries[2]!,
        id: kind,
        kind,
        lifecycle: { id: crypto.randomUUID(), phase: "observed" as const },
      }),
    );
    const unknown = {
      ...observations[1]!,
      id: "cancel-unknown",
      outcome: "unknown" as const,
      code: "PROCESS_OUTCOME_UNKNOWN",
    };
    const snapshot = {
      ...c.getSnapshot(),
      activity: [...observations, unknown],
    };
    expect(unresolvedActions(snapshot).map((row) => row.id)).toEqual([
      "operation:cancel-unknown",
    ]);
    expect(snapshot.activity).toEqual([...observations, unknown]);
  } finally {
    c.dispose();
  }
});
it("promises a later result only for work that is still running", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div"),
    root = createRoot(host);
  const show = (row: ActivityEntry) =>
    act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{ ...c.getSnapshot(), activity: [row] }}
          facade={{} as RendererFacade}
        />,
      ),
    );
  try {
    await show({ ...entries[2]!, inFlight: true });
    expect(host.textContent).toContain("Waiting for the result");
    // A start this window cannot vouch for: the core's own work never has
    // inFlight, and an untrusted snapshot names no active lifecycle.
    const id = "11111111-2222-4333-8444-555555555555";
    await show({ ...entries[2]!, lifecycle: { id, phase: "started" } });
    expect(host.textContent).not.toContain("Waiting for the result");
    expect(host.textContent).not.toContain("No final result is recorded");
    expect(host.textContent).toContain("The operation may still be running");
    await show({ ...entries[2]!, lifecycle: { id, phase: "observed" } });
    expect(host.textContent).toContain("No final result is recorded");
  } finally {
    await act(async () => root.unmount());
    c.dispose();
  }
});
const many = (count: number): ActivityEntry[] =>
  Array.from({ length: count }, (_, n) => ({
    ...entries[0]!,
    id: `row-${n}`,
    at: n + 1,
    target: { workspace: `W${n}` },
    operation: `W${n}`,
  }));
it("renders a page of a long log and still reaches every row of it", async () => {
  const f = fixture(),
    c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div"),
    root = createRoot(host);
  document.body.append(host);
  const show = (activity: ActivityEntry[], activityId?: string) =>
    act(async () =>
      root.render(
        <OperationsActivity
          snapshot={{
            ...c.getSnapshot(),
            activity,
            destination: {
              ...c.getSnapshot().destination,
              ...(activityId ? { activityId } : {}),
            },
          }}
          facade={{} as RendererFacade}
        />,
      ),
    );
  const rows = () => [...host.querySelectorAll(".operation-row")];
  const older = () =>
    [...host.querySelectorAll("button")].find(
      (item) => item.textContent === "Show older activity",
    );
  const search = async (value: string) => {
    const input = host.querySelector<HTMLInputElement>('input[type="search"]')!;
    await act(async () => {
      Object.getOwnPropertyDescriptor(
        HTMLInputElement.prototype,
        "value",
      )!.set!.call(input, value);
      input.dispatchEvent(new Event("input", { bubbles: true }));
    });
  };
  try {
    const log = many(450);
    await show(log);
    expect(rows()).toHaveLength(100);
    expect(host.textContent).toContain("Showing 100 of 450");
    await act(async () => older()!.click());
    expect(rows()).toHaveLength(200);
    expect(document.activeElement).toBe(rows()[100]!.querySelector("summary"));
    // A newer row pushes none of the shown ones out.
    await show([
      ...log,
      {
        ...log[0]!,
        id: "newer",
        at: 1000,
        target: { workspace: "Newer" },
        operation: "Newer",
      },
    ]);
    expect(rows()).toHaveLength(201);
    expect(rows().at(-1)!.textContent).toContain("W250");
    // The search reads the whole log, and clearing it starts from the top.
    await search("W0");
    expect(rows()).toHaveLength(1);
    expect(older()).toBeUndefined();
    await search("");
    expect(rows()).toHaveLength(100);
    // A link to an old row shows it.
    await show(log, "row-200");
    expect(rows()).toHaveLength(250);
    expect(rows().at(-1)!.textContent).toContain("W200");
  } finally {
    await act(async () => root.unmount());
    host.remove();
    c.dispose();
  }
});
it("finds a row by the name it is shown under", () => {
  expect(
    activitySearchText({
      ...entries[0]!,
      kind: "computer_shell_start",
      label: "Interrupted command: outcome unknown",
    }),
  ).toContain("interrupted command");
});
