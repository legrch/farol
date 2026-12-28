import { describe, expect, it } from "vitest";
import type {
  Intent,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import {
  buildId,
  readySettings,
  workspaceId,
} from "../../../../../tests/renderer/setup-fixture";
import { initial } from "../../snapshot";
import { unavailableConnectionStatus } from "../../status";
import { connectionUnderWay, homeView } from "./model";

const binding = { documentGeneration: 0, sequence: 1 };

// A finished setup whose connection is live.
function working(over: Partial<WindowSnapshot> = {}): WindowSnapshot {
  const settings = readySettings(true);
  settings.setup.journey.dismissed = true;
  return {
    ...initial,
    status: "current",
    runtime: "ready",
    buildId,
    connectionRuntime: "running",
    configuration: { status: "ready", settings },
    connectionStatus: {
      ...unavailableConnectionStatus,
      revision: 1,
      state: "recent_transport",
      validUntilMillis: Date.now() + 60_000,
      attention: false,
    },
    signInObservation: {
      observationId: "fixture",
      buildId,
      counter: 1,
      pending: false,
      state: "authenticated",
      binding,
    },
    setupSignInCheck: { buildId, binding },
    ...over,
  };
}
// A finished setup its owner disconnected.
function disconnected(): WindowSnapshot {
  const value = working({
    connectionRuntime: "stopped",
    connectionStatus: {
      ...unavailableConnectionStatus,
      revision: 1,
      state: "stopped",
      validUntilMillis: Date.now() + 60_000,
    },
  });
  if (value.configuration?.status !== "ready") throw Error("no settings");
  value.configuration.settings.connectors.secureMcp.runtime = null;
  value.configuration.settings.connectors.secureMcp.attachment = null;
  value.configuration.settings.setup.connect.verified = null;
  return value;
}
const view = (
  snapshot: WindowSnapshot,
  {
    checking = false,
    connectionPending = false,
    local = [] as readonly Intent[],
  } = {},
) =>
  homeView(snapshot, local, {
    checking,
    connectionPending,
    recent: [],
    keepResult: "",
  });
const cardOf = (...args: Parameters<typeof view>) => view(...args).card;

describe("the card", () => {
  const unfinished = () => {
    const value = working();
    if (value.configuration?.status !== "ready") throw Error("no settings");
    value.configuration.settings.setup.journey.dismissed = false;
    return value;
  };
  it.each([
    ["a working setup", working(), "status"],
    ["an unfinished setup", unfinished(), "steps"],
    ["a start", working({ runtime: "starting" }), "progress"],
    ["a new session", working({ independentSession: true }), "none"],
    ["a stopped engine", working({ engine: "stopped" }), "none"],
    [
      "unread settings",
      working({
        configuration: { status: "error", error: "CONFIG_RENAME_REQUIRED" },
      }),
      "problem",
    ],
  ] as const)("of %s is %s", (_, snapshot, kind) => {
    expect(cardOf(snapshot).kind).toBe(kind);
  });
});

describe("the problem of a finished setup", () => {
  const lost = (id: string) => ({
    [id]: { id, state: "unknown" as const, code: null },
  });
  const refusedFolder = `settings:computer.verify-workspace:${workspaceId}`;
  it.each([
    [
      "state",
      working({ status: "stale" }),
      "Setup complete · connection needs attention",
      "Refresh state",
      "refresh",
    ],
    [
      "folders",
      working({
        status: "stale",
        intents: {
          [refusedFolder]: {
            id: refusedFolder,
            state: "refused",
            code: "WORKSPACE_PATH_REFUSED",
          },
        },
      }),
      "Setup complete · workspace needs attention",
      "Review workspaces",
      "folders",
    ],
    [
      "connection",
      disconnected(),
      "Setup complete · connection needs attention",
      "Review connection",
      "connection",
    ],
  ] as const)("is %s", (name, snapshot, title, button, action) => {
    expect(cardOf(snapshot)).toMatchObject({
      kind: "problem",
      problem: { name, title, button, action },
    });
  });

  it("is signin after a lost sign-in action", () => {
    const card = cardOf(working({ intents: lost("settings:chatgpt.verify:") }));
    expect(card).toMatchObject({
      kind: "problem",
      problem: {
        name: "signin",
        title: "Connected · sign-in needs attention",
        button: "Review sign-in",
      },
    });
  });

  it("is absent while a check of Home's own is under way", () => {
    expect(cardOf(working({ status: "stale" }), { checking: true }).kind).toBe(
      "progress",
    );
  });
});

describe("the progress", () => {
  it.each([
    [
      "an update",
      working({ update: { phase: "applying", version: "0.2.0" } }),
      {},
      "Restarting to update…",
      null,
    ],
    ["a start", working({ status: "starting" }), {}, "Starting Farol…", null],
    [
      "a check of the log",
      working({ connectionChecking: true }),
      {},
      "Checking connection…",
      null,
    ],
    [
      "a check of Home",
      working(),
      { checking: true },
      "Checking connection…",
      "checking",
    ],
  ] as const)("of %s says so", (_, snapshot, page, title, action) => {
    expect(cardOf(snapshot, page)).toMatchObject({
      kind: "progress",
      progress: { title, action },
    });
  });
});

it("says of a transport that fails what the server answers", () => {
  const card = cardOf(
    working({
      connectionStatus: {
        ...unavailableConnectionStatus,
        state: "unavailable",
        detail: "The current connection is unavailable.",
        validUntilMillis: Date.now() + 60_000,
      },
    }),
  );
  expect(card).toMatchObject({
    kind: "status",
    status: {
      mark: "!",
      title: "Connection needs attention",
      text: { said: "The current connection is unavailable." },
      check: null,
      review: { label: "Review connection", step: "connection" },
    },
  });
});

it("shows the connection's status with its mark, title and text", () => {
  expect(cardOf(working())).toMatchObject({
    kind: "status",
    status: {
      mark: "✓",
      title: "Connected",
      text: {
        summary: "ChatGPT can reach this Mac",
        workspaces: 1,
        noun: "workspace",
      },
      verification: null,
      review: null,
    },
  });
});

it("names no attention where nothing needs it, and no empty activity", () => {
  expect(view(working())).toMatchObject({
    held: null,
    limited: false,
    attention: null,
    recent: [],
  });
});

it.each([
  ["connection.start", true, true],
  ["connector.repair", true, true],
  ["connection.health", false, false],
  ["connector.verify-app", true, false],
])("counts %s under way (%s) as %s", (kind, inFlight, under) => {
  const entry = {
    kind,
    outcome: "pending",
    inFlight,
  } as unknown as WindowSnapshot["activity"][number];
  expect(connectionUnderWay([entry])).toBe(under);
});
