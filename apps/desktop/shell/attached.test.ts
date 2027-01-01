import { describe, expect, it } from "vitest";
import type { ConnectionStatusCapture } from "../computer/connector/capture";
import { menuBarAttached, type MenuBarAttachedPorts } from "./attached";

const assessment = {
  runtimeCurrent: true,
  confirmed: true,
  connectorUncertain: false,
};

// The attached predicate over recording owners: every condition must hold, and
// each owner is read in the order the menu bar always read them.

const running = { kind: "running", original: {} } as ConnectionStatusCapture;

function settings(
  overrides: { pendingEdit?: unknown; outcomeUnknown?: boolean } = {},
) {
  return {
    computer: { pendingEdit: overrides.pendingEdit ?? null },
    setup: { computer: { outcomeUnknown: overrides.outcomeUnknown ?? false } },
  };
}

function ports(
  log: string[],
  overrides: Partial<MenuBarAttachedPorts> = {},
  snapshot: unknown = {
    status: "ready",
    settings: settings(),
    assessment,
  },
) {
  const owners: MenuBarAttachedPorts = {
    captureConnectionStatus: () => {
      log.push("capture");
      return running;
    },
    connectionStatusCurrent: () => true,
    configuration: () => ({ snapshot: () => snapshot }) as never,
    workspaceMutationOccupied: () => false,
    ...overrides,
  };
  return owners;
}

describe("menuBarAttached", () => {
  it("is attached only for a recent transport with every condition met", () => {
    const attached = menuBarAttached(ports([]));
    expect(attached("recent_transport")).toBe(true);
    expect(attached("offline" as never)).toBe(false);
  });

  it("captures the connection before it reads the configuration", () => {
    const log: string[] = [];
    menuBarAttached(
      ports(log, { configuration: () => (log.push("config"), null) }),
    )("recent_transport");
    expect(log).toEqual(["capture", "config"]);
  });

  it.each([
    ["no running capture", { captureConnectionStatus: () => null }],
    ["a stale capture", { connectionStatusCurrent: () => false }],
    [
      "an occupied workspace mutation",
      { workspaceMutationOccupied: () => true },
    ],
    ["no configuration", { configuration: () => null }],
  ])("is not attached with %s", (_name, overrides) => {
    expect(menuBarAttached(ports([], overrides))("recent_transport")).toBe(
      false,
    );
  });

  it("requires a current, certain runtime and confirmation even with a selected app", () => {
    for (const answer of [
      undefined,
      { ...assessment, connectorUncertain: true },
      { ...assessment, runtimeCurrent: false },
      { ...assessment, confirmed: false, selectedApp: "Saved" },
    ]) {
      const held = ports(
        [],
        {},
        {
          status: "ready",
          settings: settings(),
          assessment: answer,
          steps: { connection: true },
        },
      );
      expect(menuBarAttached(held)("recent_transport")).toBe(false);
    }
  });

  it("holds the icon during a pending edit or an unknown file outcome", () => {
    for (const change of [{ pendingEdit: {} }, { outcomeUnknown: true }]) {
      const held = ports(
        [],
        {},
        {
          status: "ready",
          settings: settings(change),
          assessment,
        },
      );
      expect(menuBarAttached(held)("recent_transport")).toBe(false);
    }
  });
});
